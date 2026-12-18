package errreport

import (
	"context"
	"math"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/systemone"
)

type wakeAnswer systemone.Answer

func (a wakeAnswer) Ask(context.Context, string, []systemone.Question) (systemone.Result, error) {
	return systemone.Result{"triage": systemone.Answer(a)}, nil
}

func TestShouldWakeRequiresExplicitProbability(t *testing.T) {
	for _, tc := range []struct {
		kind  systemone.Kind
		probs map[string]float64
		want  bool
	}{
		{systemone.KindChoice, map[string]float64{"batch as low-signal noise": 1}, true},
		{systemone.KindChoice, map[string]float64{"wake the SRE agent": math.NaN()}, true},
		{systemone.KindNoul, map[string]float64{"wake the SRE agent": 0}, true},
		{systemone.KindChoice, map[string]float64{"wake the SRE agent": 0, "batch as low-signal noise": 1}, false},
	} {
		r := Reporter{cfg: Config{DecisionThreshold: 0.5}, decision: wakeAnswer{Type: tc.kind, Choice: "batch as low-signal noise", Probabilities: tc.probs}}
		if got := r.shouldWake(pendingAlert{}); got != tc.want {
			t.Errorf("%s %v: wake=%v, want %v", tc.kind, tc.probs, got, tc.want)
		}
	}
}

type slowAnswer struct {
	delay time.Duration
}

func (a slowAnswer) Ask(ctx context.Context, _ string, _ []systemone.Question) (systemone.Result, error) {
	timer := time.NewTimer(a.delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return systemone.Result{"triage": systemone.Answer{
			Type:          systemone.KindChoice,
			Choice:        "batch as low-signal noise",
			Probabilities: map[string]float64{"batch as low-signal noise": 1},
		}}, nil
	}
}

func TestSplitByWakeScoresSlowBatchInAboutOneTimeout(t *testing.T) {
	r := Reporter{
		cfg:      Config{DecisionThreshold: 0.5},
		decision: slowAnswer{delay: 2 * decisionScoreTimeout},
	}
	items := make([]pendingAlert, 5)
	for i := range items {
		items[i] = pendingAlert{ticketID: int64(i + 1), title: "boom", isNew: true, total: 1}
	}
	start := time.Now()
	kept, deferred := r.splitByWake(items)
	elapsed := time.Since(start)
	if len(kept) != 5 || len(deferred) != 0 {
		t.Fatalf("kept=%d deferred=%d; want 5, 0 (fail open)", len(kept), len(deferred))
	}
	if elapsed > 2*decisionScoreTimeout {
		t.Fatalf("5 slow scores took %v; want about 1x timeout (%v)", elapsed, decisionScoreTimeout)
	}
	for i, it := range kept {
		if it.ticketID != int64(i+1) {
			t.Fatalf("order changed: kept[%d].ticketID = %d", i, it.ticketID)
		}
	}
}

type concurrencyAnswer struct {
	active atomic.Int32
	max    atomic.Int32
	answer wakeAnswer
}

func (a *concurrencyAnswer) Ask(ctx context.Context, state string, qs []systemone.Question) (systemone.Result, error) {
	n := a.active.Add(1)
	defer a.active.Add(-1)
	for {
		m := a.max.Load()
		if n <= m || a.max.CompareAndSwap(m, n) {
			break
		}
	}
	time.Sleep(5 * time.Millisecond)
	return a.answer.Ask(ctx, state, qs)
}

func TestSplitByWakeBoundsConcurrencyAndDefersLowSignal(t *testing.T) {
	decision := &concurrencyAnswer{answer: wakeAnswer{Type: systemone.KindChoice, Choice: "batch as low-signal noise",
		Probabilities: map[string]float64{"wake the SRE agent": 0, "batch as low-signal noise": 1}}}
	r := Reporter{cfg: Config{DecisionThreshold: 0.5}, decision: decision}
	items := make([]pendingAlert, 20)
	for i := range items {
		items[i] = pendingAlert{ticketID: int64(i + 1), title: "noise", isNew: true, total: 1}
	}
	kept, deferred := r.splitByWake(items)
	if len(kept) != 0 || len(deferred) != 20 {
		t.Fatalf("kept=%d deferred=%d; want 0, 20", len(kept), len(deferred))
	}
	if got := decision.max.Load(); got > maxConcurrentScoring {
		t.Fatalf("max concurrent scores = %d; cap is %d", got, maxConcurrentScoring)
	}
	for i, it := range deferred {
		if !it.deferred || it.ticketID != int64(i+1) {
			t.Fatalf("deferred[%d] = %+v", i, it)
		}
	}
}
