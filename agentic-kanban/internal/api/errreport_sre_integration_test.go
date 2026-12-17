package api_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/config"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/errreport"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/kanbantest"
	"github.com/jmelahman/kanban/internal/session"
)

type sreErrorEnv struct {
	srv      *httptest.Server
	store    *db.Store
	reporter *errreport.Reporter
	staff    *kanbantest.StaffRecorder
}

func newSREErrorEnv(t *testing.T, batch time.Duration, notifyBoard string) *sreErrorEnv {
	t.Helper()
	dir := t.TempDir()
	store, err := db.Open(filepath.Join(dir, "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	hookRunner := hooks.NewRunner(store)
	sessionMgr := session.NewManager(store, hookRunner)
	staff := &kanbantest.StaffRecorder{}
	reporter := errreport.New(store, errreport.Config{
		Enabled: true, BoardName: "Errors", NotifyStaff: "sre", NotifyBoard: notifyBoard, NotifyBatch: batch,
	})
	reporter.SetStaffSender(staff)
	cfg := &config.Config{DataDir: dir}
	handler := api.NewMux(api.Deps{
		Store: store, Sessions: sessionMgr, Hooks: hookRunner, Config: cfg, Reporter: reporter,
	})
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return &sreErrorEnv{srv: srv, store: store, reporter: reporter, staff: staff}
}

func postClientError(t *testing.T, srv *httptest.Server, stack string) {
	t.Helper()
	resp := postJSON(t, srv.URL+"/api/errors", map[string]string{
		"message": "boom", "stack": stack, "source": "boundary",
	})
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("POST /api/errors status = %d; want 204", resp.StatusCode)
	}
}

// TestErrorIntakeNotifiesSREStaffBatchDedup drives the real HTTP error-intake
// handler and database: a new error alerts the configured staff agent
// immediately, repeats batch into one counted alert per window, and a ticket
// already in Investigating is never re-alerted.
func TestErrorIntakeNotifiesSREStaffBatchDedup(t *testing.T) {
	env := newSREErrorEnv(t, 40*time.Millisecond, "")
	ctx := context.Background()
	stack := "at broken.tsx:10\nat index.tsx:4"

	// First occurrence: a new ticket and an immediate alert.
	postClientError(t, env.srv, stack)
	msgs := env.staff.Messages()
	if len(msgs) != 1 {
		t.Fatalf("after first error got %d staff messages; want 1", len(msgs))
	}
	if msgs[0].Name != "sre" {
		t.Fatalf("alert target = %q; want sre", msgs[0].Name)
	}
	if !strings.Contains(msgs[0].Text, "error ticket #") || !strings.Contains(msgs[0].Text, "boom") ||
		!strings.Contains(msgs[0].Text, "first occurrence") {
		t.Fatalf("first alert = %q", msgs[0].Text)
	}

	// Two repeats inside the window: one batched alert carrying the count.
	postClientError(t, env.srv, stack)
	postClientError(t, env.srv, stack)
	waitFor(t, 2*time.Second, "batched repeat alert", func() bool {
		return len(env.staff.Messages()) >= 2
	})
	msgs = env.staff.Messages()
	if len(msgs) != 2 {
		t.Fatalf("after repeats got %d staff messages; want 2", len(msgs))
	}
	if !strings.Contains(msgs[1].Text, "2 new occurrences, 3 total") {
		t.Fatalf("repeat alert = %q; want count 2 new / 3 total", msgs[1].Text)
	}

	// SRE starts investigating the ticket. Further repeats must not alert,
	// even after the batch window passes. Intake still records the recurrence.
	board, err := env.store.GetBoardBySlug(ctx, "errors")
	if err != nil {
		t.Fatal(err)
	}
	invest, err := env.store.FindColumnByName(ctx, board.ID, "Investigating")
	if err != nil {
		t.Fatal(err)
	}
	tickets, err := env.store.ListTickets(ctx, board.ID)
	if err != nil || len(tickets) != 1 {
		t.Fatalf("tickets = %d, %v; want 1", len(tickets), err)
	}
	if err := env.store.MoveTicket(ctx, tickets[0].ID, invest.ID, 0); err != nil {
		t.Fatal(err)
	}
	postClientError(t, env.srv, stack)
	// Intake bumps the ticket back to New for visibility; a further repeat
	// still must not re-alert because the ticket was already triaged.
	postClientError(t, env.srv, stack)
	time.Sleep(120 * time.Millisecond)
	if got := len(env.staff.Messages()); got != 2 {
		t.Fatalf("repeat after Investigating alerted again: %d messages; want 2", got)
	}
	tickets, err = env.store.ListTickets(ctx, board.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(tickets[0].Title, "(×5)") {
		t.Fatalf("recurrence was not recorded on the ticket: %q", tickets[0].Title)
	}
}

// TestErrorIntakeNotifyBoardOverride pins that notify_board delivers to the
// repo board that hosts the staff agent, not the database-only errors board.
func TestErrorIntakeNotifyBoardOverride(t *testing.T) {
	env := newSREErrorEnv(t, time.Second, "sre-board")
	ctx := context.Background()
	b := &db.Board{Name: "SRE Board", Slug: "sre-board", BaseBranch: "main"}
	if err := env.store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	postClientError(t, env.srv, "at x.ts:1")
	msgs := env.staff.Messages()
	if len(msgs) != 1 {
		t.Fatalf("got %d staff messages; want 1", len(msgs))
	}
	if msgs[0].BoardID != b.ID {
		t.Fatalf("alert board = %d; want host board %d", msgs[0].BoardID, b.ID)
	}
	if !strings.Contains(msgs[0].Text, "errors board ") {
		t.Fatalf("alert should name the errors board: %q", msgs[0].Text)
	}
}
