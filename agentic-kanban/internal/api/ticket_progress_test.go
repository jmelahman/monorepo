package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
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

	bp := got["beta"]
	if bp == nil || bp.DoingSince != 0 || bp.ReviewRound != 3 || bp.Worker != nil {
		t.Errorf("beta progress = %+v, want review 3 with no doing time or worker", bp)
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
