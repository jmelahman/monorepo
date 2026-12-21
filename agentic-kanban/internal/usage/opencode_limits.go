package usage

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

// opencodeLimitsResponse is the subset of OpenCode 2.5.0's
// /api/experimental/usage/limits response (UsageLimits.Info) kanban reads.
// The worker TUI plugin gets it through context.client.experimental.usage.limits()
// and posts the same JSON to kanban.
// See REGRESSIONS.md: "OpenCode 2.5.0 removed the footer usage text".
type opencodeLimitsResponse struct {
	Go *struct {
		Rolling *opencodeLimitsMeter `json:"rolling"`
		Weekly  *opencodeLimitsMeter `json:"weekly"`
		Monthly *opencodeLimitsMeter `json:"monthly"`
	} `json:"go"`
}

type opencodeLimitsMeter struct {
	Percent  *float64 `json:"percent"`
	Limited  bool     `json:"limited"`
	ResetsAt int64    `json:"resetsAt"` // milliseconds since the Unix epoch
}

// ParseOpencodeLimits parses OpenCode 2.5.0's usage-limits JSON. The Go
// meters map to session (rolling), weekly and monthly readings with their
// absolute reset times; a meter marked limited reads as 100%. A response with
// no Go subscription returns no limits (and no error) so workspaces without
// OpenCode Go do not look malformed.
func ParseOpencodeLimits(raw []byte, observed time.Time) ([]OpencodeLimit, error) {
	var resp opencodeLimitsResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("parse opencode limits: %w", err)
	}
	if resp.Go == nil {
		return nil, nil
	}
	meters := []struct {
		kind  string
		meter *opencodeLimitsMeter
	}{
		{"session", resp.Go.Rolling},
		{"weekly", resp.Go.Weekly},
		{"monthly", resp.Go.Monthly},
	}
	out := make([]OpencodeLimit, 0, len(meters))
	for _, entry := range meters {
		m := entry.meter
		if m == nil || m.Percent == nil {
			continue
		}
		percent := *m.Percent
		if m.Limited && percent < 100 {
			percent = 100
		}
		lim := OpencodeLimit{Kind: entry.kind, Percent: percent, Reached: m.Limited}
		if m.ResetsAt > 0 {
			t := time.UnixMilli(m.ResetsAt).UTC()
			lim.ResetsAt = &t
		}
		if !observed.IsZero() {
			t := observed.UTC()
			lim.ObservedAt = &t
		}
		out = append(out, lim)
	}
	return out, nil
}

// MergeOpencodeLimits overlays OpenCode's reported plan meters onto the cached
// limits plan. Unlike a screen line, each report is a fresh observation from
// OpenCode's own API, so an unchanged percentage still advances that window's
// as-of time (otherwise an active worker's reading would look stale beside the
// plugin's healthy refresh). Reports older than the cached observation are
// ignored so concurrent workers can't move timestamps backwards.
func MergeOpencodeLimits(base *PlanUsage, limits []OpencodeLimit, observed time.Time) *PlanUsage {
	usable := false
	for _, lim := range limits {
		if slices.Contains(windowKinds[:], lim.Kind) {
			usable = true
			break
		}
	}
	if !usable {
		return clonePlan(base)
	}
	out := clonePlan(base)
	if out == nil {
		out = &PlanUsage{}
	}
	out.initWindows()
	observed = observed.UTC()
	for _, lim := range limits {
		if !slices.Contains(windowKinds[:], lim.Kind) {
			continue
		}
		w := out.window(lim.Kind)
		if w.AsOf != nil && observed.Before(*w.AsOf) {
			continue
		}
		p := lim.Percent
		var resetsAt *time.Time
		if lim.ResetsAt != nil {
			t := lim.ResetsAt.UTC()
			resetsAt = &t
		}
		out.setWindow(lim.Kind, Window{
			Percent:  &p,
			ResetsAt: resetsAt,
			AsOf:     &observed,
			Source:   "opencode-limits",
		})
	}
	out.Source = "opencode-limits"
	var latest *time.Time
	for _, kind := range windowKinds {
		if w := out.window(kind); w.AsOf != nil && (latest == nil || w.AsOf.After(*latest)) {
			latest = w.AsOf
		}
	}
	out.LastSeenAt = copyTimePtr(latest)
	return out
}

// WriteOpencodeLimitsCache persists the last plan-limit percentages reported
// by an OpenCode worker's TUI plugin.
func WriteOpencodeLimitsCache(path string, plan *PlanUsage) error {
	return writeScreenCache(path, plan)
}

// ReadOpencodeLimitsCache reads the persisted OpenCode plan-limit percentages.
func ReadOpencodeLimitsCache(path string) *PlanUsage {
	return readScreenCache(path, "opencode-limits")
}
