package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/hooks"
)

func TestTicketProgressInBoardState(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := db.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := t.Context()

	b := &db.Board{Name: "Progress", Slug: "progress", RepoPath: t.TempDir(), BaseBranch: "main"}
	if err := store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	if _, err := board.Init(b.RepoPath, board.Board{
		Name:    "Progress",
		Columns: []string{"Backlog", "Ready", "Doing", "Review", "Done"},
	}); err != nil {
		t.Fatal(err)
	}
	fs, err := board.Open(b.RepoPath)
	if err != nil {
		t.Fatal(err)
	}
	cols, err := store.ListColumns(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	colID := map[string]int64{}
	for _, c := range cols {
		colID[c.Name] = c.ID
	}

	now := time.Now().UTC().Truncate(time.Second)
	doingAt := now.Add(-42 * time.Minute)
	seed := func(title, column, slug, noteText string, noteAt time.Time, history []board.Event) *db.Ticket {
		t.Helper()
		ft, err := fs.Put(slug, "user", func(ft *board.Ticket, _ bool) error {
			ft.Title = title
			ft.Column = column
			ft.Rank = 1
			ft.Created = now.Add(-2 * time.Hour)
			ft.Updated = now.Add(-2 * time.Hour)
			ft.History = history
			if noteText != "" {
				ft.Notes = []board.Note{
					{At: noteAt.Add(-time.Hour), Author: "auto-review", Text: "Auto-review (round 1): CHANGES NEEDED"},
					{At: noteAt, Author: "auto-review", Text: noteText},
					{At: noteAt.Add(-2 * time.Hour), Author: "auto-review", Text: "Auto-review (round 9): LGTM"},
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		tk := &db.Ticket{BoardID: b.ID, ColumnID: colID[column], Title: title, Slug: ft.Slug}
		if err := store.CreateTicket(ctx, tk); err != nil {
			t.Fatal(err)
		}
		return tk
	}
	movedToDoing := []board.Event{
		{At: doingAt, Actor: "director", Kind: board.EventMoved, From: "Ready", To: "Doing"},
	}
	alpha := seed("Alpha", "Doing", "alpha", "Auto-review (round 2): LGTM", now.Add(-10*time.Minute), movedToDoing)
	beta := seed("Beta", "Review", "beta", "Auto-review (round 3): CHANGES NEEDED", now.Add(-20*time.Minute), []board.Event{
		{At: doingAt, Actor: "director", Kind: board.EventMoved, From: "Ready", To: "Doing"},
		{At: now.Add(-20 * time.Minute), Actor: "director", Kind: board.EventMoved, From: "Doing", To: "Review"},
	})
	seed("Gamma", "Backlog", "gamma", "", time.Time{}, nil)

	started := now.Add(-15 * time.Minute).Unix()
	sess := &db.Session{
		TicketID: alpha.ID, WorktreePath: t.TempDir(), BranchName: "kanban/progress/alpha",
		Status: db.SessionStatusWorking, StartedAt: &started, Harness: "codex", Model: "gpt-5.2-codex",
	}
	if err := store.UpsertSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateSessionHarness(ctx, sess.ID, "codex"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateSessionModel(ctx, sess.ID, "gpt-5.2-codex"); err != nil {
		t.Fatal(err)
	}
	reset := now.Add(3 * time.Hour).Truncate(time.Second)
	if err := store.SetHarnessLimit(ctx, "codex", reset); err != nil {
		t.Fatal(err)
	}

	h := &handlers{
		store: store,
		autoReviews: map[int64]*autoReviewState{
			// A live review round overrides the file's last review note.
			sess.ID: {round: 4, active: &autoReviewRun{sessionID: sess.ID}},
		},
	}
	h.quotas.now = func() time.Time { return now }

	state := func() map[string]*db.TicketProgress {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/boards/%d/state", b.ID), nil)
		req.SetPathValue("id", strconv.FormatInt(b.ID, 10))
		rec := httptest.NewRecorder()
		h.boardState(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("board state = %d %s", rec.Code, rec.Body.String())
		}
		var resp boardStateResp
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		out := map[string]*db.TicketProgress{}
		for _, tk := range resp.Tickets {
			out[tk.Slug] = tk.Progress
		}
		return out
	}

	got := state()
	ap := got["alpha"]
	if ap == nil {
		t.Fatal("alpha has no progress")
	}
	if ap.DoingSince != doingAt.Unix() {
		t.Errorf("alpha doing_since = %d, want %d", ap.DoingSince, doingAt.Unix())
	}
	if ap.ReviewRound != 4 {
		t.Errorf("alpha review_round = %d, want live 4", ap.ReviewRound)
	}
	if ap.Worker == nil {
		t.Fatal("alpha has no active worker progress")
	}
	wantWorker := db.TicketWorkerProgress{
		SessionID: sess.ID, Status: db.SessionStatusReviewing, Activity: "reviewing",
		Harness: "codex", Model: "gpt-5.2-codex", StartedAt: started,
		LimitedUntil: reset.Unix(),
	}
	if *ap.Worker != wantWorker {
		t.Errorf("alpha worker = %+v, want %+v", *ap.Worker, wantWorker)
	}
	if ap.Wait == nil || ap.Wait.Kind != "auto-review" || ap.Wait.Round != 4 {
		t.Errorf("alpha wait = %+v, want auto-review round 4", ap.Wait)
	}

	bp := got["beta"]
	if bp == nil || bp.DoingSince != 0 || bp.ReviewRound != 3 || bp.Worker != nil {
		t.Errorf("beta progress = %+v, want review 3 with no doing time or worker", bp)
	}
	if bp.Wait == nil || bp.Wait.Kind != "waiting-director" {
		t.Errorf("beta wait = %+v, want waiting-director", bp.Wait)
	}
	if gp := got["gamma"]; gp != nil {
		t.Errorf("gamma progress = %+v, want nil", gp)
	}

	// A new review note in the ticket file replaces the cached file state.
	if _, err := fs.AddNote(beta.Slug, board.Note{At: now.Add(-5 * time.Minute), Author: "auto-review", Text: "Auto-review (round 5): LGTM"}); err != nil {
		t.Fatal(err)
	}
	if round := state()["beta"].ReviewRound; round != 5 {
		t.Errorf("beta review_round after file edit = %d, want 5", round)
	}

	// Single-ticket responses (and SSE ticket payloads built from them) carry
	// the same progress fields.
	single, err := store.GetTicket(ctx, beta.ID)
	if err != nil {
		t.Fatal(err)
	}
	h.decorateTicket(ctx, single)
	if single.Progress == nil || single.Progress.ReviewRound != 5 {
		t.Errorf("decorateTicket progress = %+v, want review 5", single.Progress)
	}
}

func TestTicketWaitStates(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := db.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := t.Context()

	repo := t.TempDir()
	runGitIn(t, repo, "init", "-q", "-b", "main")
	runGitIn(t, repo, "config", "user.name", "Test")
	runGitIn(t, repo, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitIn(t, repo, "add", "README.md")
	runGitIn(t, repo, "commit", "-q", "-m", "init")
	runGitIn(t, repo, "branch", "kanban/wait/blocked")

	b := &db.Board{Name: "Wait", Slug: "wait", RepoPath: repo, BaseBranch: "main"}
	if err := store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	if _, err := board.Init(repo, board.Board{
		Name:     "Wait",
		Columns:  []string{"Backlog", "Ready", "Doing", "Review", "Done"},
		Director: &board.Director{ReviewRequiredFor: []string{"opencode"}},
	}); err != nil {
		t.Fatal(err)
	}
	fs, err := board.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	cols, err := store.ListColumns(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	colID := map[string]int64{}
	for _, c := range cols {
		colID[c.Name] = c.ID
	}
	now := time.Now().UTC().Truncate(time.Second)
	seed := func(slug, column string, question *board.Question) *db.Ticket {
		t.Helper()
		ft, err := fs.Put(slug, "user", func(ft *board.Ticket, _ bool) error {
			ft.Title = slug
			ft.Column = column
			ft.Rank = 1
			ft.Created = now.Add(-2 * time.Hour)
			ft.Updated = now.Add(-2 * time.Hour)
			ft.NeedsUser = question
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		tk := &db.Ticket{BoardID: b.ID, ColumnID: colID[column], Title: slug, Slug: ft.Slug}
		if err := store.CreateTicket(ctx, tk); err != nil {
			t.Fatal(err)
		}
		return tk
	}
	sessFor := func(tk *db.Ticket, status, harness, branch string, started int64) *db.Session {
		t.Helper()
		sess := &db.Session{
			TicketID: tk.ID, WorktreePath: t.TempDir(), BranchName: branch,
			Status: status, StartedAt: &started, Harness: harness,
		}
		if err := store.UpsertSession(ctx, sess); err != nil {
			t.Fatal(err)
		}
		if harness != "" {
			if err := store.UpdateSessionHarness(ctx, sess.ID, harness); err != nil {
				t.Fatal(err)
			}
		}
		return sess
	}

	started := now.Add(-12 * time.Minute).Unix()
	run := seed("worker-running", "Doing", nil)
	sessFor(run, db.SessionStatusWorking, "codex", "", started)

	fix := seed("worker-fixing", "Doing", nil)
	fixSess := sessFor(fix, db.SessionStatusWorking, "codex", "", started)

	ask := seed("waiting-input", "Doing", &board.Question{
		Question: "Which option?", Options: []string{"A", "B"}, Asked: now.Add(-3 * time.Hour),
	})
	_ = ask

	stale := seed("stale", "Doing", nil)
	_ = stale

	idle := seed("worker-idle", "Doing", nil)
	sessFor(idle, db.SessionStatusIdle, "codex", "", started)

	limited := seed("limited", "Doing", nil)
	sessFor(limited, db.SessionStatusWorking, "claude", "", started)
	limitedReset := now.Add(time.Hour).Truncate(time.Second)
	if err := store.SetHarnessLimit(ctx, "claude", limitedReset); err != nil {
		t.Fatal(err)
	}

	perm := seed("waiting-permission", "Doing", nil)
	sessFor(perm, db.SessionStatusAwaitingPerm, "codex", "", started)

	auto := seed("auto-review", "Doing", nil)
	autoSess := sessFor(auto, db.SessionStatusIdle, "codex", "", started)

	director := seed("waiting-director", "Review", nil)
	_ = director

	blocked := seed("landing-blocked", "Review", nil)
	sessFor(blocked, db.SessionStatusIdle, "opencode", "kanban/wait/blocked", started)

	reviewed := seed("landing-reviewed", "Review", nil)
	sessFor(reviewed, db.SessionStatusIdle, "opencode", "kanban/wait/blocked", started)
	head := strings.TrimSpace(runGitIn(t, repo, "rev-parse", "kanban/wait/blocked"))
	if _, err := fs.AddNote(reviewed.Slug, board.Note{
		At: now, Author: "director", Text: "Review: approved", ReviewedSHA: head,
	}); err != nil {
		t.Fatal(err)
	}

	h := &handlers{
		store: store,
		autoReviews: map[int64]*autoReviewState{
			fixSess.ID:  {round: 1, awaitingFix: true},
			autoSess.ID: {round: 2, active: &autoReviewRun{sessionID: autoSess.ID}},
		},
	}
	h.quotas.now = func() time.Time { return now }
	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/boards/%d/state", b.ID), nil)
	req.SetPathValue("id", strconv.FormatInt(b.ID, 10))
	rec := httptest.NewRecorder()
	h.boardState(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("board state = %d %s", rec.Code, rec.Body.String())
	}
	var resp boardStateResp
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	bySlug := map[string]*db.TicketProgress{}
	for _, tk := range resp.Tickets {
		bySlug[tk.Slug] = tk.Progress
	}
	check := func(slug, kind string, fn func(*db.TicketWait)) {
		t.Helper()
		prog := bySlug[slug]
		if prog == nil || prog.Wait == nil {
			t.Fatalf("%s wait = %+v, want %s", slug, prog, kind)
		}
		if prog.Wait.Kind != kind {
			t.Errorf("%s wait kind = %q, want %q", slug, prog.Wait.Kind, kind)
		}
		if fn != nil {
			fn(prog.Wait)
		}
	}
	check("worker-running", "worker-running", func(w *db.TicketWait) {
		if w.Since != started {
			t.Errorf("worker-running since = %d, want %d", w.Since, started)
		}
	})
	check("worker-fixing", "worker-fixing", nil)
	check("waiting-input", "waiting-input", func(w *db.TicketWait) {
		if w.Since != now.Add(-3*time.Hour).Unix() {
			t.Errorf("waiting-input since = %d", w.Since)
		}
	})
	check("stale", "stale", nil)
	check("worker-idle", "worker-idle", nil)
	check("limited", "limited", func(w *db.TicketWait) {
		if w.Until != limitedReset.Unix() {
			t.Errorf("limited until = %d, want %d", w.Until, limitedReset.Unix())
		}
	})
	check("waiting-permission", "waiting-permission", nil)
	check("auto-review", "auto-review", func(w *db.TicketWait) {
		if w.Round != 2 {
			t.Errorf("auto-review round = %d, want 2", w.Round)
		}
	})
	check("waiting-director", "waiting-director", nil)
	check("landing-blocked", "landing-blocked", func(w *db.TicketWait) {
		if w.Reason != "needs director review" {
			t.Errorf("landing-blocked reason = %q", w.Reason)
		}
	})
	check("landing-reviewed", "waiting-director", nil)
}

func TestTicketProgressPublishesOutsideActivityLock(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := db.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := t.Context()

	repo := t.TempDir()
	b := &db.Board{Name: "Publish", Slug: "publish", RepoPath: repo, BaseBranch: "main"}
	if err := store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	if _, err := board.Init(repo, board.Board{
		Name:    "Publish",
		Columns: []string{"Doing", "Review", "Done"},
	}); err != nil {
		t.Fatal(err)
	}
	fs, err := board.Open(repo)
	if err != nil {
		t.Fatal(err)
	}
	cols, err := store.ListColumns(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	ft, err := fs.Create(board.Ticket{Title: "Publish progress", Column: "Doing"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: ft.Title, Slug: ft.Slug}
	if err := store.CreateTicket(ctx, tk); err != nil {
		t.Fatal(err)
	}
	started := time.Now().Add(-time.Minute).Unix()
	sess := &db.Session{TicketID: tk.ID, Status: db.SessionStatusStarting, StartedAt: &started, Harness: "codex"}
	if err := store.UpsertSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateSessionHarness(ctx, sess.ID, "codex"); err != nil {
		t.Fatal(err)
	}

	bus := NewEventBus()
	h := &handlers{
		store:       store,
		bus:         bus,
		hooks:       hooks.NewRunner(store),
		push:        nil,
		autoReviews: map[int64]*autoReviewState{},
	}
	var (
		lockedDuringPublish bool
		sawTicketUpdate     bool
	)
	bus.OnEvent(func(_ int64, typ string, _ any) {
		if typ != "ticket_updated" {
			return
		}
		sawTicketUpdate = true
		if !h.activityMu.TryLock() {
			lockedDuringPublish = true
			return
		}
		h.activityMu.Unlock()
	})

	if code, err := h.applySessionActivity(ctx, sess.ID, sessionActivityReq{State: "working"}); err != nil || code != http.StatusOK {
		t.Fatalf("applySessionActivity = %d, %v", code, err)
	}
	if !sawTicketUpdate {
		t.Fatal("session activity did not publish ticket_updated")
	}
	if lockedDuringPublish {
		t.Error("ticket_updated was published while activityMu was held")
	}

	sawTicketUpdate = false
	run := &autoReviewRun{sessionID: sess.ID, ticketID: tk.ID, boardID: b.ID, slug: tk.Slug, round: 1}
	h.autoReviews[sess.ID] = &autoReviewState{round: 1, active: run}
	h.finishAutoReview(run, autoReviewOutcome{
		feedSummary:   "LGTM",
		noticeState:   "finished (auto-review LGTM)",
		noticeSummary: "LGTM",
	})
	if !sawTicketUpdate {
		t.Fatal("auto-review completion did not publish ticket_updated")
	}
	if lockedDuringPublish {
		t.Error("auto-review completion published ticket_updated while activityMu was held")
	}
}

func runGitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}
