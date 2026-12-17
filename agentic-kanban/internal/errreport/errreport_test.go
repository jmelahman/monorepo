package errreport_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/errreport"
)

func newStore(t *testing.T) *db.Store {
	t.Helper()
	s, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// boardSlug looks up the auto-created errors board by its slug; used in tests
// without exposing the package's slugify helper.
func boardSlug(t *testing.T, s *db.Store) *db.Board {
	t.Helper()
	candidate := "errors"
	b, err := s.GetBoardBySlug(context.Background(), candidate)
	if err != nil {
		t.Fatalf("GetBoardBySlug(%q): %v", candidate, err)
	}
	return b
}

func TestReporter_DisabledIsNoOp(t *testing.T) {
	store := newStore(t)
	r := errreport.New(store, errreport.Config{Enabled: false, BoardName: "Errors"})
	r.Report(context.Background(), "panic", "boom", "stack", nil)

	boards, err := store.ListBoards(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(boards) != 0 {
		t.Fatalf("expected no boards when disabled, got %d", len(boards))
	}
}

func TestReporter_NilIsNoOp(t *testing.T) {
	defer func() {
		if rec := recover(); rec != nil {
			t.Fatalf("nil receiver panicked: %v", rec)
		}
	}()
	var r *errreport.Reporter
	r.Report(context.Background(), "panic", "boom", "stack", nil)
	r.Capture(context.Background(), "http", nil)
}

func TestReporter_CreatesFreshTicket(t *testing.T) {
	store := newStore(t)
	r := errreport.New(store, errreport.Config{Enabled: true, BoardName: "Errors"})
	r.Report(context.Background(), "panic", "nil pointer dereference", "main.go:42\nfoo.go:10", map[string]string{"path": "/api/x"})

	board := boardSlug(t, store)
	cols, err := store.ListColumns(context.Background(), board.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(cols) != 3 || cols[0].Name != "New" || cols[1].Name != "Investigating" || cols[2].Name != "Resolved" {
		t.Fatalf("unexpected columns: %+v", cols)
	}
	tickets, err := store.ListTickets(context.Background(), board.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(tickets) != 1 {
		t.Fatalf("expected 1 ticket, got %d", len(tickets))
	}
	if tickets[0].ColumnID != cols[0].ID {
		t.Fatalf("ticket should land in 'New' column %d, got %d", cols[0].ID, tickets[0].ColumnID)
	}
	if tickets[0].Title != "nil pointer dereference" {
		t.Fatalf("title = %q", tickets[0].Title)
	}
	// Title body should reference the meta we passed.
	if !strings.Contains(tickets[0].Body, "/api/x") {
		t.Fatalf("body missing meta path: %q", tickets[0].Body)
	}
}

func TestReporter_DeduplicatesOnSecondOccurrence(t *testing.T) {
	store := newStore(t)
	r := errreport.New(store, errreport.Config{Enabled: true, BoardName: "Errors"})
	stack := "main.go:42\nfoo.go:10\nbar.go:99"
	r.Report(context.Background(), "panic", "boom", stack, nil)
	r.Report(context.Background(), "panic", "boom", stack, nil)

	board := boardSlug(t, store)
	tickets, err := store.ListTickets(context.Background(), board.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(tickets) != 1 {
		t.Fatalf("expected dedup to keep ticket count at 1, got %d", len(tickets))
	}
	if !strings.Contains(tickets[0].Body, "Seen again at") {
		t.Fatalf("body should be updated with 'Seen again': %q", tickets[0].Body)
	}
	if !strings.HasSuffix(tickets[0].Title, "(×2)") {
		t.Fatalf("title should carry occurrence count: %q", tickets[0].Title)
	}
}

// TestReporter_RecurrenceColumnRules verifies that a recurring ticket moves
// back to "New" so the recurrence is visible, except while it is actively
// Investigating: that state must stick across recurrences (and restarts) so
// triage isn't bounced or re-alerted.
func TestReporter_RecurrenceColumnRules(t *testing.T) {
	store := newStore(t)
	r := errreport.New(store, errreport.Config{Enabled: true, BoardName: "Errors"})
	stack := "main.go:42\nfoo.go:10\nbar.go:99"
	ctx := context.Background()
	r.Report(ctx, "panic", "boom", stack, nil)

	board := boardSlug(t, store)
	cols, err := store.ListColumns(ctx, board.ID)
	if err != nil {
		t.Fatal(err)
	}
	newCol, investigating, resolved := cols[0], cols[1], cols[2]

	tickets, _ := store.ListTickets(ctx, board.ID)
	if len(tickets) != 1 || tickets[0].ColumnID != newCol.ID {
		t.Fatalf("setup: expected 1 ticket in New, got %+v", tickets)
	}
	// A resolved ticket bumps back to New when it recurs.
	if err := store.MoveTicket(ctx, tickets[0].ID, resolved.ID, 0); err != nil {
		t.Fatal(err)
	}
	r.Report(ctx, "panic", "boom", stack, nil)

	tickets, _ = store.ListTickets(ctx, board.ID)
	if len(tickets) != 1 {
		t.Fatalf("expected dedup, got %d tickets", len(tickets))
	}
	if tickets[0].ColumnID != newCol.ID {
		t.Fatalf("recurrence should bump resolved ticket back to 'New' column %d, got %d", newCol.ID, tickets[0].ColumnID)
	}
	if tickets[0].Position != 0 {
		t.Fatalf("recurrence should bump ticket to position 0, got %d", tickets[0].Position)
	}
	if !strings.HasSuffix(tickets[0].Title, "(×2)") {
		t.Fatalf("title should reflect 2 occurrences: %q", tickets[0].Title)
	}

	// Once triaged into Investigating, a recurrence stays there and keeps
	// counting without moving.
	if err := store.MoveTicket(ctx, tickets[0].ID, investigating.ID, 0); err != nil {
		t.Fatal(err)
	}
	r.Report(ctx, "panic", "boom", stack, nil)
	tickets, _ = store.ListTickets(ctx, board.ID)
	if tickets[0].ColumnID != investigating.ID {
		t.Fatalf("recurrence should leave Investigating ticket in column %d, got %d", investigating.ID, tickets[0].ColumnID)
	}
	if !strings.HasSuffix(tickets[0].Title, "(×3)") {
		t.Fatalf("title should reflect 3 occurrences: %q", tickets[0].Title)
	}
}

func TestReporter_IgnoresArchivedTicket(t *testing.T) {
	store := newStore(t)
	r := errreport.New(store, errreport.Config{Enabled: true, BoardName: "Errors"})
	stack := "main.go:42\nfoo.go:10"
	r.Report(context.Background(), "panic", "boom", stack, nil)

	board := boardSlug(t, store)
	tickets, _ := store.ListTickets(context.Background(), board.ID)
	if len(tickets) != 1 {
		t.Fatalf("setup: expected 1 ticket, got %d", len(tickets))
	}
	if err := store.ArchiveTicket(context.Background(), tickets[0].ID); err != nil {
		t.Fatal(err)
	}

	r.Report(context.Background(), "panic", "boom", stack, nil)

	open, err := store.ListTickets(context.Background(), board.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != 1 {
		t.Fatalf("after archive+report, expected 1 open ticket, got %d", len(open))
	}
	if open[0].ID == tickets[0].ID {
		t.Fatalf("expected a fresh ticket id; archived dedup leak")
	}
}

func TestReporter_RecursionGuard(t *testing.T) {
	store := newStore(t)
	r := errreport.New(store, errreport.Config{Enabled: true, BoardName: "Errors"})
	// Close the store so all DB writes fail. Report must not panic, must not
	// recurse via its own log, and must return.
	_ = store.Close()
	defer func() {
		if rec := recover(); rec != nil {
			t.Fatalf("Report panicked on closed DB: %v", rec)
		}
	}()
	r.Report(context.Background(), "panic", "boom", "stack", nil)
}

func TestReporter_ConfigBoardNameDefault(t *testing.T) {
	store := newStore(t)
	r := errreport.New(store, errreport.Config{Enabled: true, BoardName: ""})
	r.Report(context.Background(), "panic", "boom", "stack", nil)
	// Default board name "Errors" → slug "errors".
	if _, err := store.GetBoardBySlug(context.Background(), "errors"); err != nil {
		t.Fatalf("expected default board name 'Errors': %v", err)
	}
}

func TestReporter_CustomBoardName(t *testing.T) {
	store := newStore(t)
	r := errreport.New(store, errreport.Config{Enabled: true, BoardName: "Bug Tracker"})
	r.Report(context.Background(), "panic", "boom", "stack", nil)
	if _, err := store.GetBoardBySlug(context.Background(), "bug-tracker"); err != nil {
		t.Fatalf("expected custom board name: %v", err)
	}
}

// TestReporter_BoardKind covers both ways the errors board gets its kind: at
// creation, and by adoption of a board that predates the kind column.
func TestReporter_BoardKind(t *testing.T) {
	ctx := context.Background()
	kindOf := func(t *testing.T, store *db.Store) string {
		t.Helper()
		b, err := store.GetBoardBySlug(ctx, "errors")
		if err != nil {
			t.Fatalf("GetBoardBySlug: %v", err)
		}
		return b.Kind
	}
	legacy := func(t *testing.T) *db.Store {
		t.Helper()
		store := newStore(t)
		if err := store.CreateBoard(ctx, &db.Board{Name: "Errors", Slug: "errors", BaseBranch: "main"}); err != nil {
			t.Fatalf("CreateBoard: %v", err)
		}
		return store
	}

	t.Run("created with kind", func(t *testing.T) {
		store := newStore(t)
		errreport.New(store, errreport.Config{Enabled: true}).Report(ctx, "panic", "boom", "stack", nil)
		if got := kindOf(t, store); got != db.BoardKindErrors {
			t.Errorf("kind = %q; want %q", got, db.BoardKindErrors)
		}
	})

	t.Run("adopted at startup", func(t *testing.T) {
		store := legacy(t)
		if err := errreport.New(store, errreport.Config{Enabled: true}).AdoptBoard(ctx); err != nil {
			t.Fatalf("AdoptBoard: %v", err)
		}
		if got := kindOf(t, store); got != db.BoardKindErrors {
			t.Errorf("kind = %q; want %q", got, db.BoardKindErrors)
		}
	})

	t.Run("adopted on first report", func(t *testing.T) {
		store := legacy(t)
		errreport.New(store, errreport.Config{Enabled: true}).Report(ctx, "panic", "boom", "stack", nil)
		if got := kindOf(t, store); got != db.BoardKindErrors {
			t.Errorf("kind = %q; want %q", got, db.BoardKindErrors)
		}
	})

	t.Run("disabled reporter leaves a same-named board alone", func(t *testing.T) {
		store := legacy(t)
		if err := errreport.New(store, errreport.Config{}).AdoptBoard(ctx); err != nil {
			t.Fatalf("AdoptBoard: %v", err)
		}
		if got := kindOf(t, store); got != "" {
			t.Errorf("kind = %q; want ordinary", got)
		}
	})

	t.Run("adoption never creates the board", func(t *testing.T) {
		store := newStore(t)
		if err := errreport.New(store, errreport.Config{Enabled: true}).AdoptBoard(ctx); err != nil {
			t.Fatalf("AdoptBoard: %v", err)
		}
		if _, err := store.GetBoardBySlug(ctx, "errors"); err == nil {
			t.Error("AdoptBoard created the errors board")
		}
	})
}
