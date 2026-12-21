package api_test

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/sandbox"
)

func TestInsightsModelEfficiencyTwoBoardsDuplicatesReworkAndScopes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())
	e := newEnv(t)
	ctx := t.Context()
	now := time.Now().UTC()
	at := func(d time.Duration) time.Time { return now.Add(d) }

	seed := func(name string) (*db.Board, *board.Store) {
		t.Helper()
		dir := t.TempDir()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		b := &db.Board{
			Name: name, Slug: name,
			RepoPath: dir, WorktreeRoot: filepath.Join(e.dir, "worktrees", name), BaseBranch: "main",
		}
		if err := e.store.CreateBoard(ctx, b); err != nil {
			t.Fatal(err)
		}
		fs, err := board.Init(dir, board.Board{
			Name: name, Columns: []string{"Backlog", "Ready", "Doing", "Review", "Done"},
		})
		if err != nil {
			t.Fatal(err)
		}
		return b, fs
	}
	alpha, alphaFS := seed("alpha")
	beta, betaFS := seed("beta")

	// createLanded writes a board-file ticket with a landing note and history
	// giving it a measurable Ready->Doing wait. Returns its slug.
	createLanded := func(fs *board.Store, title string, landedAt time.Time, readyWait, workDur, reviewDur time.Duration, reviewNotes []string) string {
		t.Helper()
		category := "feature"
		switch title {
		case "Alpha timeout", "Beta first", "Beta unreviewed":
			category = "bug"
		case "Alpha missing usage":
			category = "chore"
		}
		tk, err := fs.Create(board.Ticket{Title: title, Column: "Done", Labels: []string{category}}, "test")
		if err != nil {
			t.Fatal(err)
		}
		eventDoneAt := landedAt.Add(time.Second)
		readyAt := eventDoneAt.Add(-(readyWait + workDur + reviewDur))
		doingAt := readyAt.Add(readyWait)
		reviewAt := doingAt.Add(workDur)
		notes := make([]board.Note, 0, len(reviewNotes)+1)
		for i, text := range reviewNotes {
			notes = append(notes, board.Note{At: eventDoneAt.Add(-time.Duration(len(reviewNotes)-i) * time.Minute), Author: "kanban", Text: text})
		}
		notes = append(notes, board.Note{At: landedAt, Author: "director", Text: "Landed branch onto master (abcdef123456)"})
		if _, err := fs.Update(tk.Slug, "test", func(t *board.Ticket) error {
			t.History = []board.Event{
				{At: readyAt, Actor: "director", Kind: board.EventCreated, To: "Ready"},
				{At: doingAt, Actor: "director", Kind: board.EventMoved, From: "Ready", To: "Doing"},
				{At: doingAt, Actor: "kanban", Kind: board.EventDispatched, Harness: "codex", TaskCategory: board.TicketCategory(t.Labels)},
				{At: reviewAt, Actor: "director", Kind: board.EventMoved, From: "Doing", To: "Review"},
				{At: eventDoneAt, Actor: "director", Kind: board.EventMoved, From: "Review", To: "Done"},
			}
			t.Notes = notes
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return tk.Slug
	}

	nowUnix := func(d time.Duration) *int64 {
		v := now.Add(d).Unix()
		return &v
	}
	ptr := func(v int64) *int64 { return &v }

	turn := func(boardID int64, sessionID int64, slug, turnID, requested, observed string, observedAll []string, category, status string, start, end time.Duration, total *int64) db.WorkerTurn {
		return db.WorkerTurn{
			SessionID: sessionID, BoardID: boardID, TicketSlug: slug,
			TurnID: turnID, RequestedModel: requested, ObservedModel: observed, ObservedModels: observedAll,
			TaskCategory: category, Status: status,
			StartedAt: nowUnix(start), EndedAt: nowUnix(end),
			TotalTokens: total, InputTokens: total,
		}
	}

	// Alpha landed tickets in the 24h window.
	alphaFirst := createLanded(alphaFS, "Alpha first", at(-2*time.Hour), 30*time.Minute, 2*time.Hour, 30*time.Minute, []string{"Auto-review (round 1): LGTM"})
	alphaRework := createLanded(alphaFS, "Alpha rework", at(-3*time.Hour), 10*time.Minute, 2*time.Hour, 30*time.Minute, []string{
		"Auto-review (round 1): CHANGES NEEDED — fix edge case",
		"Auto-review (round 2): LGTM",
	})
	alphaTimeout := createLanded(alphaFS, "Alpha timeout", at(-4*time.Hour), time.Hour, 2*time.Hour, 30*time.Minute, []string{
		"Auto-review (round 1): error — reviewer timed out after 10m",
	})
	alphaMissingUsage := createLanded(alphaFS, "Alpha missing usage", at(-5*time.Hour), 15*time.Minute, 2*time.Hour, 30*time.Minute, nil)
	alphaMixed := createLanded(alphaFS, "Alpha mixed", at(-6*time.Hour), time.Hour, 2*time.Hour, 30*time.Minute, []string{"Auto-review (round 1): LGTM"})
	alphaSwitch := createLanded(alphaFS, "Alpha switch", at(-7*time.Hour), time.Hour, 2*time.Hour, 30*time.Minute, []string{"Auto-review (round 1): LGTM"})
	createLanded(alphaFS, "Alpha no evidence", at(-8*time.Hour), time.Hour, 2*time.Hour, 30*time.Minute, []string{"Auto-review (round 1): LGTM"})

	// Beta landed tickets: one recent enough for a 2h window, one older.
	betaFirst := createLanded(betaFS, "Beta first", at(-30*time.Minute), 20*time.Minute, time.Hour, 20*time.Minute, []string{"Auto-review (round 1): LGTM"})
	betaUnreviewed := createLanded(betaFS, "Beta unreviewed", at(-3*time.Hour), 20*time.Minute, time.Hour, 20*time.Minute, nil)

	// Alpha model-a tickets. Requested model is intentionally different from
	// observed to prove the two are kept separate.
	turns := []db.WorkerTurn{
		turn(alpha.ID, 101, alphaFirst, "turn-1", "requested-a", "model-a", []string{"model-a"}, "feature", "completed", -2*time.Hour-time.Minute, -2*time.Hour, ptr(120)),
		// Alpha rework: two turns/retries on model-a before landing, total
		// 250 tokens and 150s active.
		turn(alpha.ID, 102, alphaRework, "turn-1", "requested-a", "model-a", []string{"model-a"}, "feature", "completed", -3*time.Hour-3*time.Minute, -3*time.Hour-3*time.Minute+100*time.Second, ptr(200)),
		turn(alpha.ID, 102, alphaRework, "turn-2", "requested-a", "model-a", []string{"model-a"}, "feature", "completed", -3*time.Hour-2*time.Minute, -3*time.Hour-2*time.Minute+50*time.Second, ptr(50)),
		turn(alpha.ID, 103, alphaTimeout, "turn-1", "requested-a", "model-a", []string{"model-a"}, "bug", "completed", -4*time.Hour-time.Minute, -4*time.Hour-time.Minute+30*time.Second, ptr(30)),
		// Missing usage: status still persisted, token fields nil.
		turn(alpha.ID, 104, alphaMissingUsage, "turn-1", "requested-a", "model-a", []string{"model-a"}, "chore", "completed", -5*time.Hour-time.Minute, -5*time.Hour-time.Minute+10*time.Second, nil),
		// Mixed-model work across retries and a model switch inside one turn.
		turn(alpha.ID, 105, alphaMixed, "turn-1", "requested-a", "model-a", []string{"model-a"}, "feature", "completed", -6*time.Hour-2*time.Minute, -6*time.Hour-time.Minute, ptr(999)),
		turn(alpha.ID, 106, alphaMixed, "turn-1", "requested-b", "model-b", []string{"model-b"}, "feature", "completed", -6*time.Hour-time.Minute, -6*time.Hour, ptr(888)),
		turn(alpha.ID, 107, alphaSwitch, "turn-1", "requested-a", "model-b", []string{"model-a", "model-b"}, "feature", "completed", -7*time.Hour-time.Minute, -7*time.Hour, ptr(777)),
		// Unfinished open work in the window.
		turn(alpha.ID, 108, "alpha-wip", "turn-1", "requested-a", "model-a", []string{"model-a"}, "feature", "running", -time.Hour, -30*time.Minute, ptr(66)),
		// Beta tickets.
		turn(beta.ID, 201, betaFirst, "turn-1", "", "model-b", []string{"model-b"}, "bug", "completed", -30*time.Minute, -30*time.Minute+40*time.Second, ptr(50)),
		turn(beta.ID, 202, betaUnreviewed, "turn-1", "", "model-b", []string{"model-b"}, "bug", "completed", -3*time.Hour, -3*time.Hour+20*time.Second, ptr(80)),
	}
	if err := e.store.UpsertWorkerTurns(ctx, turns); err != nil {
		t.Fatal(err)
	}
	// Duplicate events/replay: re-upsert an existing turn and a duplicate copy
	// in one batch. It must update in place rather than double token/time.
	dupBatch := []db.WorkerTurn{
		turns[1],
		turns[1],
	}
	if err := e.store.UpsertWorkerTurns(ctx, dupBatch); err != nil {
		t.Fatal(err)
	}
	// A deliberately different token value on replay updates the same row.
	updated := turns[1]
	updated.TotalTokens = ptr(200)
	updated.InputTokens = ptr(200)
	if err := e.store.UpsertWorkerTurns(ctx, []db.WorkerTurn{updated}); err != nil {
		t.Fatal(err)
	}
	fetch := func(path string) api.InsightsResponse {
		t.Helper()
		resp, err := http.Get(e.srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d: %s", path, resp.StatusCode, readBody(t, resp))
		}
		var got api.InsightsResponse
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	rowByModel := func(me api.InsightsModelEfficiency) map[string]api.InsightsModelEfficiencyRow {
		out := map[string]api.InsightsModelEfficiencyRow{}
		for _, r := range me.Models {
			out[r.ObservedModel] = r
		}
		return out
	}
	near := func(name string, p *float64, want float64) {
		t.Helper()
		if p == nil {
			t.Errorf("%s = nil, want %v", name, want)
			return
		}
		if math.Abs(*p-want) > 1e-9 {
			t.Errorf("%s = %v, want %v", name, *p, want)
		}
	}

	// Server-wide 24h report spans both boards.
	got := fetch("/api/insights?hours=24")
	me := got.ModelEfficiency
	if got.Window.Scope != "server" {
		t.Errorf("window scope = %q, want server", got.Window.Scope)
	}
	if me.LandedTickets != 9 || me.TicketsWithTurnEvidence != 8 || me.ReviewedTickets != 7 || me.UnreviewedTickets != 2 {
		t.Errorf("overview counts = %+v, want landed=9 evidence=8 reviewed=7 unreviewed=2", me)
	}
	near("data_coverage", me.DataCoverage, 8.0/9.0)
	if me.MixedModelTickets != 2 || me.MixedModelTurns != 1 {
		t.Errorf("mixed = %d tickets %d turns, want 2/1", me.MixedModelTickets, me.MixedModelTurns)
	}
	if me.UnfinishedTickets != 1 || me.UnfinishedTurns != 1 {
		t.Errorf("unfinished = %d tickets %d turns, want 1/1", me.UnfinishedTickets, me.UnfinishedTurns)
	}
	rows := rowByModel(me)
	if len(rows) != 2 {
		t.Fatalf("model rows = %+v, want model-a and model-b", me.Models)
	}
	a := rows["model-a"]
	if a.SampleSize != 4 || a.ReviewedTickets != 3 || a.UnreviewedTickets != 1 {
		t.Errorf("model-a sample = %+v, want 4/3/1", a)
	}
	if a.FirstPassApprovals != 1 || a.ChangesRequested != 1 || a.ReviewerTimeouts != 1 {
		t.Errorf("model-a review counts = %+v, want 1/1/1", a)
	}
	near("model-a first_pass", a.FirstPassApprovalRate, 1.0/3.0)
	near("model-a changes", a.ChangesRequestedRate, 1.0/3.0)
	near("model-a timeout", a.ReviewerTimeoutRate, 1.0/3.0)
	if a.ActiveTickets != 4 {
		t.Errorf("model-a active tickets = %d, want 4", a.ActiveTickets)
	}
	near("model-a median_active_seconds", a.MedianActiveSeconds, 45)
	if a.TokenTickets != 3 || a.TotalTokens == nil || *a.TotalTokens != 400 {
		t.Errorf("model-a tokens = tickets %d total %v, want 3/400", a.TokenTickets, a.TotalTokens)
	}
	near("model-a token_coverage", a.TokenCoverage, 0.75)
	near("model-a tokens_per_landed_ticket", a.TokensPerLandedTicket, 100)
	if a.AttributableCostUSD != nil {
		t.Errorf("model-a attributable cost = %v, want nil (no per-turn cost evidence)", *a.AttributableCostUSD)
	}
	if len(a.RequestedModels) != 1 || a.RequestedModels[0] != "requested-a" {
		t.Errorf("model-a requested models = %v, want [requested-a]", a.RequestedModels)
	}
	// Task categories snapshotted at dispatch.
	cats := map[string]api.InsightsModelCategoryRow{}
	for _, c := range a.TaskCategories {
		cats[c.TaskCategory] = c
	}
	if len(cats) != 3 {
		t.Fatalf("model-a categories = %+v, want 3", a.TaskCategories)
	}
	if f := cats["feature"]; f.SampleSize != 2 || f.FirstPassApprovals != 1 || f.ChangesRequested != 1 {
		t.Errorf("feature category = %+v", f)
	}
	if b := cats["bug"]; b.SampleSize != 1 || b.ReviewerTimeouts != 1 {
		t.Errorf("bug category = %+v", b)
	}
	if c := cats["chore"]; c.SampleSize != 1 || c.UnreviewedTickets != 1 || c.TotalTokens != nil {
		t.Errorf("chore category = %+v, want unreviewed without token totals", c)
	}

	b := rows["model-b"]
	if b.SampleSize != 2 || b.ReviewedTickets != 1 || b.UnreviewedTickets != 1 {
		t.Errorf("model-b sample = %+v", b)
	}
	if b.FirstPassApprovals != 1 || b.ChangesRequested != 0 || b.ReviewerTimeouts != 0 {
		t.Errorf("model-b review counts = %+v", b)
	}
	if b.TotalTokens == nil || *b.TotalTokens != 130 {
		t.Errorf("model-b total tokens = %v, want 130", b.TotalTokens)
	}
	near("model-b tokens_per_landed_ticket", b.TokensPerLandedTicket, 65)
	near("model-b token_coverage", b.TokenCoverage, 1)

	// Comparable rows keep every landed ticket, but never pool boards,
	// categories or mixed work with a named model. Interval overlap in the
	// rework ticket is counted once (110s, not 150s).
	comparisonTotal, mixed := 0, 0
	for _, g := range me.Comparisons {
		comparisonTotal += g.SampleSize
		if g.MixedModel {
			mixed += g.SampleSize
			if g.ObservedModel != "" || g.SampleSize != 2 {
				t.Errorf("mixed models attributed: %+v", g)
			}
		}
		if g.BoardID == alpha.ID && g.ObservedModel == "model-a" && g.TaskCategory == "feature" {
			if g.SampleSize != 2 || !g.SmallSample || g.Turnaround.N != 2 || g.Active.N != 2 || g.Waiting.N != 2 || g.ReviewRounds.N != 2 {
				t.Errorf("feature comparison denominators: %+v", g)
			}
			near("feature turnaround median", g.Turnaround.Median, 8999)
			near("feature active median", g.Active.Median, 85)
			near("feature active p90", g.Active.P90, 110)
			near("feature waiting median", g.Waiting.Median, 8914)
			near("review rounds p90", g.ReviewRounds.P90, 2)
			near("comparison tokens per landed", g.TokensPerLandedTicket, 185)
			if len(g.Tickets) != 2 || g.Tickets[1].Slug != alphaRework || !g.Tickets[1].Rework {
				t.Errorf("feature comparison drilldown: %+v", g.Tickets)
			}
		}
		if g.BoardID == alpha.ID && g.TaskCategory == "chore" &&
			(g.PartialTokens != 1 || g.TokensPerLandedTicket != nil || g.ReviewRounds.N != 0) {
			t.Errorf("partial comparison: %+v", g)
		}
		if g.MissingTurns != 0 && (g.Turnaround.N != 1 || g.Active.N != 0 || g.Waiting.N != 0 || g.ObservedModel != "") {
			t.Errorf("missing turns must not become zero active or waiting: %+v", g)
		}
	}
	if comparisonTotal != me.LandedTickets || mixed != me.MixedModelTickets {
		t.Errorf("comparison counts = %d landed / %d mixed", comparisonTotal, mixed)
	}

	// Board-scoped report only includes that board's turns and metrics.
	aOnly := fetch("/api/insights?hours=24&board_id=" + strconv.FormatInt(alpha.ID, 10))
	if aOnly.Window.Scope != "boards" || aOnly.Window.BoardID != alpha.ID {
		t.Errorf("alpha window = %+v", aOnly.Window)
	}
	ame := aOnly.ModelEfficiency
	if ame.LandedTickets != 7 || ame.TicketsWithTurnEvidence != 6 || ame.MixedModelTickets != 2 || ame.UnfinishedTickets != 1 {
		t.Errorf("alpha overview = %+v", ame)
	}
	arows := rowByModel(ame)
	if len(arows) != 1 {
		t.Fatalf("alpha model rows = %+v, want only model-a", ame.Models)
	}
	if arows["model-a"].SampleSize != 4 || arows["model-a"].TotalTokens == nil || *arows["model-a"].TotalTokens != 400 {
		t.Errorf("alpha model-a = %+v", arows["model-a"])
	}

	// Multi-board scope and a narrower time window.
	both := fetch(fmt.Sprintf("/api/insights?hours=24&board_ids=%d,%d", alpha.ID, beta.ID))
	if both.Window.Scope != "boards" || len(both.Window.BoardIDs) != 2 || len(both.ModelEfficiency.Models) != 2 {
		t.Errorf("board_ids scope = %+v models=%+v", both.Window, both.ModelEfficiency.Models)
	}
	recent := fetch("/api/insights?hours=2&board_id=" + strconv.FormatInt(beta.ID, 10))
	if recent.ModelEfficiency.LandedTickets != 1 {
		t.Errorf("beta 2h landed = %d, want 1", recent.ModelEfficiency.LandedTickets)
	}
	brow := rowByModel(recent.ModelEfficiency)["model-b"]
	if brow.SampleSize != 1 || brow.TotalTokens == nil || *brow.TotalTokens != 50 {
		t.Errorf("beta 2h model-b = %+v", brow)
	}
	// Alpha's model-a row must not leak into beta's report.
	if _, ok := rowByModel(recent.ModelEfficiency)["model-a"]; ok {
		t.Errorf("beta report leaked model-a: %+v", recent.ModelEfficiency.Models)
	}
}

func TestInsightsModelEfficiencyWindowBoundaryOverlap(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())
	e := newEnv(t)
	ctx := t.Context()
	b := e.seedBoard("Boundary")
	ptr := func(v int64) *int64 { return &v }
	started := func(d time.Duration) *int64 { v := time.Now().UTC().Add(d).Unix(); return &v }

	turns := []db.WorkerTurn{
		// Started before the 1h window's since boundary, completed inside it.
		{
			SessionID: 301, BoardID: b.ID, TicketSlug: "boundary-wip", TurnID: "cross-completed",
			ObservedModel: "model-a", ObservedModels: []string{"model-a", "model-b"},
			Status: "completed", StartedAt: started(-2 * time.Hour), EndedAt: started(-30 * time.Minute),
			TotalTokens: ptr(10),
		},
		// Started before since and still running at now: active across the boundary.
		{
			SessionID: 302, BoardID: b.ID, TicketSlug: "boundary-running", TurnID: "cross-running",
			ObservedModel: "model-a", ObservedModels: []string{"model-a", "model-b"},
			Status: "running", StartedAt: started(-90 * time.Minute),
			TotalTokens: ptr(20),
		},
		// Completed before the window starts: must not count.
		{
			SessionID: 303, BoardID: b.ID, TicketSlug: "boundary-old", TurnID: "before-old",
			ObservedModel: "model-a", ObservedModels: []string{"model-a", "model-b"},
			Status: "completed", StartedAt: started(-3 * time.Hour), EndedAt: started(-2 * time.Hour),
			TotalTokens: ptr(30),
		},
	}
	if err := e.store.UpsertWorkerTurns(ctx, turns); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(e.srv.URL + fmt.Sprintf("/api/insights?hours=1&board_id=%d", b.ID))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status=%d: %s", resp.StatusCode, readBody(t, resp))
	}
	var got api.InsightsResponse
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	me := got.ModelEfficiency
	if me.UnfinishedTickets != 2 || me.UnfinishedTurns != 2 {
		t.Errorf("unfinished = %d tickets / %d turns, want 2/2 from turns crossing the since boundary", me.UnfinishedTickets, me.UnfinishedTurns)
	}
	if me.MixedModelTurns != 2 {
		t.Errorf("mixed_model_turns = %d, want 2 (cross-completed and cross-running; old turn excluded)", me.MixedModelTurns)
	}
	if me.MixedModelTickets != 2 {
		t.Errorf("mixed_model_tickets = %d, want 2 unfinished mixed tickets", me.MixedModelTickets)
	}
}

