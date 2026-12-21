package api_test

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
)

func TestInsightsHarnessQualityComparesHarnessesModelsAndSizes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())
	e := newEnv(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	at := func(d time.Duration) time.Time { return now.Add(d) }

	b := e.seedBoard("Harness Quality")
	fs, err := board.Init(e.repoPath, board.Board{
		Name: "Harness Quality", Columns: []string{"Backlog", "Ready", "Doing", "Review", "Done"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Three landed commits of different sizes in the board's repository.
	commitFile := func(name, content string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(e.repoPath, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		mustGit(t, e.repoPath, "add", name)
		mustGit(t, e.repoPath, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-q", "-m", name)
		return gitOut(t, e.repoPath, "rev-parse", "HEAD")
	}
	smallSHA := commitFile("hq-small.txt", "one\ntwo\n")
	mediumSHA := commitFile("hq-medium.txt", strings.Repeat("line\n", 120))
	largeSHA := commitFile("hq-large.txt", strings.Repeat("big\n", 600))

	createTicket := func(title, column, harness string, landedAt time.Time, commit, reviewNote string, extraNotes []board.Note, events []board.Event) string {
		t.Helper()
		tk, err := fs.Create(board.Ticket{Title: title, Column: column}, "test")
		if err != nil {
			t.Fatal(err)
		}
		history := []board.Event{
			{At: landedAt.Add(-3 * time.Hour), Actor: "director", Kind: board.EventCreated, To: "Backlog"},
			{At: landedAt.Add(-2 * time.Hour), Actor: "director", Kind: board.EventMoved, From: "Backlog", To: "Doing"},
			{At: landedAt.Add(-90 * time.Minute), Actor: "director", Kind: board.EventMoved, From: "Doing", To: "Review"},
			{At: landedAt.Add(time.Second), Actor: "director", Kind: board.EventMoved, From: "Review", To: "Done"},
		}
		if harness != "" {
			history = append(history, board.Event{At: landedAt.Add(-2 * time.Hour), Actor: "kanban", Kind: board.EventDispatched, Harness: harness})
		}
		history = append(history, events...)
		notes := append([]board.Note(nil), extraNotes...)
		if reviewNote != "" {
			notes = append(notes, board.Note{At: landedAt.Add(-30 * time.Minute), Author: "auto-review", Text: reviewNote})
		}
		if commit != "" {
			notes = append(notes, board.Note{
				At: landedAt, Author: "director",
				// Landed notes can mention the same commit by abbreviated
				// bullet and full tip SHA; diff size must count it once.
				Text: fmt.Sprintf("Landed branch onto main (%s):\n- %s feat: change\n- %s docs: landed", commit, commit[:7], commit),
			})
		}
		if _, err := fs.Update(tk.Slug, "test", func(t *board.Ticket) error {
			t.History = history
			t.Notes = notes
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return tk.Slug
	}

	createTicket("OpenCode small", "Done", "opencode", at(-2*time.Hour), smallSHA,
		"Auto-review (round 1): LGTM", nil, nil)
	createTicket("OpenCode rework", "Done", "opencode", at(-3*time.Hour), mediumSHA,
		"Auto-review (round 1): CHANGES NEEDED — fix edge case",
		[]board.Note{{At: at(-4 * time.Hour), Author: "director", Text: "Sent back to worker: changes needed"}},
		[]board.Event{
			// Reopened after landing, still inside the window.
			{At: at(-time.Hour), Actor: "director", Kind: board.EventMoved, From: "Done", To: "Doing"},
		})
	codexFirst := createTicket("Codex first", "Done", "codex", at(-2*time.Hour), smallSHA,
		"Auto-review (round 1): LGTM", nil, nil)
	codexChurn := createTicket("Codex churn", "Done", "codex", at(-4*time.Hour), largeSHA,
		"Auto-review (round 1): CHANGES NEEDED — fix tests",
		[]board.Note{{At: at(-5 * time.Hour), Author: "director", Text: "Sent back to worker: changes needed"}},
		nil)

	// Archived after work started, never landed: an abandoned OpenCode ticket.
	abandoned, err := fs.Create(board.Ticket{Title: "OpenCode abandoned", Column: "Backlog"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Update(abandoned.Slug, "test", func(t *board.Ticket) error {
		t.Archived = true
		t.History = []board.Event{
			{At: at(-5 * time.Hour), Actor: "director", Kind: board.EventCreated, To: "Backlog"},
			{At: at(-4 * time.Hour), Actor: "director", Kind: board.EventMoved, From: "Backlog", To: "Doing"},
			{At: at(-4 * time.Hour), Actor: "kanban", Kind: board.EventDispatched, Harness: "opencode"},
			{At: at(-3 * time.Hour), Actor: "director", Kind: board.EventArchived},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Dispatched but still working: a zero-landed harness still appears.
	createTicket("Claude in flight", "Doing", "claude", at(-time.Hour), "", "", nil, []board.Event{
		{At: at(-30 * time.Minute), Actor: "kanban", Kind: board.EventDispatched, Harness: "claude"},
	})

	// Persisted Codex turns give model, active time and tokens for one ticket.
	ptr := func(v int64) *int64 { return &v }
	if err := e.store.UpsertWorkerTurns(ctx, []db.WorkerTurn{
		{SessionID: 201, BoardID: b.ID, TicketSlug: codexFirst, TurnID: "t1", ObservedModel: "gpt-5.0", Status: "completed",
			StartedAt: ptr(at(-150 * time.Minute).Unix()), EndedAt: ptr(at(-140 * time.Minute).Unix()), TotalTokens: ptr(1000)},
		{SessionID: 202, BoardID: b.ID, TicketSlug: codexChurn, TurnID: "t1", ObservedModel: "gpt-5.0", Status: "completed",
			StartedAt: ptr(at(-270 * time.Minute).Unix()), EndedAt: ptr(at(-260 * time.Minute).Unix()), TotalTokens: ptr(500)},
	}); err != nil {
		t.Fatal(err)
	}

	resp := e.get("/api/insights?hours=24&board_id=" + strconv.FormatInt(b.ID, 10))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/insights status=%d: %s", resp.StatusCode, readBody(t, resp))
	}
	var got api.InsightsResponse
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	rows := map[string]api.InsightsHarnessQualityRow{}
	for _, row := range got.HarnessQuality.Harnesses {
		rows[row.Harness] = row
	}
	if len(got.HarnessQuality.Harnesses) != 3 {
		t.Fatalf("harnesses = %+v, want opencode, codex and claude", got.HarnessQuality.Harnesses)
	}

	open := rows["opencode"]
	if open.LandedTickets != 2 || open.AbandonedTickets != 1 || open.ReopenedTickets != 1 ||
		open.ReviewChurn != 2 || open.ChurnedTickets != 1 || open.FirstPassTickets != 1 {
		t.Fatalf("opencode row = %+v", open)
	}
	if open.FirstPassRate == nil || math.Abs(*open.FirstPassRate-0.5) > 1e-9 {
		t.Fatalf("opencode first_pass_rate = %v, want 0.5", open.FirstPassRate)
	}
	if open.MedianTimeToLandSeconds == nil || math.Abs(*open.MedianTimeToLandSeconds-7200) > 1e-9 {
		t.Fatalf("opencode time to land = %v, want 7200", open.MedianTimeToLandSeconds)
	}
	if open.ActiveTimeTickets != 0 || open.MedianActiveSeconds != nil || open.TokenTickets != 0 || open.TokensPerLandedTicket != nil {
		t.Fatalf("opencode turn-based metrics should be unavailable, got %+v", open)
	}
	if open.DiffSizeTickets != 2 || open.MedianDiffLines == nil || *open.MedianDiffLines != 61 || *open.MedianDiffFiles != 1 {
		t.Fatalf("opencode diff size = %v lines / %v files n=%d", open.MedianDiffLines, open.MedianDiffFiles, open.DiffSizeTickets)
	}
	if open.ChurnBySize.Small.Tickets != 1 || open.ChurnBySize.Small.ReviewChurn != 0 ||
		open.ChurnBySize.Medium.Tickets != 1 || open.ChurnBySize.Medium.ReviewChurn != 2 ||
		open.ChurnBySize.Large.Tickets != 0 {
		t.Fatalf("opencode churn by size = %+v", open.ChurnBySize)
	}
	if open.PostLandDefects != nil {
		t.Fatalf("post_land_defects = %v, want unavailable", *open.PostLandDefects)
	}
	if open.SmallSample != true {
		t.Fatal("two landed tickets should be flagged as a small sample")
	}

	codex := rows["codex"]
	if codex.LandedTickets != 2 || codex.FirstPassTickets != 1 || codex.ReviewChurn != 2 || codex.ChurnedTickets != 1 {
		t.Fatalf("codex row = %+v", codex)
	}
	if codex.TokenTickets != 2 || codex.TokenCoverage == nil || *codex.TokenCoverage != 1 ||
		codex.TokensPerLandedTicket == nil || *codex.TokensPerLandedTicket != 750 {
		t.Fatalf("codex tokens = %+v", codex)
	}
	if codex.MedianActiveSeconds == nil || *codex.MedianActiveSeconds != 600 {
		t.Fatalf("codex active median = %v, want 600", codex.MedianActiveSeconds)
	}
	if len(codex.Models) != 1 || codex.Models[0].ObservedModel != "gpt-5.0" || codex.Models[0].LandedTickets != 2 {
		t.Fatalf("codex models = %+v", codex.Models)
	}
	if codex.ChurnBySize.Small.Tickets != 1 || codex.ChurnBySize.Large.Tickets != 1 || codex.ChurnBySize.Large.ReviewChurn != 2 {
		t.Fatalf("codex churn by size = %+v", codex.ChurnBySize)
	}

	claude := rows["claude"]
	if claude.LandedTickets != 0 || claude.AbandonedTickets != 0 || claude.FirstPassRate != nil || len(claude.Models) != 0 {
		t.Fatalf("claude zero-landed row = %+v", claude)
	}
}
