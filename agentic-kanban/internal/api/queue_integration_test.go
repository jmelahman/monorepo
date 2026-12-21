package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
)

func TestBoardQueueEndpoint(t *testing.T) {
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())
	env := newEnv(t)
	ctx := context.Background()
	b := env.seedBoard("Queue Test")

	cols, err := env.store.ListColumns(ctx, b.ID)
	if err != nil {
		t.Fatalf("ListColumns: %v", err)
	}
	var readyColID int64
	for _, c := range cols {
		if c.Name == "Ready" {
			readyColID = c.ID
		}
	}
	if readyColID == 0 {
		col := &db.Column{BoardID: b.ID, Name: "Ready", Position: len(cols)}
		if err := env.store.CreateColumn(ctx, col); err != nil {
			t.Fatalf("CreateColumn Ready: %v", err)
		}
		readyColID = col.ID
	}

	getQueue := func() api.QueueSummary {
		t.Helper()
		resp, err := http.Get(fmt.Sprintf("%s/api/boards/%d/queue", env.srv.URL, b.ID))
		if err != nil {
			t.Fatalf("GET /queue: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /queue status=%d", resp.StatusCode)
		}
		var q api.QueueSummary
		if err := json.NewDecoder(resp.Body).Decode(&q); err != nil {
			t.Fatalf("decode queue: %v", err)
		}
		return q
	}

	// Empty board is idle.
	q := getQueue()
	if q.State != api.QueueStateIdle || q.QueuedCount != 0 {
		t.Fatalf("expected idle/0, got %+v", q)
	}

	// Add a Ready ticket -> stalled (no running workers and free slots).
	ticket := &db.Ticket{
		BoardID:  b.ID,
		ColumnID: readyColID,
		Title:    "Do the thing",
		Slug:     "do-the-thing",
	}
	if err := env.store.CreateTicket(ctx, ticket); err != nil {
		t.Fatalf("CreateTicket: %v", err)
	}
	q = getQueue()
	if q.State != api.QueueStateStalled || q.QueuedCount != 1 || q.QueueColumn != "Ready" {
		t.Fatalf("expected stalled/1 from Ready, got %+v", q)
	}

	// Configured director.harness_limits appear in queue harness_slots.
	env.initBoardFiles("Queue Test", &board.Director{
		MaxSessions:   6,
		HarnessLimits: map[string]int{"claude": 0, "agy": 2, "opencode": 4},
	})
	q = getQueue()
	if q.Slots != 6 {
		t.Fatalf("slots = %d, want 6", q.Slots)
	}
	for id, wantLimit := range map[string]int{"claude": 0, "agy": 2, "opencode": 4} {
		hs, ok := q.HarnessSlots[id]
		if !ok || hs.Used != 0 || hs.Limit == nil || *hs.Limit != wantLimit {
			t.Fatalf("harness_slots[%q] = %+v (ok=%v), want used=0 limit=%d", id, hs, ok, wantLimit)
		}
	}
}

// queueTestEnv seeds a file-backed board with the given columns, both in the
// database and in .board/board.json.
func queueTestEnv(t *testing.T, columns []string) (*testEnv, *db.Board, *board.Store, map[string]int64) {
	t.Helper()
	env := newEnv(t)
	ctx := context.Background()
	b := env.seedBoard("Queue Source")
	cols, err := env.store.ListColumns(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{}
	for _, c := range cols {
		ids[c.Name] = c.ID
	}
	keep := map[string]bool{}
	for _, name := range columns {
		keep[name] = true
	}
	for _, c := range cols {
		if !keep[c.Name] {
			if err := env.store.DeleteColumn(ctx, c.ID, ids[columns[0]]); err != nil {
				t.Fatalf("DeleteColumn %s: %v", c.Name, err)
			}
			delete(ids, c.Name)
		}
	}
	fs, err := board.Init(env.repoPath, board.Board{Name: "Queue Source", Columns: columns})
	if err != nil {
		t.Fatal(err)
	}
	return env, b, fs, ids
}

// addQueueTicket creates a ticket in column, both as a file and a row, as
// the file sync would.
func addQueueTicket(t *testing.T, env *testEnv, b *db.Board, fs *board.Store, colID int64, column, title string, position int) string {
	t.Helper()
	ft, err := fs.Create(board.Ticket{Title: title, Column: column}, "user")
	if err != nil {
		t.Fatal(err)
	}
	row := &db.Ticket{BoardID: b.ID, ColumnID: colID, Title: title, Slug: ft.Slug, Position: position}
	if err := env.store.CreateTicket(context.Background(), row); err != nil {
		t.Fatal(err)
	}
	return ft.Slug
}

func getQueueSummary(t *testing.T, env *testEnv, boardID int64) api.QueueSummary {
	t.Helper()
	resp := env.get(fmt.Sprintf("/api/boards/%d/queue", boardID))
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /queue status=%d", resp.StatusCode)
	}
	var q api.QueueSummary
	if err := json.NewDecoder(resp.Body).Decode(&q); err != nil {
		t.Fatal(err)
	}
	return q
}

// Without a Ready column the queue is Backlog, minus tickets waiting on the
// user's answer; answering the question puts the ticket back in the queue.
func TestBoardQueueFromBacklogSkipsOpenQuestions(t *testing.T) {
	env, b, fs, ids := queueTestEnv(t, []string{"Backlog", "Doing", "Review", "Done"})
	if q := getQueueSummary(t, env, b.ID); q.State != api.QueueStateIdle || q.QueuedCount != 0 || q.QueueColumn != "Backlog" {
		t.Fatalf("empty Backlog: %+v", q)
	}
	addQueueTicket(t, env, b, fs, ids["Backlog"], "Backlog", "First", 0)
	asked := addQueueTicket(t, env, b, fs, ids["Backlog"], "Backlog", "Needs a decision", 1)
	addQueueTicket(t, env, b, fs, ids["Doing"], "Doing", "In flight", 0)
	if _, err := fs.Ask(asked, "Which way?", []string{"a", "b"}, "director"); err != nil {
		t.Fatal(err)
	}
	q := getQueueSummary(t, env, b.ID)
	if q.QueuedCount != 1 || q.DoingCount != 1 || q.State != api.QueueStateStalled || q.Reason == "" {
		t.Fatalf("one open question: %+v", q)
	}
	if _, err := fs.Answer(asked, "a", "user"); err != nil {
		t.Fatal(err)
	}
	if q := getQueueSummary(t, env, b.ID); q.QueuedCount != 2 {
		t.Fatalf("answered question: %+v", q)
	}
}

// A board that still has a Ready column queues from Ready alone: Backlog
// doesn't count, and open questions aren't consulted.
func TestBoardQueueReadyFallback(t *testing.T) {
	env, b, fs, ids := queueTestEnv(t, []string{"Backlog", "Ready", "Doing", "Done"})
	addQueueTicket(t, env, b, fs, ids["Backlog"], "Backlog", "Not groomed", 0)
	asked := addQueueTicket(t, env, b, fs, ids["Ready"], "Ready", "Groomed", 0)
	if _, err := fs.Ask(asked, "Sure?", nil, "director"); err != nil {
		t.Fatal(err)
	}
	if q := getQueueSummary(t, env, b.ID); q.QueuedCount != 1 || q.QueueColumn != "Ready" {
		t.Fatalf("Ready fallback: %+v", q)
	}
}
