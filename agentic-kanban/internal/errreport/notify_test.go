package errreport

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/systemone"
	"github.com/jmelahman/kanban/internal/testenv"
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
		if got := r.shouldWake(context.Background(), pendingAlert{}); got != tc.want {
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
	timeout := 80 * time.Millisecond
	r := Reporter{
		cfg:      Config{DecisionThreshold: 0.5, DecisionTimeout: timeout},
		decision: slowAnswer{delay: 5 * timeout},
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
	if elapsed > 3*timeout {
		t.Fatalf("5 slow scores took %v; want about 1x timeout (%v)", elapsed, timeout)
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

// TestErrorPreTriageFixtureAllowlistAndRedaction uses a synthetic fixture and
// the real HTTP decision client so the wire payload, not just the renderer,
// is checked: only the documented fields leave the process and credentials
// are redacted before the request.
func TestErrorPreTriageFixtureAllowlistAndRedaction(t *testing.T) {
	var sent struct {
		State string `json:"state"`
	}
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Errorf("decode request: %v", err)
		}
		_, _ = w.Write([]byte(`{"model":"kev","answers":{"triage":{"type":"choice","choice":"wake the SRE agent","confidence":0.9,"probabilities":{"wake the SRE agent":0.9,"batch as low-signal noise":0.1}}}}`))
	}))
	defer srv.Close()

	r := Reporter{
		cfg:      Config{DecisionThreshold: 0.5},
		decision: systemone.NewKev(srv.URL),
	}
	alert := pendingAlert{
		ticketID: 424242,
		slug:     "slug-must-stay-private",
		title:    "boom Authorization: Bearer synthetic-bearer-token api_key=sk-live-fixture123456\nsecond line",
		isNew:    true,
		total:    3,
		source:   "panic",
	}
	if !r.shouldWake(context.Background(), alert) {
		t.Fatal("expected wake decision")
	}
	state := sent.State
	for _, want := range []string{
		"message: boom Authorization: Bearer [REDACTED] api_key=[REDACTED] second line",
		"source: panic",
		"occurrences: 3",
		"new_ticket: true",
		"first_seen: ",
	} {
		if !strings.Contains(state, want) {
			t.Errorf("wire state missing %q:\n%s", want, state)
		}
	}
	for _, secret := range []string{
		"synthetic-bearer-token",
		"sk-live-fixture123456",
		"slug-must-stay-private",
		"424242",
		"stack-must-stay-private",
	} {
		if strings.Contains(state, secret) {
			t.Errorf("wire state leaked %q:\n%s", secret, state)
		}
	}
	lines := strings.Split(strings.TrimSpace(state), "\n")
	allowed := map[string]bool{
		"Error alert pre-triage": true,
		"message":                true,
		"source":                 true,
		"occurrences":            true,
		"new_ticket":             true,
		"first_seen":             true,
	}
	if len(lines) != len(allowed) {
		t.Fatalf("wire state has %d lines, want exactly %d allowed fields:\n%s", len(lines), len(allowed), state)
	}
	for _, line := range lines {
		key, _, ok := strings.Cut(line, ":")
		if !ok {
			key = line
		}
		if !allowed[key] {
			t.Errorf("unexpected field %q in wire state:\n%s", key, state)
		}
	}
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

func TestSplitByWakeQueuedKevAlertsKeepPerCallLimit(t *testing.T) {
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(50 * time.Millisecond)
		_, _ = w.Write([]byte(`{"model":"kev-4b","answers":{"triage":{"type":"choice","choice":"batch as low-signal noise","confidence":0.9,"probabilities":{"wake the SRE agent":0.1,"batch as low-signal noise":0.9}}}}`))
	}))
	defer srv.Close()

	// 3 alerts * 50ms = 150ms > 90ms per-call limit, so queued calls must not
	// lose their limit while waiting for Kev's single request slot.
	r := Reporter{
		cfg:      Config{DecisionThreshold: 0.7, DecisionTimeout: 90 * time.Millisecond},
		decision: systemone.NewKev(srv.URL),
	}
	items := []pendingAlert{
		{ticketID: 1, slug: "e1", title: "err 1", isNew: true, total: 1},
		{ticketID: 2, slug: "e2", title: "err 2", isNew: true, total: 1},
		{ticketID: 3, slug: "e3", title: "err 3", isNew: true, total: 1},
	}
	kept, deferred := r.splitByWake(items)
	if len(kept) != 0 || len(deferred) != 3 {
		t.Fatalf("kept=%d deferred=%d; want 0, 3 (all scored despite queueing)", len(kept), len(deferred))
	}
}
