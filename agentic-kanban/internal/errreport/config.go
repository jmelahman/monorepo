package errreport

import (
	"math"
	"time"

	"github.com/jmelahman/kanban/internal/kanbantoml"
)

// DefaultNotifyBatch is how often repeat occurrences of one error ticket are
// batched into a single staff alert.
const DefaultNotifyBatch = 5 * time.Minute

// DefaultDecisionThreshold is the wake probability below which a new error is
// batched instead of waking the staff agent.
const DefaultDecisionThreshold = 0.7

// effectiveDecisionThreshold keeps an explicit valid 0, while an unset zero
// (the Go zero value) uses the default. Out-of-range, NaN, and infinite values
// from a hand-edited config also fall back to the default so a bad file can
// never turn pre-triage into an alert suppressor.
func effectiveDecisionThreshold(v float64, set bool) float64 {
	if !set && v == 0 {
		return DefaultDecisionThreshold
	}
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
		return DefaultDecisionThreshold
	}
	return v
}

// ResolveConfig reads .kanban.toml from repoPath (and the user-level config)
// and returns a Config. Defaults: Enabled=false, BoardName="Errors". The
// reporter is fully opt-in — only `[errors] enabled = true` activates it.
func ResolveConfig(repoPath string) Config {
	cfg := Config{
		Enabled:           false,
		BoardName:         "Errors",
		NotifyBatch:       DefaultNotifyBatch,
		DecisionThreshold: DefaultDecisionThreshold,
	}
	f := kanbantoml.Load(repoPath)
	if f.Errors != nil {
		if f.Errors.Enabled != nil {
			cfg.Enabled = *f.Errors.Enabled
		}
		if f.Errors.BoardName != nil {
			if name := *f.Errors.BoardName; name != "" {
				cfg.BoardName = name
			}
		}
		if f.Errors.NotifyStaff != nil {
			cfg.NotifyStaff = *f.Errors.NotifyStaff
		}
		if f.Errors.NotifyBoard != nil {
			cfg.NotifyBoard = *f.Errors.NotifyBoard
		}
	}
	if f.Decision != nil {
		if f.Decision.Backend != nil {
			cfg.DecisionBackend = *f.Decision.Backend
		}
		if f.Decision.Endpoint != nil {
			cfg.DecisionEndpoint = *f.Decision.Endpoint
		}
		if f.Decision.AccountID != nil {
			cfg.DecisionAccountID = *f.Decision.AccountID
		}
		if f.Decision.Model != nil && *f.Decision.Model != "" {
			cfg.DecisionModel = *f.Decision.Model
		}
		if f.Decision.SreThreshold != nil {
			cfg.DecisionThreshold = effectiveDecisionThreshold(*f.Decision.SreThreshold, true)
			cfg.DecisionThresholdSet = true
		}
		cfg.DecisionTimeout = f.Decision.ErrorCallTimeout()
	}
	return cfg
}
