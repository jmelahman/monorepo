package api_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/systemonetest"
)

// TestErrorIntakePreTriageNoiseBatches pins that a low wake probability from
// the decision model routes a new error into the existing batch/digest path
// instead of waking the SRE staff agent immediately.
func TestErrorIntakePreTriageNoiseBatches(t *testing.T) {
	env := newSREErrorEnv(t, 400*time.Millisecond, "")
	decision := &systemonetest.Decision{WakeProbability: 0.1}
	env.reporter.SetDecisionModel(decision)

	postClientError(t, env.srv, "at noisy.ts:1")
	waitFor(t, 2*time.Second, "pre-triage decision call", func() bool {
		return len(decision.Calls()) >= 1
	})
	calls := decision.Calls()
	if len(calls) != 1 {
		t.Fatalf("decision calls = %d; want 1", len(calls))
	}
	state := calls[0].State
	for _, want := range []string{"boom", "boundary", "occurrences: 1"} {
		if !strings.Contains(state, want) {
			t.Errorf("decision state missing %q: %q", want, state)
		}
	}
	if len(calls[0].Questions) != 1 {
		t.Fatalf("questions = %d; want 1", len(calls[0].Questions))
	}
	q := calls[0].Questions[0]
	if q.Type != "choice" || len(q.Options) != 2 ||
		q.Options[0].Label != "wake the SRE agent" ||
		q.Options[1].Label != "batch as low-signal noise" {
		t.Fatalf("decision question = %+v", q)
	}

	time.Sleep(120 * time.Millisecond)
	if got := len(env.staff.Messages()); got != 0 {
		t.Fatalf("low-signal error woke staff immediately: %d messages", got)
	}
	waitFor(t, 2*time.Second, "batch digest after window", func() bool {
		return len(env.staff.Messages()) >= 1
	})
	msgs := env.staff.Messages()
	if len(msgs) != 1 || !strings.Contains(msgs[0].Text, "boom") {
		t.Fatalf("digest messages = %+v", msgs)
	}
}

// TestErrorIntakePreTriageWakeImmediate pins that a high wake probability
// keeps the immediate new-error alert.
func TestErrorIntakePreTriageWakeImmediate(t *testing.T) {
	env := newSREErrorEnv(t, 5*time.Second, "")
	decision := &systemonetest.Decision{WakeProbability: 0.95}
	env.reporter.SetDecisionModel(decision)

	postClientError(t, env.srv, "at crash.ts:1")
	waitFor(t, 2*time.Second, "immediate staff alert", func() bool {
		return len(env.staff.Messages()) >= 1
	})
	if len(decision.Calls()) != 1 {
		t.Fatalf("decision calls = %d; want 1", len(decision.Calls()))
	}
	msgs := env.staff.Messages()
	if len(msgs) != 1 || !strings.Contains(msgs[0].Text, "first occurrence") {
		t.Fatalf("immediate alert = %+v", msgs)
	}
}

// TestErrorIntakePreTriageFailsOpen pins that a decision-model endpoint error
// does not suppress the alert.
func TestErrorIntakePreTriageFailsOpen(t *testing.T) {
	env := newSREErrorEnv(t, 5*time.Second, "")
	decision := &systemonetest.Decision{Err: errors.New("decision endpoint down")}
	env.reporter.SetDecisionModel(decision)

	postClientError(t, env.srv, "at crash.ts:1")
	waitFor(t, 2*time.Second, "fail-open staff alert", func() bool {
		return len(env.staff.Messages()) >= 1
	})
	if len(decision.Calls()) != 1 {
		t.Fatalf("decision calls = %d; want 1", len(decision.Calls()))
	}
	msgs := env.staff.Messages()
	if len(msgs) != 1 || !strings.Contains(msgs[0].Text, "boom") {
		t.Fatalf("fail-open alert = %+v", msgs)
	}
}
