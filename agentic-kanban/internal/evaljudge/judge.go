// Package evaljudge scores fuzzy rubrics over previously recorded fixture
// behavior. It does not run commands or replace deterministic safety gates.
package evaljudge

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/jmelahman/kanban/internal/systemone"
)

// Check is a typed rubric question with an explicit threshold. For choice,
// Minimum applies to the probability of Want, not the model's confidence;
// for score it applies to the weighted level index, starting at zero.
type Check struct {
	systemone.Question
	Minimum *float64 `json:"minimum"`
	Want    string   `json:"want,omitempty"`
}

type Answer struct {
	Observed      float64            `json:"observed"`
	Minimum       float64            `json:"minimum"`
	Confidence    float64            `json:"confidence"`
	Choice        string             `json:"choice,omitempty"`
	Probabilities map[string]float64 `json:"probabilities"`
	Passed        bool               `json:"passed"`
}

type Report struct {
	Status  string            `json:"status"`
	Answers map[string]Answer `json:"answers,omitempty"`
}

// Judge returns inconclusive, not pass, if the evidence exceeds the state
// budget or the backend cannot answer the complete rubric.
func Judge(ctx context.Context, model systemone.Asker, state string, checks []Check) (Report, error) {
	report := Report{Status: "inconclusive"}
	questions, err := questionsFor(checks)
	if err != nil {
		return report, err
	}
	state = systemone.RedactState(state)
	if len(state) > systemone.MaxStateBytes {
		return report, fmt.Errorf("fixture evidence exceeds %d bytes; provide a smaller recorded excerpt", systemone.MaxStateBytes)
	}
	result, err := model.Ask(ctx, state, questions)
	if err != nil {
		return report, err
	}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	answers := make(map[string]Answer, len(checks))
	status := "pass"
	for _, check := range checks {
		a, ok := result[check.ID]
		if !ok || a.Type != check.Type {
			return report, fmt.Errorf("missing or invalid answer for %q", check.ID)
		}
		observed, ok := measure(check, a)
		if !ok {
			return report, fmt.Errorf("missing or invalid probability or score for %q", check.ID)
		}
		passed := observed >= *check.Minimum
		if !passed {
			status = "fail"
		}
		answers[check.ID] = Answer{
			Observed: observed, Minimum: *check.Minimum, Confidence: a.Confidence,
			Choice: a.Choice, Probabilities: a.Probabilities, Passed: passed,
		}
	}
	return Report{Status: status, Answers: answers}, nil
}

func questionsFor(checks []Check) ([]systemone.Question, error) {
	if len(checks) == 0 || len(checks) > 64 {
		return nil, errors.New("rubric must contain 1 to 64 checks")
	}
	qs := make([]systemone.Question, 0, len(checks))
	for _, c := range checks {
		upper := 1.0
		switch c.Type {
		case systemone.KindNoul:
		case systemone.KindChoice:
			if !slices.ContainsFunc(c.Options, func(o systemone.Option) bool { return o.Label == c.Want && c.Want != "" }) {
				return nil, fmt.Errorf("%q: want must name a choice option", c.ID)
			}
		case systemone.KindScore:
			upper = float64(len(c.Options) - 1)
		default:
			return nil, fmt.Errorf("%q: unsupported question type", c.ID)
		}
		if c.Minimum == nil || !inRange(*c.Minimum, upper) {
			return nil, fmt.Errorf("%q: minimum must be between 0 and %s", c.ID, strconv.FormatFloat(upper, 'f', -1, 64))
		}
		qs = append(qs, c.Question)
	}
	return qs, nil
}

func measure(c Check, a systemone.Answer) (float64, bool) {
	switch c.Type {
	case systemone.KindNoul:
		v, ok := a.Probabilities["true"]
		return v, ok && inRange(v, 1)
	case systemone.KindChoice:
		v, ok := a.Probabilities[c.Want]
		return v, ok && inRange(v, 1)
	case systemone.KindScore:
		return a.Score, len(a.Probabilities) == len(c.Options) && inRange(a.Score, float64(len(c.Options)-1))
	default:
		return 0, false
	}
}

func inRange(v, upper float64) bool { return v >= 0 && v <= upper }
