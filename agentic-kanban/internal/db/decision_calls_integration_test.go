package db_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/systemone"
	"github.com/jmelahman/kanban/internal/systemonetest"
)

func listAllDecisionCalls(t *testing.T, store *db.Store) []db.DecisionCall {
	t.Helper()
	rows, err := store.ListDecisionCalls(t.Context(), time.Unix(0, 0), time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// TestDecisionCallRetention pins that decision_calls is bounded: a write
// prunes rows older than DecisionCallRetention, rows inside it survive a
// reopen, and the row cap keeps only the newest rows.
func TestDecisionCallRetention(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kanban.db")
	store, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	now := time.Now()
	record := func(subject string, at time.Time) {
		t.Helper()
		if _, err := store.RecordDecisionCall(ctx, systemone.Call{CallSite: "test", Subject: subject, At: at}); err != nil {
			t.Fatal(err)
		}
	}
	record("inside", now.Add(-db.DecisionCallRetention+time.Hour))
	record("expired", now.Add(-db.DecisionCallRetention-time.Hour))

	// A recorded call through the wrapper also prunes.
	asker := systemone.Record(&systemonetest.Decision{WakeProbability: 0.5}, systemone.SiteNoticeAttention, store)
	if _, err := asker.Ask(ctx, "state", []systemone.Question{{ID: "attention", Type: systemone.KindNoul, Instructions: "x"}}); err != nil {
		t.Fatal(err)
	}

	rows := listAllDecisionCalls(t, store)
	if len(rows) != 2 || rows[0].Subject != "inside" || rows[1].CallSite != systemone.SiteNoticeAttention {
		t.Fatalf("rows after retention = %+v, want inside + the recorded call", rows)
	}

	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if store, err = db.Open(path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if got := len(listAllDecisionCalls(t, store)); got != 2 {
		t.Fatalf("rows after reopen = %d, want 2", got)
	}

	record("newest", time.Now())
	n, err := store.PruneDecisionCalls(ctx, time.Unix(0, 0), 2)
	if err != nil {
		t.Fatal(err)
	}
	rows = listAllDecisionCalls(t, store)
	if n != 1 || len(rows) != 2 || rows[1].Subject != "newest" || rows[0].Subject == "inside" {
		t.Fatalf("row cap pruned %d, left %+v; want the newest 2", n, rows)
	}
}
