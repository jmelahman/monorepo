// Package triage defines the small local seam between Kanban's finished-work
// triage hook and an external decision model (kev/clef). It mirrors the
// systemone Ask(state, questions) -> probabilities shape without depending on
// that package while its plumbing lands separately. Callers treat every error
// as "no score" and keep their existing behavior: triage is advisory and fails
// open.
package triage

import "context"

// Kind is a typed decision question.
type Kind string

const (
	KindChoice Kind = "choice"
	KindNoul   Kind = "noul"
)

// Option is one choice criterion.
type Option struct {
	Label       string
	Description string
}

// Question is one typed decision question. ID keys the answer in the result.
type Question struct {
	ID           string
	Type         Kind
	Instructions string
	Options      []Option
	// True and False optionally describe noul's two outcomes.
	True, False string
}

// Answer is the decoded answer to one question. Probabilities holds the
// probability per option label (choice) or "true"/"false" (noul).
type Answer struct {
	Type          Kind
	Choice        string
	Confidence    float64
	Noul          float64
	Probabilities map[string]float64
}

// Result maps question IDs to their answers.
type Result map[string]Answer

// Asker is the decision-model seam used by finished-work triage.
type Asker interface {
	Ask(ctx context.Context, state string, questions []Question) (Result, error)
}
