package usage

import (
	"strings"
	"time"
)

// Window is one observation. Keep the flat PlanUsage wire/cache format at
// the boundary; never move a percentage without its provenance.
type Window struct {
	Percent   *float64
	ResetsAt  *time.Time
	ResetText string
	AsOf      *time.Time
	Source    string
	Stale     bool
}

var windowKinds = [...]string{"session", "weekly", "monthly", "quota"}

func (p *PlanUsage) window(kind string) Window {
	if p == nil {
		return Window{}
	}
	var w Window
	switch kind {
	case "session":
		w = Window{p.SessionPercent, p.SessionResetsAt, p.SessionResetText, p.SessionAsOf, p.SessionSource, p.SessionStale}
	case "weekly":
		w = Window{p.WeeklyPercent, p.WeeklyResetsAt, p.WeeklyResetText, p.WeeklyAsOf, p.WeeklySource, p.WeeklyStale}
	case "monthly":
		w = Window{p.MonthlyPercent, p.MonthlyResetsAt, p.MonthlyResetText, p.MonthlyAsOf, p.MonthlySource, p.MonthlyStale}
	case "quota":
		w = Window{p.QuotaPercent, p.QuotaResetsAt, p.QuotaResetText, p.QuotaAsOf, p.QuotaSource, p.QuotaStale}
	}
	if w.Percent == nil {
		return Window{}
	}
	if w.Source == "" {
		w.Source = p.Source
	}
	// Legacy screen caches and single-timestamp snapshots only.
	if w.AsOf == nil && p.SessionAsOf == nil && p.WeeklyAsOf == nil && p.MonthlyAsOf == nil {
		w.AsOf = p.LastSeenAt
	}
	return w
}

func (p *PlanUsage) setWindow(kind string, w Window) {
	switch kind {
	case "session":
		p.SessionPercent = w.Percent
		p.SessionResetsAt = w.ResetsAt
		p.SessionResetText = w.ResetText
		p.SessionAsOf = w.AsOf
		p.SessionSource = w.Source
		p.SessionStale = w.Stale
	case "weekly":
		p.WeeklyPercent = w.Percent
		p.WeeklyResetsAt = w.ResetsAt
		p.WeeklyResetText = w.ResetText
		p.WeeklyAsOf = w.AsOf
		p.WeeklySource = w.Source
		p.WeeklyStale = w.Stale
	case "monthly":
		p.MonthlyPercent = w.Percent
		p.MonthlyResetsAt = w.ResetsAt
		p.MonthlyResetText = w.ResetText
		p.MonthlyAsOf = w.AsOf
		p.MonthlySource = w.Source
		p.MonthlyStale = w.Stale
	case "quota":
		p.QuotaPercent = w.Percent
		p.QuotaResetsAt = w.ResetsAt
		p.QuotaResetText = w.ResetText
		p.QuotaAsOf = w.AsOf
		p.QuotaSource = w.Source
		p.QuotaStale = w.Stale
	}
}

// Seed all legacy timestamps before updating any one window.
func (p *PlanUsage) initWindows() {
	original := *p
	for _, kind := range windowKinds {
		p.setWindow(kind, original.window(kind))
	}
}

func (w Window) expired(now time.Time) bool {
	return w.ResetsAt != nil && !w.ResetsAt.After(now)
}

func (w Window) olderThan(other Window) bool {
	return (other.AsOf != nil && (w.AsOf == nil || w.AsOf.Before(*other.AsOf))) ||
		(other.ResetsAt != nil && w.ResetsAt != nil && w.ResetsAt.Before(*other.ResetsAt))
}

// Equal timestamps favor the original, as does a later known reset.
func (w Window) overlay(next Window) Window {
	if next.Percent == nil {
		return w
	}
	if w.Percent == nil {
		return next
	}
	if next.AsOf == nil || next.olderThan(w) || (w.AsOf != nil && next.AsOf.Equal(*w.AsOf)) {
		return w
	}
	// A partial reading cannot extend a known reset.
	if next.ResetsAt == nil && !w.expired(*next.AsOf) {
		next.ResetsAt = w.ResetsAt
		if next.ResetText == "" {
			next.ResetText = w.ResetText
		}
	}
	return next
}

// MergePlans selects each limit independently, preserving rolling totals.
func MergePlans(base, overlay *PlanUsage, now time.Time) *PlanUsage {
	if base == nil && overlay == nil {
		return nil
	}
	out := &PlanUsage{}
	if base != nil && (base.Tokens != nil || base.CostUSD != nil) {
		*out = *base
		out.ReachedSeen = nil
		out.CodexSeen = nil
	}
	for _, kind := range windowKinds {
		w := base.window(kind).overlay(overlay.window(kind))
		if w.Percent == nil || w.expired(now) {
			out.setWindow(kind, Window{})
			continue
		}
		out.setWindow(kind, w)
		if out.Source == "" {
			out.Source = w.Source
		} else if out.Source != w.Source && out.Tokens == nil && out.CostUSD == nil {
			prefix, _, _ := strings.Cut(out.Source, "-")
			out.Source = prefix + "-mixed"
		}
		if w.AsOf != nil && (out.LastSeenAt == nil || w.AsOf.After(*out.LastSeenAt)) {
			out.LastSeenAt = w.AsOf
		}
	}
	if out.SessionPercent == nil && out.WeeklyPercent == nil && out.MonthlyPercent == nil && out.QuotaPercent == nil && out.Tokens == nil && out.CostUSD == nil {
		return nil
	}
	return out
}

const staleAfter = 30 * time.Minute

// MarkStale operates on the response, never the persisted observation.
// An idle harness doesn't make a known reading suspect just by aging.
func (p *PlanUsage) MarkStale(now, lastActivity time.Time) {
	if p == nil {
		return
	}
	p.Stale = false
	for _, scoped := range p.AgyGroups {
		scoped.MarkStale(now, lastActivity)
	}
	for _, kind := range windowKinds {
		w := p.window(kind)
		if w.Percent == nil {
			continue
		}
		w.Stale = w.AsOf == nil || (now.Sub(*w.AsOf) > staleAfter && lastActivity.After(*w.AsOf))
		p.Stale = p.Stale || w.Stale
		p.setWindow(kind, w)
	}
}

func (w Window) blocked(now time.Time) bool {
	return w.Percent != nil && *w.Percent >= 100 && !w.expired(now)
}

// A frozen screen isn't a new sample, even if parsing the same countdown
// again resolves it to a later instant. Partial lines retain known resets.
func (p *PlanUsage) observe(kind string, next Window) bool {
	w := p.window(kind)
	if next.olderThan(w) {
		return false
	}
	samePercent := w.Percent != nil && *w.Percent == *next.Percent
	sameText := next.ResetText == "" || next.ResetText == w.ResetText
	sameReset := next.ResetsAt == nil || (w.ResetsAt != nil && (next.ResetText != "" || next.ResetsAt.Equal(*w.ResetsAt)))
	if samePercent && sameText && sameReset {
		return false
	}
	if !w.expired(*next.AsOf) {
		if next.ResetsAt == nil {
			next.ResetsAt = w.ResetsAt
		}
		if next.ResetText == "" {
			next.ResetText = w.ResetText
		}
	}
	p.setWindow(kind, next)
	return true
}