func TestInsightsModelEfficiencyCacheInvalidatedByPersistedTurn(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODEX_HOME", "")
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())
	e := newEnv(t)
	b := e.seedBoard("TurnCache")
	tk := e.seedTicket(b, "Cache turn")
	sess := e.seedSession(tk)
	if err := e.store.UpdateSessionHarness(t.Context(), sess.ID, "codex"); err != nil {
		t.Fatal(err)
	}
	if err := e.store.UpdateSessionModel(t.Context(), sess.ID, "requested-before-rollout"); err != nil {
		t.Fatal(err)
	}
	type workerEvidence struct {
		Harness   string   `json:"harness"`
		Requested string   `json:"requested_model"`
		Observed  []string `json:"observed_models"`
	}
	fetchWorker := func() workerEvidence {
		t.Helper()
		resp := e.get(fmt.Sprintf("/api/sessions/%d/worker-models", sess.ID))
		assertStatus(t, resp, http.StatusOK)
		return decodeJSON[workerEvidence](t, resp)
	}
	if got := fetchWorker(); got.Harness != "codex" || got.Requested != "requested-before-rollout" || got.Observed == nil || len(got.Observed) != 0 {
		t.Fatalf("worker prior to observations: %+v", got)
	}

	fetch := func() api.InsightsResponse {
		t.Helper()
		resp, err := http.Get(e.srv.URL + fmt.Sprintf("/api/insights?hours=24&board_id=%d", b.ID))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET insights status=%d: %s", resp.StatusCode, readBody(t, resp))
		}
		var got api.InsightsResponse
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}

	// Prime the cache before any turn evidence exists.
	before := fetch()
	if before.ModelEfficiency.Comparisons == nil || len(before.ModelEfficiency.Comparisons) != 0 {
		t.Fatalf("expected an empty comparison list, got %+v", before.ModelEfficiency.Comparisons)
	}
	if before.ModelEfficiency.UnfinishedTurns != 0 {
		t.Fatalf("before persisted turn unfinished_turns = %d, want 0", before.ModelEfficiency.UnfinishedTurns)
	}

	script := `
d="$HOME/.codex/sessions/$(date -u +%Y/%m/%d)"
mkdir -p "$d"
f="$d/rollout-2026-12-18T00-00-00-live.jsonl"
now=$(date +%s)
printf '{"type":"session_meta","payload":{"id":"rollout-live","cwd":"%s"}}\n' "$PWD" > "$f"
printf '{"timestamp":"2026-12-18T10:00:01Z","type":"event_msg","payload":{"type":"task_started","turn_id":"turn-live","started_at":%s}}\n' "$now" >> "$f"
printf '{"timestamp":"2026-12-18T10:00:01Z","type":"turn_context","payload":{"turn_id":"turn-live","model":"live-model"}}\n' >> "$f"
printf '{"timestamp":"2026-12-18T10:00:02Z","type":"token_usage_record","payload":{"turn_id":"turn-live","response_id":"resp-live","model":"live-model","usage":{"input_tokens":12,"output_tokens":3,"total_tokens":15}}}\n' >> "$f"
sleep 30
`
	sb := &sandbox.Sandbox{ID: "codex-turn-cache-test", Spec: sandbox.Spec{Dir: e.dir, Direct: true}}
	started, err := e.sessions.StartStandalone(sess.ID, sb, "codex", []string{"bash", "-c", script}, e.dir)
	if err != nil || !started {
		t.Fatalf("StartStandalone = %v, %v; want started", started, err)
	}
	t.Cleanup(func() { e.sessions.StopAgent(t.Context(), sess.ID) })

	deadline := time.Now().Add(10 * time.Second)
	for {
		rows, err := e.store.ListWorkerTurns(t.Context(), []int64{b.ID})
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("persisted turn not stored after 10s: %+v", rows)
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Same cache key: the persisted turn must have marked the snapshot stale,
	// so the follow-ups reflect the new evidence once it is rebuilt behind
	// them, without waiting out the 35s TTL.
	after := fetch()
	for deadline := time.Now().Add(10 * time.Second); after.ModelEfficiency.UnfinishedTurns == 0 && time.Now().Before(deadline); after = fetch() {
		time.Sleep(50 * time.Millisecond)
	}
	if got := fetchWorker(); got.Requested != "requested-before-rollout" || len(got.Observed) != 1 || got.Observed[0] != "live-model" {
		t.Fatalf("worker after observations: %+v", got)
	}
	if err := e.store.UpsertWorkerTurns(t.Context(), []db.WorkerTurn{{
		SessionID: sess.ID, BoardID: b.ID, TicketID: &tk.ID, TicketSlug: tk.Slug,
		TurnID: "model-switch", ObservedModels: []string{"live-model", "second-model"}, Status: "running",
	}, {
		SessionID: sess.ID, BoardID: b.ID, TicketID: &tk.ID, TicketSlug: tk.Slug, TicketUID: "old-ticket",
		TurnID: "stale-session", ObservedModel: "stale-model", Status: "running",
	}}); err != nil {
		t.Fatal(err)
	}
	if got := fetchWorker(); len(got.Observed) != 2 || got.Observed[0] != "live-model" || got.Observed[1] != "second-model" {
		t.Fatalf("worker mixed evidence (excluding recycled identity): %+v", got)
	}
	if after.ModelEfficiency.UnfinishedTurns != 1 || after.ModelEfficiency.UnfinishedTickets != 1 {
		t.Fatalf("after persisted turn unfinished = %d tickets / %d turns, want 1/1 (cache not invalidated)",
			after.ModelEfficiency.UnfinishedTickets, after.ModelEfficiency.UnfinishedTurns)
	}
}

