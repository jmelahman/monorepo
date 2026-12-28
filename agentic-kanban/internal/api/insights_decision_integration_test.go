package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/kanbantest"
	"github.com/jmelahman/kanban/internal/systemone"
)

// TestInsightsDecisionJoinsCallsToOutcomes pins the decision section: hit
// rate, p95 latency, queue depth, and the joins from a skim to a later
// CHANGES NEEDED review and from a wake to an error closed as noise. It is
// server-wide, so a board-scoped report shows the same numbers.
func TestInsightsDecisionJoinsCallsToOutcomes(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	now := time.Now().UTC()
	work := e.seedBoard("Work")
	fs, err := board.Init(e.repoPath, board.Board{Name: work.Name, Columns: []string{"Backlog", "Review"}})
	if err != nil {
		t.Fatal(err)
	}
	fileTicket := func(title string, notes ...board.Note) string {
		t.Helper()
		tk, err := fs.Create(board.Ticket{Title: title, Column: "Review"}, "worker")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fs.Update(tk.Slug, "worker", func(t *board.Ticket) error {
			t.Notes = notes
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return tk.Slug
	}
	callAt := now.Add(-2 * time.Hour)
	bad := fileTicket("skimmed then rejected",
		board.Note{At: callAt.Add(-time.Hour), Author: "auto-review", Text: "Auto-review (round 1): CHANGES NEEDED — before the skim"},
		board.Note{At: callAt.Add(-time.Hour), Author: "auto-review", Text: "Auto-review (round 2): LGTM"},
	)
	late := fileTicket("skimmed then rejected later",
		board.Note{At: callAt.Add(time.Hour), Author: "auto-review", Text: "Auto-review (round 1): CHANGES NEEDED — missed a case"},
	)
	full := fileTicket("read in full",
		board.Note{At: callAt.Add(time.Hour), Author: "auto-review", Text: "Auto-review (round 1): CHANGES NEEDED"},
	)

	errBoard := &db.Board{Name: "Errors", Slug: "errors", Kind: db.BoardKindErrors, BaseBranch: "main"}
	if err := e.store.CreateBoard(ctx, errBoard); err != nil {
		t.Fatal(err)
	}
	errCols, err := e.store.ListColumns(ctx, errBoard.ID)
	if err != nil || len(errCols) == 0 {
		t.Fatalf("errors columns: %v, %v", errCols, err)
	}
	for slug, body := range map[string]string{"noisy-error": "boom\n\nNoise: duplicate of a known flake", "real-error": "boom"} {
		if err := e.store.CreateTicket(ctx, &db.Ticket{BoardID: errBoard.ID, ColumnID: errCols[0].ID, Title: slug, Slug: slug, Body: body}); err != nil {
			t.Fatal(err)
		}
	}

	record := func(c systemone.Call, outcome string, applied bool) {
		t.Helper()
		if c.At.IsZero() {
			c.At = callAt
		}
		id, err := e.store.RecordDecisionCall(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		if applied {
			if err := e.store.MarkDecisionCallApplied(ctx, id, outcome); err != nil {
				t.Fatal(err)
			}
		}
	}
	ms := time.Millisecond
	record(systemone.Call{CallSite: systemone.SiteFinishedTriage, BoardID: work.ID, Subject: bad, Latency: 100 * ms}, systemone.OutcomeSkim, true)
	record(systemone.Call{CallSite: systemone.SiteFinishedTriage, BoardID: work.ID, Subject: late, Latency: 200 * ms}, systemone.OutcomeSkim, true)
	record(systemone.Call{CallSite: systemone.SiteFinishedTriage, BoardID: work.ID, Subject: full, Latency: 300 * ms}, "full", true)
	record(systemone.Call{CallSite: systemone.SiteFinishedTriage, BoardID: work.ID, Subject: full, Latency: 2000 * ms, Error: "timeout"}, "", false)
	record(systemone.Call{CallSite: systemone.SiteErrorPreTriage, BoardID: errBoard.ID, Subject: "noisy-error", Latency: 50 * ms}, systemone.OutcomeWake, true)
	record(systemone.Call{CallSite: systemone.SiteErrorPreTriage, BoardID: errBoard.ID, Subject: "real-error", Latency: 60 * ms}, systemone.OutcomeWake, true)
	record(systemone.Call{CallSite: systemone.SiteErrorPreTriage, BoardID: errBoard.ID, Subject: "real-error", Latency: 70 * ms}, systemone.OutcomeBatch, true)
	record(systemone.Call{CallSite: systemone.SiteNoticeAttention, Subject: "a", Latency: 10 * ms, QueueDepth: new(1)}, "", true)
	record(systemone.Call{CallSite: systemone.SiteNoticeAttention, Subject: "b", Latency: 20 * ms, QueueDepth: new(4)}, "", true)
	// Outside the 24h window.
	record(systemone.Call{CallSite: systemone.SiteNoticeAttention, Subject: "old", Latency: 9000 * ms, QueueDepth: new(50), At: now.Add(-48 * time.Hour)}, "", true)

	other := &db.Board{Name: "Other", Slug: "other", RepoPath: t.TempDir(), BaseBranch: "main"}
	if err := e.store.CreateBoard(ctx, other); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"", fmt.Sprintf("&board_id=%d", other.ID)} {
		resp := e.get("/api/insights?hours=24" + query)
		body := readBody(t, resp)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("insights status=%d: %s", resp.StatusCode, body)
		}
		var got api.InsightsResponse
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatal(err)
		}
		d := got.Decision
		if d.Scope != "server-wide" || d.Calls != 9 || d.Errors != 1 || d.Applied != 8 {
			t.Fatalf("scope %q: decision totals = %+v", query, d)
		}
		if d.HitRate == nil || *d.HitRate != 8.0/9 || d.LatencyP95MS == nil || *d.LatencyP95MS != 2000 {
			t.Fatalf("scope %q: hit rate / p95 = %v / %v", query, d.HitRate, d.LatencyP95MS)
		}
		if len(d.Sites) != 3 || d.Sites[0].CallSite != systemone.SiteErrorPreTriage || d.Sites[1].CallSite != systemone.SiteFinishedTriage ||
			d.Sites[1].Calls != 4 || d.Sites[1].Errors != 1 || *d.Sites[1].LatencyP95MS != 2000 || *d.Sites[2].LatencyP95MS != 20 {
			t.Fatalf("scope %q: sites = %+v", query, d.Sites)
		}
		if q := d.QueueDepth; q.Samples != 2 || q.Max != 4 || q.Mean == nil || *q.Mean != 2.5 {
			t.Fatalf("scope %q: queue depth = %+v", query, q)
		}
		o := d.Outcomes
		if o.SkimCalls != 2 || o.SkimChangesNeeded != 1 || *o.SkimChangesNeededRate != 0.5 ||
			o.WakeCalls != 2 || o.WakeNoise != 1 || *o.WakeNoiseRate != 0.5 {
			t.Fatalf("scope %q: outcomes = %+v", query, o)
		}
	}
}

