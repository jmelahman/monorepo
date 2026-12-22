package filesync

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
)

// A board created after the initial scan, whose repo already holds ticket
// files, is adopted by Sync instead of waiting for the next rescan.
func TestSyncAdoptsLateBoardOnDemand(t *testing.T) {
	f := newFixture(t)
	syncer := f.startWithOptions(Options{Rescan: time.Hour})
	f.waitStarted()

	root := t.TempDir()
	b := &db.Board{Name: "Late", Slug: "late", RepoPath: root, BaseBranch: "main"}
	if err := f.db.CreateBoard(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	fs, err := board.Init(root, board.Board{Name: "Late", Columns: []string{"Backlog", "Done"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Create(board.Ticket{Title: "From disk", Column: "Backlog"}, "agent"); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := f.db.GetTicketBySlug(ctx, b.ID, "from-disk"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("ticket before Sync error = %v, want ErrNotFound", err)
	}

	if err := syncer.Sync(ctx, b.ID); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	tk, err := f.db.GetTicketBySlug(ctx, b.ID, "from-disk")
	if err != nil {
		t.Fatalf("ticket after Sync: %v", err)
	}
	if tk.Title != "From disk" {
		t.Fatalf("ticket title = %q, want From disk", tk.Title)
	}
	// A second sync of the now-adopted board stays consistent.
	if err := syncer.Sync(ctx, b.ID); err != nil {
		t.Fatalf("second Sync: %v", err)
	}
	if got, err := f.db.GetTicketBySlug(ctx, b.ID, "from-disk"); err != nil || got.ID != tk.ID {
		t.Fatalf("ticket after second Sync = %+v, %v; want id %d", got, err, tk.ID)
	}
}
