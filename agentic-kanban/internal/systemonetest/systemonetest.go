// Package systemonetest provides test doubles for an external decision-model
// edge (kev/clef). It lives outside *_integration_test.go so the integration
// tests obey the repo's external-edge rule.
package systemonetest

import (
	"context"
	"sync"

	"github.com/jmelahman/kanban/internal/systemone"
)

// Call is one recorded Ask request.
type Call struct {
	State     string
	Questions []systemone.Question
}

// Decision is a scriptable systemone.Asker. WakeProbability is returned for
// the "wake the SRE agent" choice option; Err, when set, fails every Ask.
// Score, when set, overrides the probability per request state.
type Decision struct {
	WakeProbability float64
	Err             error
	Score           func(state string) float64

	mu    sync.Mutex
	calls []Call
}

// Ask records the request and returns the configured wake probability.
func (d *Decision) Ask(_ context.Context, state string, questions []systemone.Question) (systemone.Result, error) {
	d.mu.Lock()
	d.calls = append(d.calls, Call{State: state, Questions: append([]systemone.Question(nil), questions...)})
	p, err, score := d.WakeProbability, d.Err, d.Score
	d.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if score != nil {
		p = score(state)
	}
	result := make(systemone.Result, len(questions))
	for _, q := range questions {
		ans := systemone.Answer{Type: q.Type, Probabilities: map[string]float64{}}
		switch q.Type {
		case systemone.KindChoice:
			for _, opt := range q.Options {
				if opt.Label == "wake the SRE agent" {
					ans.Probabilities[opt.Label] = p
				} else {
					ans.Probabilities[opt.Label] = 1 - p
				}
				if ans.Probabilities[opt.Label] >= p {
					ans.Choice = opt.Label
				}
			}
			ans.Confidence = p
		case systemone.KindNoul:
			ans.Noul = p
			ans.Probabilities["true"] = p
			ans.Probabilities["false"] = 1 - p
		case systemone.KindScore:
			ans.Score = p
			for _, opt := range q.Options {
				ans.Probabilities[opt.Label] = p
			}
		default:
			ans.Type = q.Type
		}
		result[q.ID] = ans
	}
	return result, nil
}

// Calls returns the recorded requests in order.
func (d *Decision) Calls() []Call {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]Call(nil), d.calls...)
}
