package db_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
)

func TestMetaReviewStore(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()
	mkBoard := func(slug string) (*db.Board, []db.Column, *db.Ticket) {
		t.Helper()
		b := &db.Board{Name: slug, Slug: slug, BaseBranch: "main"}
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
		return b, cols, tk
	}
	b, cols, tk := mkBoard("a")
	other, _, _ := mkBoard("b")
	tk2 := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: "trace 2", Slug: "trace-2"}
	if err := store.CreateTicket(ctx, tk2); err != nil {
		t.Fatal(err)
	}
	sess := func(ticket *db.Ticket) *db.Session {
		t.Helper()
		s := &db.Session{TicketID: ticket.ID, Status: db.SessionStatusStopped}
		if err := store.UpsertSession(ctx, s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	s1, s2 := sess(tk), sess(tk2)
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	rev := db.MetaReview{
		SessionID: s1.ID, BoardID: b.ID, TicketSlug: "trace", Harness: "claude", Model: "small",
		Category: "tests", RootCause: "go test looped", Evidence: []string{"r:1", "r:2"},
		Cause: "environment", SuggestedFix: "Pin the dependency", Confidence: 0.9,
		DedupeKey: "k1", CreatedAt: t0,
	}
	got, err := store.UpsertMetaReview(ctx, rev)
	if err != nil {
		t.Fatal(err)
	}
	if !got.CreatedAt.Equal(t0) || got.SessionID != s1.ID {
		t.Fatalf("upsert = %+v", got)
	}
	rev2 := rev
	rev2.SessionID, rev2.RootCause, rev2.DedupeKey, rev2.CreatedAt = s2.ID, "other cause", "k2", t0.Add(time.Hour)
	if _, err := store.UpsertMetaReview(ctx, rev2); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpsertMetaReview(ctx, db.MetaReview{
		SessionID: s1.ID, BoardID: other.ID, Category: "spec", RootCause: "updated", Cause: "spec",
		Evidence: []string{}, Confidence: 0.4, CreatedAt: t0.Add(2 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	updated, err := store.GetMetaReview(ctx, s1.ID)
	if err != nil || updated == nil {
		t.Fatalf("get s1: %+v, %v", updated, err)
	}
	if updated.RootCause != "updated" || updated.Category != "spec" || updated.Cause != "spec" ||
		updated.BoardID != other.ID || updated.Confidence != 0.4 || len(updated.Evidence) != 0 {
		t.Fatalf("updated = %+v", updated)
	}
	missing, err := store.GetMetaReview(ctx, 99999)
	if err != nil || missing != nil {
		t.Fatalf("missing = %+v, %v", missing, err)
	}

	all, err := store.ListMetaReviews(ctx, db.MetaReviewFilter{})
	if err != nil || len(all) != 2 || all[0].SessionID != s1.ID || all[1].SessionID != s2.ID {
		t.Fatalf("all = %+v, %v", all, err)
	}
	justOther, err := store.ListMetaReviews(ctx, db.MetaReviewFilter{BoardID: other.ID})
	if err != nil || len(justOther) != 1 || justOther[0].SessionID != s1.ID {
		t.Fatalf("board filter = %+v, %v", justOther, err)
	}
	since, err := store.ListMetaReviews(ctx, db.MetaReviewFilter{Since: t0.Add(90 * time.Minute)})
	if err != nil || len(since) != 1 || since[0].SessionID != s1.ID {
		t.Fatalf("since = %+v, %v", since, err)
	}
	limited, err := store.ListMetaReviews(ctx, db.MetaReviewFilter{Limit: 1})
	if err != nil || len(limited) != 1 || limited[0].SessionID != s1.ID {
		t.Fatalf("limit = %+v, %v", limited, err)
	}
	if n, err := store.CountMetaReviewsSince(ctx, 0, t0); err != nil || n != 2 {
		t.Fatalf("count all = %d, %v", n, err)
	}
	if n, err := store.CountMetaReviewsSince(ctx, b.ID, t0); err != nil || n != 1 {
		t.Fatalf("count board = %d, %v", n, err)
	}
	if n, err := store.CountMetaReviewsSince(ctx, other.ID, t0); err != nil || n != 1 {
		t.Fatalf("count board = %d, %v", n, err)
	}

	if _, err := store.UpsertSessionFriction(ctx, db.SessionFriction{
		SessionID: s2.ID, BoardID: b.ID, TicketSlug: "trace", Score: 41, Flagged: true,
		Signals: json.RawMessage(`{"score":41}`), Sources: []string{"a.jsonl"}, AnalyzedAt: t0,
	}); err != nil {
		t.Fatal(err)
	}
	row, err := store.GetSessionFriction(ctx, s2.ID)
	if err != nil || row == nil || row.MetaReview == nil || row.MetaReview.RootCause != "other cause" || len(row.MetaReview.Evidence) != 2 {
		t.Fatalf("attached get = %+v, %v", row, err)
	}
	rows, err := store.ListSessionFriction(ctx, db.SessionFrictionFilter{BoardID: b.ID})
	if err != nil || len(rows) != 1 || rows[0].MetaReview == nil || rows[0].MetaReview.DedupeKey != "k2" {
		t.Fatalf("attached list = %+v, %v", rows, err)
	}
	if err := store.DeleteSession(ctx, s2.ID); err != nil {
		t.Fatal(err)
	}
	if gone, err := store.GetMetaReview(ctx, s2.ID); err != nil || gone != nil {
		t.Fatalf("verdict survived session delete: %+v, %v", gone, err)
	}
}

func TestReserveMetaReviewAttempt(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()
	mkBoard := func(slug string) int64 {
		t.Helper()
		b := &db.Board{Name: slug, Slug: slug, BaseBranch: "main"}
		if err := store.CreateBoard(ctx, b); err != nil {
			t.Fatal(err)
		}
		return b.ID
	}
	boardA, boardB := mkBoard("a"), mkBoard("b")
	day := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	at := day.Add(12 * time.Hour)

	for i := 1; i <= 2; i++ {
		ok, count, err := store.ReserveMetaReviewAttempt(ctx, boardA, int64(i), day, at.Add(time.Duration(i)*time.Second), 2)
		if err != nil || !ok || count != 0 {
			t.Fatalf("reserve %d = %v, %d, %v", i, ok, count, err)
		}
	}
	if ok, count, err := store.ReserveMetaReviewAttempt(ctx, boardA, 3, day, at, 2); err != nil || ok || count != 2 {
		t.Fatalf("over cap = %v, %d, %v; want false, 2, nil", ok, count, err)
	}
	// Another board and the next UTC day have their own budgets.
	if ok, _, err := store.ReserveMetaReviewAttempt(ctx, boardB, 1, day, at, 1); err != nil || !ok {
		t.Fatalf("other board = %v, %v", ok, err)
	}
	next := day.Add(24 * time.Hour)
	if ok, _, err := store.ReserveMetaReviewAttempt(ctx, boardA, 1, next, next.Add(time.Hour), 2); err != nil || !ok {
		t.Fatalf("next day = %v, %v", ok, err)
	}
	if n, err := store.CountMetaReviewAttemptsSince(ctx, boardA, day); err != nil || n != 3 {
		t.Fatalf("attempts today = %d, %v; want 3", n, err)
	}

	// Concurrent reservations over a pool of connections never exceed the cap.
	disk, err := db.Open(filepath.Join(t.TempDir(), "meta.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = disk.Close() })
	boardC := &db.Board{Name: "c", Slug: "c", BaseBranch: "main"}
	if err := disk.CreateBoard(ctx, boardC); err != nil {
		t.Fatal(err)
	}
	const racers = 24
	var wg sync.WaitGroup
	results := make(chan bool, racers)
	for i := range racers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ok, _, err := disk.ReserveMetaReviewAttempt(ctx, boardC.ID, int64(i+1), day, at, 3)
			if err != nil {
				t.Errorf("reserve: %v", err)
			}
			results <- ok
		}(i)
	}
	wg.Wait()
	close(results)
	reserved := 0
	for ok := range results {
		if ok {
			reserved++
		}
	}
	if reserved != 3 {
		t.Fatalf("concurrent reservations = %d; want 3", reserved)
	}
}

func TestClaimNewMetaReviews(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := context.Background()
	mkBoard := func(slug string) *db.Board {
		t.Helper()
		b := &db.Board{Name: slug, Slug: slug, BaseBranch: "main"}
		if err := store.CreateBoard(ctx, b); err != nil {
			t.Fatal(err)
		}
		return b
	}
	b := mkBoard("a")
	other := mkBoard("b")
	mkSess := func(boardID, columnID int64, slug string) int64 {
		t.Helper()
		tk := &db.Ticket{BoardID: boardID, ColumnID: columnID, Title: slug, Slug: slug}
		if err := store.CreateTicket(ctx, tk); err != nil {
			t.Fatal(err)
		}
		s := &db.Session{TicketID: tk.ID, Status: db.SessionStatusStopped}
		if err := store.UpsertSession(ctx, s); err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	upsert := func(boardID, sessionID int64, minute int) {
		t.Helper()
		if _, err := store.UpsertMetaReview(ctx, db.MetaReview{
			SessionID: sessionID, BoardID: boardID, TicketSlug: "trace",
			Category: "tests", RootCause: "go test looped", Evidence: []string{"r:1"},
			Cause: "agent", SuggestedFix: "Fix the test", Confidence: 0.8,
			CreatedAt: t0.Add(time.Duration(minute) * time.Minute),
		}); err != nil {
			t.Fatal(err)
		}
	}
	colsA, err := store.ListColumns(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	colsB, err := store.ListColumns(ctx, other.ID)
	if err != nil {
		t.Fatal(err)
	}
	s1 := mkSess(b.ID, colsA[0].ID, "one")
	s2 := mkSess(b.ID, colsA[0].ID, "two")
	s3 := mkSess(b.ID, colsA[0].ID, "three")
	sOther := mkSess(other.ID, colsB[0].ID, "other")
	upsert(b.ID, s1, 0)
	upsert(b.ID, s2, 60)
	upsert(b.ID, s3, 120)
	upsert(other.ID, sOther, 0)

	got, total, err := store.ClaimNewMetaReviews(ctx, b.ID, 2, t0.Add(3*time.Hour))
	if err != nil || total != 3 || len(got) != 2 || got[0].SessionID != s3 || got[1].SessionID != s2 {
		t.Fatalf("first claim = %+v total=%d err=%v; want newest 2 of 3", got, total, err)
	}
	got, total, err = store.ClaimNewMetaReviews(ctx, b.ID, 2, t0.Add(3*time.Hour))
	if err != nil || total != 1 || len(got) != 1 || got[0].SessionID != s1 {
		t.Fatalf("second claim = %+v total=%d err=%v; want remaining s1", got, total, err)
	}
	if got, total, err := store.ClaimNewMetaReviews(ctx, b.ID, 2, t0.Add(3*time.Hour)); err != nil || total != 0 || len(got) != 0 {
		t.Fatalf("third claim = %+v total=%d err=%v; want none", got, total, err)
	}
	if got, total, err := store.ClaimNewMetaReviews(ctx, other.ID, 2, t0.Add(3*time.Hour)); err != nil || total != 1 || len(got) != 1 || got[0].SessionID != sOther {
		t.Fatalf("other board claim = %+v total=%d err=%v", got, total, err)
	}
	// A replacement verdict for an announced session is unannounced again.
	upsert(b.ID, s2, 240)
	if got, total, err := store.ClaimNewMetaReviews(ctx, b.ID, 2, t0.Add(4*time.Hour)); err != nil || total != 1 || len(got) != 1 || got[0].SessionID != s2 {
		t.Fatalf("replacement claim = %+v total=%d err=%v; want s2", got, total, err)
	}
}