// TestInsightsDecisionAccuracyAndModelSeparation pins that accuracy comes only
// from reviewed answered calls (timeouts/errors never count as wrong, unsure
// is excluded from the accuracy denominator) and that different models are
// never mixed: Sites holds the configured model and OtherModels keeps earlier
// models separate.
func TestInsightsDecisionAccuracyAndModelSeparation(t *testing.T) {
	e := newEnvWith(t, kanbantest.Options{DecisionModel: "kev-4b"})
	ctx := t.Context()
	now := time.Now().UTC()
	at := now.Add(-time.Hour)

	ans := systemone.AnswerJSON(systemone.Result{
		"worker_state": {Type: systemone.KindChoice, Choice: "progressing", Confidence: 0.9, Probabilities: map[string]float64{"progressing": 0.9, "looping": 0.1}},
	})
	add := func(site, model, status, errText string, latencyMS int64, verdict string) {
		t.Helper()
		c := systemone.Call{
			CallSite: site,
			Backend:  "kev",
			Model:    model,
			Latency:  time.Duration(latencyMS) * time.Millisecond,
			Status:   status,
			Error:    errText,
			At:       at,
		}
		if status == systemone.StatusOK {
			c.Answer = ans
		}
		id, err := e.store.RecordDecisionCall(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		if verdict != "" {
			if _, err := e.store.UpsertDecisionReview(ctx, db.DecisionReview{
				CallID: id, QuestionID: "worker_state", Verdict: verdict, Reviewer: "director",
			}); err != nil {
				t.Fatal(err)
			}
		}
	}

	// Configured model kev-4b on checkin_worker_state: 10 correct, 2 wrong, 1 unsure,
	// 1 timeout, 1 error -> 15 calls, 13 answered, 1 timeout, 2 errors, 12 reviewed, 10/12 accuracy.
	for range 10 {
		add(systemone.SiteCheckinWorkerState, "kev-4b", systemone.StatusOK, "", 1200, db.DecisionVerdictCorrect)
	}
	for range 2 {
		add(systemone.SiteCheckinWorkerState, "kev-4b", systemone.StatusOK, "", 1800, db.DecisionVerdictWrong)
	}
	add(systemone.SiteCheckinWorkerState, "kev-4b", systemone.StatusOK, "", 1500, db.DecisionVerdictUnsure)
	add(systemone.SiteCheckinWorkerState, "kev-4b", systemone.StatusTimeout, "context deadline exceeded", 30000, "")
	add(systemone.SiteCheckinWorkerState, "kev-4b", systemone.StatusError, "http 500", 50, "")

	// Earlier model kev-0.8b on the SAME site: 5 wrong — must NEVER mix into kev-4b!
	for range 5 {
		add(systemone.SiteCheckinWorkerState, "kev-0.8b", systemone.StatusOK, "", 500, db.DecisionVerdictWrong)
	}

	resp := e.get("/api/insights?hours=24")
	body := readBody(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("insights status=%d: %s", resp.StatusCode, body)
	}
	var got api.InsightsResponse
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	d := got.Decision
	if d.ConfiguredModel != "kev-4b" || d.MinReviewed != api.DecisionMinReviewed {
		t.Fatalf("configured/min = %q / %d", d.ConfiguredModel, d.MinReviewed)
	}
	if len(d.Sites) != 1 || len(d.OtherModels) != 1 {
		t.Fatalf("sites=%+v other_models=%+v; want 1 each", d.Sites, d.OtherModels)
	}
	cur := d.Sites[0]
	if cur.Model != "kev-4b" || cur.Calls != 15 || cur.Answered != 13 || cur.Timeouts != 1 || cur.Errors != 2 ||
		cur.Reviewed != 12 || cur.Correct != 10 || cur.Wrong != 2 || cur.Unsure != 1 {
		t.Fatalf("configured site = %+v", cur)
	}
	if cur.Accuracy == nil || *cur.Accuracy != 10.0/12.0 {
		t.Fatalf("accuracy = %v; want 10/12 (unsure/timeouts/errors excluded)", cur.Accuracy)
	}
	old := d.OtherModels[0]
	if old.Model != "kev-0.8b" || old.Calls != 5 || old.Reviewed != 5 || old.Wrong != 5 || old.Accuracy == nil || *old.Accuracy != 0 {
		t.Fatalf("other model = %+v", old)
	}
}

// TestInsightsDecisionUnsetModelNeverLetsUnnamedTimeoutWin pins two cases when
// [decision].model is unset:
//  1. 12 reviewed kev-4b answers followed by a newer timeout with model "" must
//     keep kev-4b primary in Sites and surface the unnamed timeout separately
//     as "unknown model" (never letting "" win over a named model).
//  2. Once the running backend reports a model (Kev.Model()), Insights prefers
//     that reported model over whichever model happened to have the newest row.
func TestInsightsDecisionUnsetModelNeverLetsUnnamedTimeoutWin(t *testing.T) {
	ans := systemone.AnswerJSON(systemone.Result{
		"review_depth": {
			Type: systemone.KindChoice, Choice: "full read", Confidence: 0.85,
			Probabilities: map[string]float64{"skim the diff": 0.1, "full read": 0.85, "full read plus rerun checks": 0.05},
		},
	})

	t.Run("unnamed newer timeout does not displace kev-4b", func(t *testing.T) {
		e := newEnv(t) // unset DecisionModel, no backend reporting yet
		ctx := t.Context()
		now := time.Now().UTC()

		for i := range 12 {
			id, err := e.store.RecordDecisionCall(ctx, systemone.Call{
				CallSite: systemone.SiteFinishedTriage,
				Backend:  "kev",
				Model:    "kev-4b",
				Latency:  900 * time.Millisecond,
				Answer:   ans,
				Status:   systemone.StatusOK,
				At:       now.Add(-time.Hour + time.Duration(i)*time.Minute),
			})
			if err != nil {
				t.Fatal(err)
			}
			verdict := db.DecisionVerdictCorrect
			if i >= 10 {
				verdict = db.DecisionVerdictWrong
			}
			if _, err := e.store.UpsertDecisionReview(ctx, db.DecisionReview{
				CallID: id, QuestionID: "review_depth", Verdict: verdict, Reviewer: "director",
			}); err != nil {
				t.Fatal(err)
			}
		}

		// Newer timeout recorded after restart before Kev answered once -> model "".
		if _, err := e.store.RecordDecisionCall(ctx, systemone.Call{
			CallSite: systemone.SiteFinishedTriage,
			Backend:  "kev",
			Model:    "",
			Latency:  30 * time.Second,
			Status:   systemone.StatusTimeout,
			Error:    "context deadline exceeded",
			At:       now.Add(-5 * time.Minute),
		}); err != nil {
			t.Fatal(err)
		}

		resp := e.get("/api/insights?hours=24")
		body := readBody(t, resp)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("insights status=%d: %s", resp.StatusCode, body)
		}
		var got api.InsightsResponse
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatal(err)
		}
		d := got.Decision
		if len(d.Sites) != 1 || d.Sites[0].Model != "kev-4b" || d.Sites[0].Calls != 12 || d.Sites[0].Reviewed != 12 {
			t.Fatalf("sites = %+v; want kev-4b with 12 reviewed answers", d.Sites)
		}
		if d.Sites[0].Accuracy == nil || *d.Sites[0].Accuracy != 10.0/12.0 {
			t.Fatalf("kev-4b accuracy = %v; want 10/12", d.Sites[0].Accuracy)
		}
		if len(d.OtherModels) != 1 || d.OtherModels[0].Model != api.DecisionUnknownModel ||
			d.OtherModels[0].Calls != 1 || d.OtherModels[0].Timeouts != 1 {
			t.Fatalf("other_models = %+v; want 1 timeout under %q", d.OtherModels, api.DecisionUnknownModel)
		}
	})

	t.Run("prefers model last reported by running backend over newest call", func(t *testing.T) {
		kevSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"model":"kev-4b","answers":{"q":{"type":"noul","noul":0.7}}}`))
		}))
		t.Cleanup(kevSrv.Close)

		kev := systemone.NewKev(kevSrv.URL)
		e := newEnvWith(t, kanbantest.Options{Triage: kev})
		ctx := t.Context()
		now := time.Now().UTC()

		// Older kev-4b call and newer kev-0.8b call in the database.
		if _, err := e.store.RecordDecisionCall(ctx, systemone.Call{
			CallSite: systemone.SiteFinishedTriage, Backend: "kev", Model: "kev-4b",
			Latency: 500 * time.Millisecond, Answer: ans, Status: systemone.StatusOK, At: now.Add(-2 * time.Hour),
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.store.RecordDecisionCall(ctx, systemone.Call{
			CallSite: systemone.SiteFinishedTriage, Backend: "kev", Model: "kev-0.8b",
			Latency: 500 * time.Millisecond, Answer: ans, Status: systemone.StatusOK, At: now.Add(-5 * time.Minute),
		}); err != nil {
			t.Fatal(err)
		}

		// The running Kev backend answers once and reports "kev-4b".
		if _, err := kev.Ask(ctx, "state", []systemone.Question{{ID: "q", Type: systemone.KindNoul, Instructions: "x"}}); err != nil {
			t.Fatal(err)
		}

		resp := e.get("/api/insights?hours=24")
		body := readBody(t, resp)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("insights status=%d: %s", resp.StatusCode, body)
		}
		var got api.InsightsResponse
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatal(err)
		}
		d := got.Decision
		if d.ConfiguredModel != "kev-4b" {
			t.Fatalf("configured_model = %q; want kev-4b from running backend", d.ConfiguredModel)
		}
		if len(d.Sites) != 1 || d.Sites[0].Model != "kev-4b" {
			t.Fatalf("sites = %+v; want kev-4b primary", d.Sites)
		}
		if len(d.OtherModels) != 1 || d.OtherModels[0].Model != "kev-0.8b" {
			t.Fatalf("other_models = %+v; want kev-0.8b separate", d.OtherModels)
		}
	})
}