func TestInsightsModelEfficiencyIgnoresOrphanedTurnsWhenNoBoards(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())
	e := newEnv(t)
	ctx := t.Context()
	start := time.Now().UTC().Add(-time.Hour).Unix()
	total := int64(25)
	orphan := db.WorkerTurn{
		SessionID: 1, BoardID: 999, TicketSlug: "deleted-ticket", TurnID: "turn-orphan",
		RequestedModel: "requested-x", ObservedModel: "model-x", ObservedModels: []string{"model-x"},
		TaskCategory: "feature", Status: "running", StartedAt: &start,
		InputTokens: &total, TotalTokens: &total,
	}
	if err := e.store.UpsertWorkerTurns(ctx, []db.WorkerTurn{orphan}); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(e.srv.URL + "/api/insights?hours=24")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/insights status=%d: %s", resp.StatusCode, readBody(t, resp))
	}
	var got api.InsightsResponse
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	me := got.ModelEfficiency
	if me.LandedTickets != 0 || me.TicketsWithTurnEvidence != 0 || me.UnfinishedTickets != 0 || me.UnfinishedTurns != 0 ||
		me.MixedModelTickets != 0 || me.MixedModelTurns != 0 || len(me.Models) != 0 {
		t.Fatalf("empty server leaked orphaned turns into model efficiency: %+v", me)
	}
}

