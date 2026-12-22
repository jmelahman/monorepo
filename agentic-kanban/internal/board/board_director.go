package board

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// staffHarnesses are the harnesses a board's long-running staff agent can
// run on. Codex is a worker harness only for now, like other known harnesses
// that lack a staff command plan.
var staffHarnesses = []string{"claude", "agy", "opencode"}

// UnmarshalJSON accepts timeout as a Go duration string such as "10m".
func (a *AutoReview) UnmarshalJSON(data []byte) error {
	type wire struct {
		Enabled          bool            `json:"enabled,omitempty"`
		For              []string        `json:"for,omitempty"`
		Reviewer         string          `json:"reviewer,omitempty"`
		Model            string          `json:"model,omitempty"`
		FallbackReviewer string          `json:"fallback_reviewer,omitempty"`
		FallbackModel    string          `json:"fallback_model,omitempty"`
		MaxRounds        int             `json:"max_rounds,omitempty"`
		Timeout          json.RawMessage `json:"timeout,omitempty"`
	}
	var w wire
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&w); err != nil {
		return err
	}
	var timeout time.Duration
	if len(w.Timeout) > 0 && string(w.Timeout) != "null" {
		var s string
		if err := json.Unmarshal(w.Timeout, &s); err != nil {
			return fmt.Errorf("timeout must be a Go duration string such as \"10m\": %w", err)
		}
		d, err := time.ParseDuration(s)
		if err != nil {
			return fmt.Errorf("timeout: %w", err)
		}
		timeout = d
	}
	*a = AutoReview{
		Enabled:          w.Enabled,
		For:              w.For,
		Reviewer:         w.Reviewer,
		Model:            w.Model,
		FallbackReviewer: w.FallbackReviewer,
		FallbackModel:    w.FallbackModel,
		MaxRounds:        w.MaxRounds,
		Timeout:          timeout,
	}
	return nil
}

// MarshalJSON writes timeout as a Go duration string.
func (a AutoReview) MarshalJSON() ([]byte, error) {
	type wire struct {
		Enabled          bool     `json:"enabled,omitempty"`
		For              []string `json:"for,omitempty"`
		Reviewer         string   `json:"reviewer,omitempty"`
		Model            string   `json:"model,omitempty"`
		FallbackReviewer string   `json:"fallback_reviewer,omitempty"`
		FallbackModel    string   `json:"fallback_model,omitempty"`
		MaxRounds        int      `json:"max_rounds,omitempty"`
		Timeout          string   `json:"timeout,omitempty"`
	}
	w := wire{
		Enabled:          a.Enabled,
		For:              a.For,
		Reviewer:         a.Reviewer,
		Model:            a.Model,
		FallbackReviewer: a.FallbackReviewer,
		FallbackModel:    a.FallbackModel,
		MaxRounds:        a.MaxRounds,
	}
	if a.Timeout != 0 {
		w.Timeout = a.Timeout.String()
	}
	return json.Marshal(w)
}

// UnmarshalJSON accepts a single command string or an array of command strings.
func (c *CheckCommands) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*c = nil
		return nil
	}
	if trimmed[0] == '"' {
		var single string
		if err := json.Unmarshal(trimmed, &single); err != nil {
			return err
		}
		if strings.TrimSpace(single) == "" {
			return errors.New("director.check must not be empty")
		}
		*c = CheckCommands{single}
		return nil
	}
	if trimmed[0] == '[' {
		var list []string
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return fmt.Errorf("director.check must be a string or an array of strings: %w", err)
		}
		*c = CheckCommands(list)
		return nil
	}
	return errors.New("director.check must be a string or an array of strings")
}

// MarshalJSON writes a single command as a JSON string and multiple commands as
// a JSON array.
func (c CheckCommands) MarshalJSON() ([]byte, error) {
	if len(c) == 0 {
		return []byte("null"), nil
	}
	if len(c) == 1 {
		return json.Marshal(c[0])
	}
	return json.Marshal([]string(c))
}

// AutoReviewSettings returns the board's auto-review settings with defaults
// filled in.
func (d Director) AutoReviewSettings() AutoReview {
	var a AutoReview
	if d.AutoReview != nil {
		a = *d.AutoReview
	}
	a.Reviewer = strings.TrimSpace(a.Reviewer)
	a.Model = strings.TrimSpace(a.Model)
	a.FallbackReviewer = strings.TrimSpace(a.FallbackReviewer)
	a.FallbackModel = strings.TrimSpace(a.FallbackModel)
	if a.Reviewer == "" {
		a.Reviewer = DefaultAutoReviewReviewer
	}
	if a.MaxRounds <= 0 {
		a.MaxRounds = DefaultAutoReviewMaxRounds
	}
	if a.Timeout <= 0 {
		a.Timeout = DefaultAutoReviewTimeout
	}
	return a
}

