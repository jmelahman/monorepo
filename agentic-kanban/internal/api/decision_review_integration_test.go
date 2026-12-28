package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/systemone"
)

func TestDecisionReviewAPIAuthAndWorkflow(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	now := time.Now().UTC()

	// Seed: a multi-question finished_triage call, a single-question checkin call,
	// and a timed-out call.
	triageID, err := e.store.RecordDecisionCall(ctx, systemone.Call{
		CallSite: systemone.SiteFinishedTriage,
		BoardID:  1,
		Subject:  "fix-auth",
		Backend:  "kev",
		Model:    "kev-0.8b",
		Latency:  1200 * time.Millisecond,
		State:    "Finished worker turn\nAuthorization: Bearer topsecret-token\n",
		Answer: systemone.AnswerJSON(systemone.Result{
			"review_depth": {
				Type: systemone.KindChoice, Choice: "skim the diff", Confidence: 0.78,
				Probabilities: map[string]float64{"skim the diff": 0.78, "full read": 0.15, "full read plus rerun checks": 0.07},
			},
			"attention_urgency": {
				Type: systemone.KindNoul, Noul: 0.31,
				Probabilities: map[string]float64{"true": 0.31, "false": 0.69},
			},
		}),
		Status: systemone.StatusOK,
		At:     now.Add(-2 * time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	checkinID, err := e.store.RecordDecisionCall(ctx, systemone.Call{
		CallSite: systemone.SiteCheckinWorkerState,
		BoardID:  1,
		Subject:  "long-worker",
		Backend:  "kev",
		Model:    "kev-4b",
		Latency:  4500 * time.Millisecond,
		State:    "slug: long-worker\nscreen-tail:\n$ go test ./...\n",
		Answer: systemone.AnswerJSON(systemone.Result{
			"worker_state": {
				Type: systemone.KindChoice, Choice: "progressing", Confidence: 0.91,
				Probabilities: map[string]float64{"progressing": 0.91, "looping": 0.09},
			},
		}),
		Status: systemone.StatusOK,
		At:     now.Add(-30 * time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	timeoutID, err := e.store.RecordDecisionCall(ctx, systemone.Call{
		CallSite: systemone.SiteErrorPreTriage,
		BoardID:  2,
		Subject:  "slow-err",
		Backend:  "kev",
		Model:    "kev-4b",
		Latency:  4000 * time.Millisecond,
		State:    "Error alert pre-triage\nmessage: timeout test",
		Status:   systemone.StatusTimeout,
		Error:    "context deadline exceeded",
		At:       now.Add(-10 * time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Workers and non-director actors are refused on all decision review routes.
	for _, headers := range []map[string]string{
		{api.SessionIDHeader: "42"},
		{api.ActorHeader: "worker"},
		{api.ActorHeader: "sre"},
		{api.ActorHeader: director.Actor, api.SessionIDHeader: "42"},
	} {
		if r := e.sendAs(http.MethodGet, "/api/decisions", nil, headers); r.StatusCode != http.StatusForbidden {
			t.Fatalf("list with %v: status=%d, want 403", headers, r.StatusCode)
		}
		if r := e.sendAs(http.MethodGet, fmt.Sprintf("/api/decisions/%d", triageID), nil, headers); r.StatusCode != http.StatusForbidden {
			t.Fatalf("show with %v: status=%d, want 403", headers, r.StatusCode)
		}
		if r := e.sendAs(http.MethodPost, fmt.Sprintf("/api/decisions/%d/review", checkinID), map[string]any{"verdict": "correct"}, headers); r.StatusCode != http.StatusForbidden {
			t.Fatalf("review with %v: status=%d, want 403", headers, r.StatusCode)
		}
	}

	asDirector := map[string]string{api.ActorHeader: director.Actor}

	// Show returns redacted state and full probabilities.
	showResp := e.sendAs(http.MethodGet, fmt.Sprintf("/api/decisions/%d", triageID), nil, asDirector)
	if showResp.StatusCode != http.StatusOK {
		t.Fatalf("show status=%d: %s", showResp.StatusCode, readBody(t, showResp))
	}
	var detail api.DecisionCallView
	if err := json.Unmarshal(readBody(t, showResp), &detail); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(detail.State, "topsecret-token") || !strings.Contains(detail.State, "Bearer [REDACTED]") {
		t.Fatalf("show leaked unredacted state: %q", detail.State)
	}
	if detail.Answer["review_depth"].Probabilities["full read"] != 0.15 {
		t.Fatalf("show missing full probabilities: %+v", detail.Answer)
	}

	// Reviewing a timed-out or errored call is rejected with 409 Conflict
	// (timeouts and errors never count as wrong answers).
	toResp := e.sendAs(http.MethodPost, fmt.Sprintf("/api/decisions/%d/review", timeoutID), map[string]any{"verdict": "wrong"}, asDirector)
	if toResp.StatusCode != http.StatusConflict {
		t.Fatalf("reviewing timeout call status=%d, want 409: %s", toResp.StatusCode, readBody(t, toResp))
	}
	errCallID, err := e.store.RecordDecisionCall(ctx, systemone.Call{
		CallSite: systemone.SiteErrorPreTriage,
		BoardID:  2,
		Subject:  "http-500",
		Backend:  "kev",
		Model:    "kev-4b",
		Latency:  50 * time.Millisecond,
		Status:   systemone.StatusError,
		Error:    "http 500",
		At:       now.Add(-20 * time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	errResp := e.sendAs(http.MethodPost, fmt.Sprintf("/api/decisions/%d/review", errCallID), map[string]any{"verdict": "correct"}, asDirector)
	if errResp.StatusCode != http.StatusConflict {
		t.Fatalf("reviewing error call status=%d, want 409: %s", errResp.StatusCode, readBody(t, errResp))
	}

	// Multi-question call requires --question.
	noQ := e.sendAs(http.MethodPost, fmt.Sprintf("/api/decisions/%d/review", triageID), map[string]any{"verdict": "wrong"}, asDirector)
	if noQ.StatusCode != http.StatusBadRequest {
		t.Fatalf("multi-question without question status=%d, want 400", noQ.StatusCode)
	}

	// Review both questions of finished_triage as director.
	rev1 := e.sendAs(http.MethodPost, fmt.Sprintf("/api/decisions/%d/review", triageID), map[string]any{
		"question": "review_depth", "verdict": "wrong", "expected": "full read", "note": "touched auth",
	}, asDirector)
	if rev1.StatusCode != http.StatusOK {
		t.Fatalf("review q1 status=%d: %s", rev1.StatusCode, readBody(t, rev1))
	}
	var gotRev db.DecisionReview
	if err := json.Unmarshal(readBody(t, rev1), &gotRev); err != nil {
		t.Fatal(err)
	}
	if gotRev.Reviewer != "director" || gotRev.Verdict != "wrong" || gotRev.Expected != "full read" {
		t.Fatalf("review q1 = %+v", gotRev)
	}

	// Single-question call defaults question automatically (as user).
	revCheckin := e.sendAs(http.MethodPost, fmt.Sprintf("/api/decisions/%d/review", checkinID), map[string]any{
		"verdict": "correct", "note": "tests were advancing",
	}, nil)
	if revCheckin.StatusCode != http.StatusOK {
		t.Fatalf("review checkin status=%d: %s", revCheckin.StatusCode, readBody(t, revCheckin))
	}

	// List filters: unreviewed returns triageID (attention_urgency still unreviewed), not checkinID or timeoutID.
	listResp := e.sendAs(http.MethodGet, "/api/decisions?unreviewed=1", nil, asDirector)
	if listResp.StatusCode != http.StatusOK {
		t.Fatalf("list status=%d: %s", listResp.StatusCode, readBody(t, listResp))
	}
	var listed struct {
		Calls []api.DecisionCallView `json:"calls"`
	}
	if err := json.Unmarshal(readBody(t, listResp), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Calls) != 1 || listed.Calls[0].ID != triageID {
		t.Fatalf("unreviewed list = %+v, want only triageID=%d", listed.Calls, triageID)
	}

	// Filter by model separates kev-4b from kev-0.8b.
	modelResp := e.sendAs(http.MethodGet, "/api/decisions?model=kev-4b&since=1h", nil, asDirector)
	if modelResp.StatusCode != http.StatusOK {
		t.Fatalf("model list status=%d: %s", modelResp.StatusCode, readBody(t, modelResp))
	}
	listed.Calls = nil
	if err := json.Unmarshal(readBody(t, modelResp), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Calls) != 3 || listed.Calls[0].ID != timeoutID || listed.Calls[1].ID != errCallID || listed.Calls[2].ID != checkinID {
		t.Fatalf("model=kev-4b list = %+v", listed.Calls)
	}
}
