// Package systemonetest provides test doubles for an external decision-model
// edge (kev/clef). It lives outside *_integration_test.go so the integration
// tests obey the repo's external-edge rule.
package systemonetest

import (
	"context"
	"slices"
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
// Score, when set, overrides the probability per request state. SourceName
// is the backend it reports (default "kev").
type Decision struct {
	WakeProbability float64
	Err             error
	Score           func(state string) float64
	SourceName      string
	ModelName       string

	mu    sync.Mutex
	calls []Call
}

// Source names the backend, so finished-work triage accepts it.
func (d *Decision) Source() string {
	if d.SourceName != "" {
		return d.SourceName
	}
	return "kev"
}

// Model names the configured model when set.
func (d *Decision) Model() string { return d.ModelName }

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

// TriageDecision is a scriptable systemone.Asker for finished-work triage
// tests. Choice/ChoiceProbability answer a choice question, Urgency answers a
// noul question, Block waits for the request context to end (timeout tests),
// and Err, when set, fails every Ask.
type TriageDecision struct {
	Choice            string
	ChoiceProbability float64
	Urgency           float64
	Block             bool
	Err               error
	SourceName        string
	ModelName         string

	mu    sync.Mutex
	calls []Call
}

// Source names the configured backend for the ticket note.
func (d *TriageDecision) Source() string {
	if d.SourceName != "" {
		return d.SourceName
	}
	return "kev"
}

// Model names the configured model when set.
func (d *TriageDecision) Model() string { return d.ModelName }

// Ask records the request and returns the configured probabilities.
func (d *TriageDecision) Ask(ctx context.Context, state string, questions []systemone.Question) (systemone.Result, error) {
	d.mu.Lock()
	d.calls = append(d.calls, Call{State: state, Questions: cloneQuestions(questions)})
	err := d.Err
	block := d.Block
	choice := d.Choice
	choiceP := d.ChoiceProbability
	urgency := d.Urgency
	d.mu.Unlock()
	if block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	result := make(systemone.Result, len(questions))
	for _, q := range questions {
		ans := systemone.Answer{Type: q.Type, Probabilities: map[string]float64{}}
		switch q.Type {
		case systemone.KindChoice:
			labels := make([]string, 0, len(q.Options))
			for _, opt := range q.Options {
				labels = append(labels, opt.Label)
			}
			picked := choice
			if picked == "" || !containsLabel(labels, picked) {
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
		case systemone.KindNoul:
			ans.Noul = urgency
			ans.Probabilities["true"] = urgency
			ans.Probabilities["false"] = 1 - urgency
		case systemone.KindScore:
			ans.Score = urgency
			for _, opt := range q.Options {
				ans.Probabilities[opt.Label] = urgency
			}
		default:
			ans.Type = q.Type
		}
		result[q.ID] = ans
	}
	return result, nil
}

func containsLabel(labels []string, want string) bool {
	return slices.Contains(labels, want)
}

func cloneQuestions(in []systemone.Question) []systemone.Question {
	out := make([]systemone.Question, len(in))
	for i, q := range in {
		out[i] = q
		out[i].Options = append([]systemone.Option(nil), q.Options...)
	}
	return out
}

// Calls returns the recorded requests in order.
func (d *TriageDecision) Calls() []Call {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]Call, len(d.calls))
	for i, c := range d.calls {
		out[i] = Call{State: c.State, Questions: cloneQuestions(c.Questions)}
	}
	return out
}
