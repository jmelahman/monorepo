package errreport

import (
	"context"
	"math"
	"testing"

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
