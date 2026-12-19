package api_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/kanbantest"
	"github.com/jmelahman/kanban/internal/systemone"
	"github.com/jmelahman/kanban/internal/systemonetest"
)

// TestDecisionCallsRecordedAtEveryCallSite drives the three decision-model
// call sites through the real handlers and database and pins one applied
// row per call: finished-work triage, notice attention, error pre-triage.
func TestDecisionCallsRecordedAtEveryCallSite(t *testing.T) {
	rec := &kanbantest.NoticeRecorder{}
	decision := &systemonetest.Decision{WakeProbability: 0.1}
	a := newPlainTriageBoard(t, rec, decision)
	a.put(t, "Doing")
	sess := a.session(t, db.SessionStatusWorking)

	a.activity(t, sess, "finished")
	waitFor(t, 5*time.Second, "triaged notice", func() bool { return len(rec.Notices()) == 1 })
	// A waiting notice follows only a working report: idle -> waiting is
	// Claude's idle reminder and is ignored.
	a.activity(t, sess, "working")
	a.activity(t, sess, "waiting")
	waitFor(t, 5*time.Second, "attention-scored notice", func() bool { return len(rec.Notices()) == 2 })

	waitFor(t, 2*time.Second, "applied triage row", func() bool {
		rows := decisionCalls(t, a.e.store, systemone.SiteFinishedTriage)
		return len(rows) == 1 && rows[0].Applied
	})
	tr := decisionCalls(t, a.e.store, systemone.SiteFinishedTriage)[0]
	if tr.BoardID != a.board.ID || tr.Subject != a.tk.Slug || tr.Backend != "kev" || tr.Outcome != "full+checks" || tr.Error != "" || tr.QueueDepth != nil {
		t.Fatalf("triage row = %+v", tr)
	}
	if got := systemone.ParseAnswer(tr.Answer)["review_depth"].Choice; got != "full read plus rerun checks" {
		t.Fatalf("triage row answer = %s", tr.Answer)
	}
	if time.Since(tr.At) > time.Minute || tr.LatencyMS < 0 {
		t.Fatalf("triage row timing = %v / %dms", tr.At, tr.LatencyMS)
	}

	waitFor(t, 2*time.Second, "applied notice attention row", func() bool {
		rows := decisionCalls(t, a.e.store, systemone.SiteNoticeAttention)
		return len(rows) == 1 && rows[0].Applied
	})
	na := decisionCalls(t, a.e.store, systemone.SiteNoticeAttention)[0]
	if na.BoardID != a.board.ID || na.Subject != a.tk.Slug || na.Error != "" || na.QueueDepth == nil || *na.QueueDepth < 1 {
		t.Fatalf("notice attention row = %+v", na)
	}
	if ans := systemone.ParseAnswer(na.Answer)["attention"]; ans.Noul == nil || *ans.Noul != 0.1 {
		t.Fatalf("notice attention answer = %s", na.Answer)
	}

	env := newSREErrorEnv(t, 5*time.Second, "")
	env.reporter.SetDecisionModel(&systemonetest.Decision{WakeProbability: 0.95})
	postClientError(t, env.srv, "at crash.ts:1")
	waitFor(t, 2*time.Second, "immediate staff alert", func() bool { return len(env.staff.Messages()) >= 1 })
	waitFor(t, 2*time.Second, "applied pre-triage row", func() bool {
		rows := decisionCalls(t, env.store, systemone.SiteErrorPreTriage)
		return len(rows) == 1 && rows[0].Applied
	})
	ep := decisionCalls(t, env.store, systemone.SiteErrorPreTriage)[0]
	if ep.BoardID == 0 || ep.Subject == "" || ep.Outcome != systemone.OutcomeWake || ep.Error != "" {
		t.Fatalf("pre-triage row = %+v", ep)
	}
	if got := systemone.ParseAnswer(ep.Answer)["triage"].Choice; got != "wake the SRE agent" {
		t.Fatalf("pre-triage answer = %s", ep.Answer)
	}
	tickets, err := env.store.ListTickets(t.Context(), ep.BoardID)
	if err != nil || len(tickets) != 1 || tickets[0].Slug != ep.Subject {
		t.Fatalf("pre-triage subject %q on board %d is not its ticket: %+v %v", ep.Subject, ep.BoardID, tickets, err)
	}
}

// TestDecisionCallErrorRowFailsOpen pins that a failed decision call writes
// an unapplied error row and the call site still behaves as without a model.
func TestDecisionCallErrorRowFailsOpen(t *testing.T) {
	env := newSREErrorEnv(t, 5*time.Second, "")
	env.reporter.SetDecisionModel(&systemonetest.Decision{Err: errors.New("decision endpoint down")})
	postClientError(t, env.srv, "at down.ts:1")
	waitFor(t, 2*time.Second, "fail-open staff alert", func() bool { return len(env.staff.Messages()) >= 1 })
	waitFor(t, 2*time.Second, "error row", func() bool {
		return len(decisionCalls(t, env.store, systemone.SiteErrorPreTriage)) == 1
	})
	row := decisionCalls(t, env.store, systemone.SiteErrorPreTriage)[0]
	if !strings.Contains(row.Error, "decision endpoint down") || row.Answer != "" || row.Applied || row.Subject == "" {
		t.Fatalf("error row = %+v", row)
	}
}
