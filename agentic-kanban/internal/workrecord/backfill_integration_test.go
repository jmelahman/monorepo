package workrecord

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
)

const reviewed = "2222222222222222222222222222222222222222"

// TestBackfill rebuilds a ticket handed from agy to opencode and reviewed
// twice, whose worker is still running as the new server's first attempt.
func TestBackfill(t *testing.T) {
	ctx := t.Context()
	store, err := db.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	root := t.TempDir()
	b := &db.Board{Name: "Demo", Slug: "demo", RepoPath: root, BaseBranch: "main"}
	if err := store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	cols, err := store.ListColumns(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	fs, err := board.Init(root, board.Board{Name: "Demo", Columns: []string{cols[0].Name}})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-10 * time.Hour).Truncate(time.Second).UTC()
	add := func(slug string, notes []board.Note, events ...board.Event) (*db.Session, string) {
		t.Helper()
		tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: slug, Slug: slug}
		if err := store.CreateTicket(ctx, tk); err != nil {
			t.Fatal(err)
		}
		if _, err := fs.Put(slug, "x", func(ft *board.Ticket, _ bool) error {
			ft.Title, ft.Column, ft.Notes, ft.History = slug, cols[0].Name, notes, events
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		sess := &db.Session{TicketID: tk.ID, WorktreePath: "/wt/" + slug, Status: db.SessionStatusStopped}
		if err := store.UpsertSession(ctx, sess); err != nil {
			t.Fatal(err)
		}
		uid, err := store.GetTicketUID(ctx, tk.ID)
		if err != nil {
			t.Fatal(err)
		}
		return sess, uid
	}
	sent := func(after time.Duration, harness string) board.Event {
		return board.Event{At: at.Add(after), Kind: board.EventDispatched, Actor: "kanban", Harness: harness}
	}
	_, handed := add("handed", []board.Note{
		{At: at.Add(3 * time.Hour), Author: "auto-review", Text: "Auto-review (round 1): CHANGES NEEDED\n- a bug (reviewed " + reviewed + ")"},
		{At: at.Add(4 * time.Hour), Author: "auto-review", Text: "Auto-review (round 2): LGTM [fallback: codex/gpt-5]"},
		{At: at.Add(5 * time.Hour), Author: "worker", Text: "Auto-review (round 3): LGTM"},
		{At: at.Add(5 * time.Hour), Author: "director", Text: "Review: fine"},
	}, sent(0, "agy"), sent(time.Hour, "agy"), sent(2*time.Hour, "opencode"))
	running, live := add("live", nil, sent(0, "opencode"), sent(9*time.Hour, "opencode"))
	if err := store.OpenAttempt(ctx, running.TicketID, db.Attempt{
		SessionID: running.ID, RunID: "agent-live", Harness: "opencode", StartedAt: at.Add(9 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	models := func(_ context.Context, sess *db.Session, harnessID string, since, until time.Time) ([]string, error) {
		if harnessID != "opencode" || until.Before(since) {
			return nil, nil
		}
		return []string{"p/old", "p/new"}, nil
	}
	res, err := Run(ctx, store, models)
	if want := (Result{Attempts: 3, WithModel: 2, HandedOff: 1, Verdicts: 2}); err != nil || res != want {
		t.Fatalf("backfill = %+v, %v; want %+v", res, err, want)
	}
	if again, err := Run(ctx, store, models); err != nil || again != (Result{}) {
		t.Fatalf("second backfill = %+v, %v; want nothing", again, err)
	}

	as, err := store.TicketAttempts(ctx, handed)
	if err != nil || len(as) != 2 {
		t.Fatalf("attempts = %+v, %v", as, err)
	}
	if a := as[0]; a.Harness != "agy" || a.Ending != db.AttemptHandedOff || !a.EndedAt.Equal(at.Add(2*time.Hour)) || a.ObservedModel != "" || !a.Backfilled {
		t.Errorf("first attempt = %+v", a)
	}
	if a := as[1]; a.Harness != "opencode" || a.Ending != "" || a.ObservedModel != "p/new" || !reflect.DeepEqual(a.ObservedModels, []string{"p/old", "p/new"}) || !a.Backfilled {
		t.Errorf("second attempt = %+v", a)
	}
	vs, err := store.TicketVerdicts(ctx, handed)
	if err != nil || len(vs) != 2 {
		t.Fatalf("verdicts = %+v, %v", vs, err)
	}
	if v := vs[0]; v.Round != 1 || v.Verdict != db.VerdictChanges || v.Commit != reviewed || v.Reason != "" || !v.Backfilled || v.RunID != as[1].RunID {
		t.Errorf("first verdict = %+v", v)
	}
	if v := vs[1]; v.Verdict != db.VerdictApproved || v.Commit != "" || v.ReviewerHarness != "codex" || v.ReviewerModel != "gpt-5" {
		t.Errorf("second verdict = %+v", v)
	}

	as, err = store.TicketAttempts(ctx, live)
	if err != nil || len(as) != 2 {
		t.Fatalf("attempts of the running worker = %+v, %v", as, err)
	}
	if !strings.HasPrefix(as[0].RunID, db.BackfillRunPrefix) || as[1].RunID != "agent-live" || !as[1].EndedAt.IsZero() || as[1].Backfilled {
		t.Errorf("attempts of the running worker = %+v; the live one must stay open", as)
	}
	// It ended before the live one began, though how wasn't recorded.
	if n, err := store.OpenAttempts(ctx); err != nil || len(n) != 1 || n[0].RunID != "agent-live" {
		t.Errorf("open attempts = %+v, %v; want only the live one", n, err)
	}
}
