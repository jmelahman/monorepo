package usage

import (
	"strings"
	"time"
)

// Limit is a dispatch decision, never persisted back to plan or board files.
type Limit struct {
	Until     time.Time
	Window    string
	ResetText string
	Warning   string
}

// HasWarning reports an observed but unreliable window. Missing usage is
// flagged only on slots the board already lists.
func (l Limit) HasWarning() bool { return l.Warning != "" && l.Warning != "usage unknown" }

func (l Limit) Status() string {
	if l.Until.IsZero() {
		return l.Warning
	}
	switch l.Window {
	case "":
		return "limited until " + l.Until.UTC().Format("2006-01-02 15:04:05Z")
	case "quota":
		if text := strings.TrimPrefix(strings.TrimSpace(l.ResetText), "in "); text != "" {
			return "limited until " + l.Until.UTC().Format("2006-01-02 15:04:05Z") + " (resets in " + text + ")"
		}
		return "limited until " + l.Until.UTC().Format("2006-01-02 15:04:05Z") + " (quota)"
	default:
		return "limited until " + l.Until.UTC().Format("2006-01-02 15:04:05Z") + " (" + l.Window + ")"
	}
}

// LimitAt checks every window, not just the headline. An overlapping shorter
// limit cannot release a longer one. Unknown resets are never estimated.
func (p *PlanUsage) LimitAt(now time.Time) Limit {
	var l Limit
	known := false
	for _, kind := range windowKinds {
		w := p.window(kind)
		if w.Percent == nil || w.expired(now) {
			continue
		}
		known = true
		switch {
		case w.blocked(now) && w.ResetsAt == nil:
			l.Warning = "reset unknown"
		// A stale observation never clears a detected limit: it still holds
		// until its known reset or until fresh usage shows quota available.
		case w.blocked(now) && w.ResetsAt.After(l.Until):
			l.Until, l.Window, l.ResetText = *w.ResetsAt, kind, w.ResetText
		case w.Stale || w.AsOf == nil:
			l.Warning = "usage stale"
		}
	}
	if !known {
		l.Warning = "usage unknown"
	}
	return l
}

// WithOverride never shortens a provider block.
func (l Limit) WithOverride(now, until time.Time) Limit {
	if until.After(now) && until.After(l.Until) {
		return Limit{Until: until, Window: "manual"}
	}
	return l
}
