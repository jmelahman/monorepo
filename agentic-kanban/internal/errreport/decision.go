package errreport

import "github.com/jmelahman/kanban/internal/systemone"

// PreTriageQuestions returns the production question for first error alerts.
func PreTriageQuestions() []systemone.Question {
	return []systemone.Question{{
		ID:           "triage",
		Type:         systemone.KindChoice,
		Instructions: "An automated error triager decides whether an SRE agent should be woken now.",
		Options: []systemone.Option{
			{Label: "wake the SRE agent", Description: "The error needs prompt SRE attention."},
			{Label: "batch as low-signal noise", Description: "Routine, duplicate, or low-impact noise that can wait for the next digest."},
		},
	}}
}

// WakeProbability extracts the wake option's probability regardless of the
// model's chosen option. Missing or invalid values must not defer an alert.
func WakeProbability(res systemone.Result) (float64, bool) {
	ans := res["triage"]
	p, ok := ans.Probabilities["wake the SRE agent"]
	return p, ok && ans.Type == systemone.KindChoice && p >= 0 && p <= 1
}
