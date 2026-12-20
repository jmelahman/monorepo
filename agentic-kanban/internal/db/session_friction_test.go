package db_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
)

func TestSessionFrictionUpsertKeepsFirstFlag(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()
	b := &db.Board{Name: "a", Slug: "a", BaseBranch: "main"}
	if err := store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	cols, err := store.ListColumns(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: "trace", Slug: "trace"}
	if err := store.CreateTicket(ctx, tk); err != nil {
		t.Fatal(err)
	}
	sess := &db.Session{TicketID: tk.ID, Status: db.SessionStatusStopped}
	if err := store.UpsertSession(ctx, sess); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	put := func(score int, flagged bool, at time.Time) db.SessionFriction {
		t.Helper()
		got, err := store.UpsertSessionFriction(ctx, db.SessionFriction{
			SessionID: sess.ID, BoardID: b.ID, TicketSlug: "t", Harness: "claude", Score: score,
			Flagged: flagged, Signals: json.RawMessage(`{"score":1}`), Sources: []string{"a.jsonl"},
			AnalyzedAt: at,
		})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	if got := put(10, false, t0); got.FlaggedAt != nil || got.Score != 10 {
		t.Fatalf("unflagged insert = %+v", got)
	}
	if got := put(55, true, t0.Add(time.Hour)); got.FlaggedAt == nil || !got.FlaggedAt.Equal(t0.Add(time.Hour)) {
		t.Fatalf("first flag = %+v", got.FlaggedAt)
	}
	if got := put(60, true, t0.Add(2*time.Hour)); !got.FlaggedAt.Equal(t0.Add(time.Hour)) || got.Score != 60 {
		t.Fatalf("re-analysis moved flagged_at: %+v", got)
	}

	newly, err := store.ListSessionFriction(ctx, db.SessionFrictionFilter{BoardID: b.ID, FlaggedOnly: true, Since: t0.Add(90 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if len(newly) != 0 {
		t.Fatalf("flagged before since still listed: %+v", newly)
	}
	all, err := store.ListSessionFriction(ctx, db.SessionFrictionFilter{FlaggedOnly: true})
	if err != nil || len(all) != 1 || all[0].Sources[0] != "a.jsonl" || string(all[0].Signals) != `{"score":1}` {
		t.Fatalf("list = %+v, %v", all, err)
	}

	if got := put(5, false, t0.Add(3*time.Hour)); got.FlaggedAt != nil || got.Flagged {
		t.Fatalf("unflag kept flagged_at: %+v", got)
	}
}
