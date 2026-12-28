package db_test

import (
	"context"
	"path/filepath"
	"strings"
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

func TestDecisionCallStateRedactionReviewsAndPruning(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	ctx := t.Context()

	// Defense-in-depth: RecordDecisionCall scrubs and bounds raw state even if
	// called directly without Recorder.
	longSecret := "Authorization: Bearer rawsecret42\n" + strings.Repeat("z", systemone.MaxStateBytes+100)
	ans := systemone.AnswerJSON(systemone.Result{
		"review_depth":      {Type: systemone.KindChoice, Choice: "skim the diff", Confidence: 0.7, Probabilities: map[string]float64{"skim the diff": 0.7, "full read": 0.3}},
		"attention_urgency": {Type: systemone.KindNoul, Noul: 0.2, Probabilities: map[string]float64{"true": 0.2, "false": 0.8}},
	})
	id1, err := store.RecordDecisionCall(ctx, systemone.Call{
		CallSite: systemone.SiteFinishedTriage,
		Subject:  "slug-1",
		Backend:  "kev",
		Model:    "kev-0.8b",
		State:    longSecret,
		Answer:   ans,
		Status:   systemone.StatusOK,
		At:       time.Now().Add(-2 * time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	got, revs, err := store.GetDecisionCall(ctx, id1)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got.State, "rawsecret42") || !strings.Contains(got.State, "Bearer [REDACTED]") || len(got.State) > systemone.MaxStateBytes {
		t.Fatalf("stored state not redacted/bounded: len=%d prefix=%q", len(got.State), got.State[:min(len(got.State), 100)])
	}
	if len(revs) != 0 {
		t.Fatalf("initial reviews = %+v, want empty", revs)
	}

	// Reviewing one of two questions still leaves the call in --unreviewed.
	if _, err := store.UpsertDecisionReview(ctx, db.DecisionReview{
		CallID: id1, QuestionID: "review_depth", Verdict: db.DecisionVerdictWrong, Expected: "full read", Note: "missed edge case", Reviewer: "director",
	}); err != nil {
		t.Fatal(err)
	}
	unrev, err := store.ListDecisionCallsFiltered(ctx, db.DecisionCallFilter{Unreviewed: true})
	if err != nil || len(unrev) != 1 || unrev[0].Call.ID != id1 {
		t.Fatalf("partially reviewed call should remain unreviewed: %+v, err=%v", unrev, err)
	}
	if unrev[0].Call.State != "" {
		t.Fatalf("ListDecisionCallsFiltered should omit state column, got len=%d", len(unrev[0].Call.State))
	}
	// Reviewing the second question removes it from --unreviewed.
	if _, err := store.UpsertDecisionReview(ctx, db.DecisionReview{
		CallID: id1, QuestionID: "attention_urgency", Verdict: db.DecisionVerdictCorrect, Reviewer: "director",
	}); err != nil {
		t.Fatal(err)
	}
	unrev, err = store.ListDecisionCallsFiltered(ctx, db.DecisionCallFilter{Unreviewed: true})
	if err != nil || len(unrev) != 0 {
		t.Fatalf("fully reviewed call should not appear unreviewed: %+v, err=%v", unrev, err)
	}

	// SQL --unreviewed + LIMIT skips reviewed/timeout/empty-answer rows and honors Limit.
	singleAns := systemone.AnswerJSON(systemone.Result{
		"worker_state": {Type: systemone.KindChoice, Choice: "progressing", Confidence: 0.9, Probabilities: map[string]float64{"progressing": 0.9, "looping": 0.1}},
	})
	base := time.Now().Add(-time.Hour)
	idOldUnrev, err := store.RecordDecisionCall(ctx, systemone.Call{
		CallSite: systemone.SiteCheckinWorkerState, Subject: "old-unrev", Model: "kev-4b",
		State: "huge state", Answer: singleAns, Status: systemone.StatusOK, At: base,
	})
	if err != nil {
		t.Fatal(err)
	}
	idMidUnrev, err := store.RecordDecisionCall(ctx, systemone.Call{
		CallSite: systemone.SiteCheckinWorkerState, Subject: "mid-unrev", Model: "kev-4b",
		State: "huge state", Answer: singleAns, Status: systemone.StatusOK, At: base.Add(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.RecordDecisionCall(ctx, systemone.Call{
		CallSite: systemone.SiteCheckinWorkerState, Subject: "timeout-row", Model: "kev-4b",
		State: "huge state", Status: systemone.StatusTimeout, Error: "context deadline exceeded", At: base.Add(2 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RecordDecisionCall(ctx, systemone.Call{
		CallSite: systemone.SiteCheckinWorkerState, Subject: "empty-ans", Model: "kev-4b",
		Answer: "{}", Status: systemone.StatusOK, At: base.Add(3 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	idNewUnrev, err := store.RecordDecisionCall(ctx, systemone.Call{
		CallSite: systemone.SiteCheckinWorkerState, Subject: "new-unrev", Model: "kev-4b",
		State: "huge state", Answer: singleAns, Status: systemone.StatusOK, At: base.Add(4 * time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = idOldUnrev
	limited, err := store.ListDecisionCallsFiltered(ctx, db.DecisionCallFilter{Unreviewed: true, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(limited) != 2 || limited[0].Call.ID != idNewUnrev || limited[1].Call.ID != idMidUnrev {
		t.Fatalf("limited unreviewed = %+v; want [%d, %d]", limited, idNewUnrev, idMidUnrev)
	}
	if limited[0].Call.State != "" || limited[1].Call.State != "" {
		t.Fatalf("limited unreviewed should omit state column")
	}

	// Pruning the call also prunes its reviews.
	if _, err := store.PruneDecisionCalls(ctx, time.Now(), 0); err != nil {
		t.Fatal(err)
	}
	inWin, err := store.ListDecisionReviewsInWindow(ctx, time.Unix(0, 0), time.Now().Add(time.Hour))
	if err != nil || len(inWin) != 0 {
		t.Fatalf("pruned call left orphaned reviews: %+v, err=%v", inWin, err)
	}
}
