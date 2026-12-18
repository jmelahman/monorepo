package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/session"
)

func TestBoardStateTicketDecorationUsesRawSessionStatus(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := db.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := t.Context()

	board := &db.Board{Name: "Overlay", Slug: "overlay", BaseBranch: "main"}
	if err := store.CreateBoard(ctx, board); err != nil {
		t.Fatal(err)
	}
	cols, err := store.ListColumns(ctx, board.ID)
	if err != nil {
		t.Fatal(err)
	}
	newTicket := func(title, slug string) *db.Ticket {
		t.Helper()
		tk := &db.Ticket{BoardID: board.ID, ColumnID: cols[0].ID, Title: title, Slug: slug}
		if err := store.CreateTicket(ctx, tk); err != nil {
			t.Fatal(err)
		}
		return tk
	}
	stoppedTicket := newTicket("Stopped", "stopped")
	liveTicket := newTicket("Live", "live")

	stopped := &db.Session{TicketID: stoppedTicket.ID, WorktreePath: t.TempDir(), BranchName: "kanban/overlay/stopped", Status: db.SessionStatusStopped}
	if err := store.UpsertSession(ctx, stopped); err != nil {
		t.Fatal(err)
	}
	live := &db.Session{TicketID: liveTicket.ID, WorktreePath: t.TempDir(), BranchName: "kanban/overlay/live", Status: db.SessionStatusWorking}
	if err := store.UpsertSession(ctx, live); err != nil {
		t.Fatal(err)
	}

	h := &handlers{
		store:    store,
		sessions: session.NewManager(store, hooks.NewRunner(store)),
		autoReviews: map[int64]*autoReviewState{
			stopped.ID: {active: &autoReviewRun{sessionID: stopped.ID}},
			live.ID:    {active: &autoReviewRun{sessionID: live.ID}},
		},
	}

	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/boards/%d/state", board.ID), nil)
	req.SetPathValue("id", strconv.FormatInt(board.ID, 10))
	rec := httptest.NewRecorder()
	h.boardState(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("board state = %d %s", rec.Code, rec.Body.String())
	}
	var resp boardStateResp
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	active := map[string]*int64{}
	for _, tk := range resp.Tickets {
		active[tk.Slug] = tk.ActiveSessionID
	}
	if active["stopped"] != nil {
		t.Errorf("stopped session's ticket ActiveSessionID = %d under review overlay, want nil", *active["stopped"])
	}
	if active["live"] == nil || *active["live"] != live.ID {
		t.Errorf("live session's ticket ActiveSessionID = %v, want %d", active["live"], live.ID)
	}
	for _, sess := range resp.Sessions {
		if sess.Status != db.SessionStatusReviewing || sess.Activity != session.ActivityReviewing {
			t.Errorf("session %d response status/activity = %q/%q, want reviewing/reviewing", sess.ID, sess.Status, sess.Activity)
		}
	}
}