// ShouldAutoReview reports whether auto-review is enabled for harness id.
func (a AutoReview) ShouldAutoReview(harnessID string) bool {
	return a.Enabled && slices.Contains(a.For, harnessID)
}

// MetaReviewSettings returns the board's meta-review settings with defaults
// filled in. Enabled stays false unless the board explicitly opts in.
func (d Director) MetaReviewSettings() MetaReview {
	var m MetaReview
	if d.MetaReview != nil {
		m = *d.MetaReview
	}
	m.Harness = strings.TrimSpace(m.Harness)
	if m.Harness == "" {
		m.Harness = DefaultMetaReviewHarness
	}
	if m.MaxPerDay <= 0 {
		m.MaxPerDay = DefaultMetaReviewMaxPerDay
	}
	return m
}

// What a director may be forbidden to do, in Director.Forbid.
const (
	// ActWorkers is starting, stopping and restarting worker sessions.
	ActWorkers = "workers"
	// ActJobs is submitting jobs.
	ActJobs = "jobs"
	// ActLand is landing tickets on the base branch.
	ActLand = "land"
)

// Acts are the values Director.Forbid takes.
var Acts = []string{ActWorkers, ActJobs, ActLand}

// May reports whether the director may do act on its own.
func (d Director) May(act string) bool { return !slices.Contains(d.Forbid, act) }

// Director modes.
const (
	ModeInteractive = "interactive"
	ModeOperator    = "operator"
)

// Default director limits.
const (
	DefaultMaxSessions       = 2
	DefaultMaxJobsPerHour    = 6
	DefaultAutocompactTokens = 200000
	MinAutocompactTokens     = 100000
	// DefaultCheckinMinutes is how often the director gets a check-in.
	DefaultCheckinMinutes = 60
	// DefaultCheckinAfterMinutes is how long a worker runs, or a ticket
	// idles, before a check-in lists it.
	DefaultCheckinAfterMinutes = 30
)

// Limits returns the board's director limits with the defaults filled in.
func (b *Board) Limits() Director {
	var d Director
	if b != nil && b.Director != nil {
		d = *b.Director
	}
	if d.Mode == "" {
		d.Mode = ModeInteractive
	}
	if d.MaxSessions <= 0 {
		d.MaxSessions = DefaultMaxSessions
	}
	if d.MaxJobsPerHour <= 0 {
		d.MaxJobsPerHour = DefaultMaxJobsPerHour
	}
	if d.AutocompactTokens <= 0 {
		d.AutocompactTokens = DefaultAutocompactTokens
	}
	if d.CheckinAfterMinutes <= 0 {
		d.CheckinAfterMinutes = DefaultCheckinAfterMinutes
	}
	return d
}

// HarnessLimit returns the cap on workers running harness id at once, and
// whether the board sets one.
func (d Director) HarnessLimit(id string) (int, bool) {
	n, ok := d.HarnessLimits[id]
	return max(n, 0), ok
}

// AutostartEnabled reports whether the server may resume the director on
// launch. Unset defaults to true.
func (d Director) AutostartEnabled() bool {
	return d.Autostart == nil || *d.Autostart
}

// LeanContextEnabled reports whether supported agents trim fixed context.
func (d Director) LeanContextEnabled() bool {
	return d.LeanContext == nil || *d.LeanContext
}

// NotifyEnabled reports whether worker finish/waiting notices are pushed to
// the director. Unset (nil) defaults to true in operator mode and false in
// interactive mode.
func (d Director) NotifyEnabled() bool {
	if d.Notify != nil {
		return *d.Notify
	}
	return d.Mode == ModeOperator
}

// CheckinInterval is how often the director gets a check-in, or 0 when
// check-ins are off. Unset uses DefaultCheckinMinutes.
func (d Director) CheckinInterval() time.Duration {
	if d.CheckinMinutes == nil {
		return DefaultCheckinMinutes * time.Minute
	}
	return time.Duration(max(*d.CheckinMinutes, 0)) * time.Minute
}

// CheckinAfter is how long a worker runs, or a Review/Doing ticket idles,
// before a check-in lists it. Zero or negative uses
// DefaultCheckinAfterMinutes.
func (d Director) CheckinAfter() time.Duration {
	if d.CheckinAfterMinutes <= 0 {
		return DefaultCheckinAfterMinutes * time.Minute
	}
	return time.Duration(d.CheckinAfterMinutes) * time.Minute
}
