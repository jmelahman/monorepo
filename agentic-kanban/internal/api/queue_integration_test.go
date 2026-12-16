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
	if q.State != api.QueueStateIdle || q.ReadyCount != 0 {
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
	if q.State != api.QueueStateStalled || q.ReadyCount != 1 {
		t.Fatalf("expected stalled/1, got %+v", q)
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