func TestInsightsModelEfficiencySeparatesPostLandingTurnsFromLandedCohort(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())
	e := newEnv(t)
	ctx := t.Context()
	now := time.Now().UTC()

	dir := t.TempDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	b := &db.Board{
		Name: "Postlanding", Slug: "postlanding",
		RepoPath: dir, WorktreeRoot: filepath.Join(e.dir, "worktrees", "postlanding"), BaseBranch: "main",
	}
	if err := e.store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	fs, err := board.Init(dir, board.Board{
		Name: "Postlanding", Columns: []string{"Backlog", "Ready", "Doing", "Review", "Done"},
	})
	if err != nil {
		t.Fatal(err)
	}
	tk, err := fs.Create(board.Ticket{Title: "Landed then reopened", Column: "Done"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	landedAt := now.Add(-2 * time.Hour)
	if _, err := fs.Update(tk.Slug, "test", func(t *board.Ticket) error {
		t.Notes = []board.Note{{At: landedAt, Author: "director", Text: "Landed branch onto master (abcdef123456)"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	unix := func(d time.Duration) *int64 {
		v := now.Add(d).Unix()
		return &v
	}
	ptr := func(v int64) *int64 { return &v }
	turns := []db.WorkerTurn{
		// Pre-landing work belongs to the landed ticket's cohort.
		{
			SessionID: 401, BoardID: b.ID, TicketSlug: tk.Slug, TurnID: "pre-landing",
			RequestedModel: "requested-a", ObservedModel: "model-a", ObservedModels: []string{"model-a"},
			TaskCategory: "feature", Status: "completed",
			StartedAt: unix(-3 * time.Hour), EndedAt: unix(-3*time.Hour + time.Minute),
			InputTokens: ptr(100), TotalTokens: ptr(100),
		},
		// A later completed turn and a running turn after landing are
		// unfinished post-landing work, not landed evidence.
		{
			SessionID: 402, BoardID: b.ID, TicketSlug: tk.Slug, TurnID: "post-completed",
			RequestedModel: "requested-a", ObservedModel: "model-b", ObservedModels: []string{"model-b"},
			TaskCategory: "feature", Status: "completed",
			StartedAt: unix(-time.Hour), EndedAt: unix(-time.Hour + 10*time.Minute),
			InputTokens: ptr(500), TotalTokens: ptr(500),
		},
		{
			SessionID: 403, BoardID: b.ID, TicketSlug: tk.Slug, TurnID: "post-running",
			RequestedModel: "requested-a", ObservedModel: "model-b", ObservedModels: []string{"model-b"},
			TaskCategory: "feature", Status: "running",
			StartedAt:   unix(-30 * time.Minute),
			InputTokens: ptr(200), TotalTokens: ptr(200),
		},
	}
	if err := e.store.UpsertWorkerTurns(ctx, turns); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(e.srv.URL + fmt.Sprintf("/api/insights?hours=24&board_id=%d", b.ID))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status=%d: %s", resp.StatusCode, readBody(t, resp))
	}
	var got api.InsightsResponse
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	me := got.ModelEfficiency
	if me.LandedTickets != 1 || me.TicketsWithTurnEvidence != 1 {
		t.Fatalf("landed evidence = %+v, want 1 landed / 1 with turn evidence", me)
	}
	if me.UnfinishedTickets != 1 || me.UnfinishedTurns != 2 {
		t.Errorf("unfinished = %d tickets / %d turns, want 1/2 for post-landing turns", me.UnfinishedTickets, me.UnfinishedTurns)
	}
	if me.MixedModelTickets != 0 || me.MixedModelTurns != 0 {
		t.Errorf("mixed = %d tickets / %d turns, want 0/0; post-landing model-b must not join landed model-a", me.MixedModelTickets, me.MixedModelTurns)
	}
	if len(me.Models) != 1 || me.Models[0].ObservedModel != "model-a" {
		t.Fatalf("models = %+v, want only landed cohort model-a", me.Models)
	}
	modelA := me.Models[0]
	if modelA.SampleSize != 1 || modelA.TotalTokens == nil || *modelA.TotalTokens != 100 {
		t.Errorf("model-a = %+v, want sample 1 with 100 tokens from pre-landing turn only", modelA)
	}
	if modelA.MedianActiveSeconds == nil || math.Abs(*modelA.MedianActiveSeconds-60) > 1e-9 {
		t.Errorf("model-a median active = %v, want 60s from pre-landing turn", modelA.MedianActiveSeconds)
	}
}
