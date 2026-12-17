// Package triagetest provides a scriptable decision-model edge for tests. It
// lives outside *_integration_test.go so the integration tests obey the
// repo's external-edge rule.
package triagetest

import (
	"context"
	"slices"
	"sync"

	"github.com/jmelahman/kanban/internal/triage"
)

// Call is one recorded Ask request.
type Call struct {
	State     string
	Questions []triage.Question
}

// Decision is a scriptable triage.Asker. ChoiceProbability is returned for the
// selected review_depth option, Urgency for attention_urgency's "true" outcome,
// and Err, when set, fails every Ask.
type Decision struct {
	Choice            string
	ChoiceProbability float64
	Urgency           float64
	Err               error
	SourceName        string

	mu    sync.Mutex
	calls []Call
}

// Source names the configured backend for the ticket note.
func (d *Decision) Source() string {
	if d.SourceName != "" {
		return d.SourceName
	}
	return "kev"
}

// Ask records the request and returns the configured probabilities.
func (d *Decision) Ask(_ context.Context, state string, questions []triage.Question) (triage.Result, error) {
	d.mu.Lock()
	d.calls = append(d.calls, Call{State: state, Questions: append([]triage.Question(nil), questions...)})
	err := d.Err
	choice := d.Choice
	choiceP := d.ChoiceProbability
	urgency := d.Urgency
	d.mu.Unlock()
	if err != nil {
		return nil, err
	}
	result := make(triage.Result, len(questions))
	for _, q := range questions {
		ans := triage.Answer{Type: q.Type, Probabilities: map[string]float64{}}
		switch q.Type {
		case triage.KindChoice:
			labels := make([]string, 0, len(q.Options))
			for _, opt := range q.Options {
				labels = append(labels, opt.Label)
			}
			picked := choice
			if picked == "" || !contains(labels, picked) {
				if len(labels) > 0 {
					picked = labels[0]
				}
			}
			ans.Choice = picked
			rest := 0
			for _, label := range labels {
				if label != picked {
					rest++
				}
			}
			for _, label := range labels {
				p := 0.0
				switch {
				case label == picked:
					p = choiceP
				case rest > 0:
					p = (1 - choiceP) / float64(rest)
				}
				ans.Probabilities[label] = p
			}
			ans.Confidence = choiceP
		case triage.KindNoul:
			ans.Noul = urgency
			ans.Probabilities["true"] = urgency
			ans.Probabilities["false"] = 1 - urgency
		default:
			ans.Type = q.Type
		}
		result[q.ID] = ans
	}
	return result, nil
}

func contains(xs []string, want string) bool {
	return slices.Contains(xs, want)
}

// Calls returns the recorded requests in order.
func (d *Decision) Calls() []Call {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]Call(nil), d.calls...)
}
