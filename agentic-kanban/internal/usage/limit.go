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
	Group     AgyGroup
	agy       *agyDecisions
	other     string
	blocked   bool
}

// HasWarning reports an observed but unreliable window. Missing usage is
// flagged only on slots the board already lists.
func (l Limit) HasWarning() bool { return l.Warning != "" && l.Warning != "usage unknown" }

// SlotStatus includes advisory limits that do not consume a board's slots.
func (l Limit) SlotStatus() string {
	if l.other == "" {
		return l.Status()
	}
	if l.Until.IsZero() {
		return l.other
	}
	return l.Status() + "; " + l.other
}

func (l Limit) HasAgyGroups() bool { return l.agy != nil }

func (l Limit) HasAdvisory() bool { return l.other != "" }

func (l Limit) Status() string {
	status := l.status()
	if !l.Until.IsZero() && l.Group != "" {
		return l.Group.Label() + " models " + status
	}
	return status
}

func (l Limit) status() string {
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
	if p == nil || len(p.AgyGroups) == 0 {
		return p.limitAt(now)
	}
	raw := p
	if p.agyCLI {
		raw = p.agyGroup("")
	}
	unscoped := raw.limitAt(now)
	if !p.agyCLI {
		unscoped = stricter(unscoped, p.agyGroup("").limitAt(now))
	}
	if p.agyGroup(AgyGemini) == nil && p.agyGroup(AgyClaudeGPT) == nil {
		return unscoped
	}
	strict := unscoped
	scoped := &agyDecisions{}
	for _, g := range agyGroups {
		plan := p.agyGroup(g)
		l := plan.limitAt(now)
		if !l.Until.IsZero() {
			l.Group = g
		}
		strict = stricter(strict, l)
		scoped.set(g, stricter(unscoped, l), plan != nil)
	}
	strict.agy = scoped
	return strict
}

func (p *PlanUsage) limitAt(now time.Time) Limit {
	var l Limit
	known := false
	for _, kind := range windowKinds {
		w := p.window(kind)
		if w.Percent == nil || w.expired(now) {
			continue
		}
		known = true
		l.blocked = l.blocked || w.blocked(now)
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
	if l.agy != nil && until.After(now) {
		scoped := *l.agy
		scoped.gemini = scoped.gemini.withOverride(now, until)
		scoped.thirdParty = scoped.thirdParty.withOverride(now, until)
		l = l.withOverride(now, until)
		l.agy = &scoped
		return l
	}
	return l.withOverride(now, until)
}

func (l Limit) withOverride(now, until time.Time) Limit {
	if until.After(now) && until.After(l.Until) {
		return Limit{Until: until, Window: "manual"}
	}
	return l
}

type agyDecisions struct {
	gemini, thirdParty           Limit
	geminiKnown, thirdPartyKnown bool
}

func (d *agyDecisions) set(g AgyGroup, l Limit, known bool) {
	if g == AgyGemini {
		d.gemini, d.geminiKnown = l, known
	} else {
		d.thirdParty, d.thirdPartyKnown = l, known
	}
}

func stricter(a, b Limit) Limit {
	blocked := a.blocked || b.blocked
	if b.Until.After(a.Until) || a.Until.IsZero() && b.Until.IsZero() &&
		(b.HasWarning() || a.Warning == "usage unknown") {
		a = b
	}
	a.blocked = blocked
	return a
}

// ForModel narrows an Antigravity decision to the selected quota pool. An
// unrecognized model or unscoped limit retains the conservative answer.
func (l Limit) ForModel(model string) Limit { return l.ForAgyGroup(AgyModelGroup(model)) }

func (l Limit) ForAgyGroup(group AgyGroup) Limit {
	if l.agy == nil || group == "" {
		return l
	}
	selected, other := l.agy.gemini, l.agy.thirdParty
	if group == AgyClaudeGPT {
		selected, other = other, selected
	}
	if other.Group != "" && other.Group != group && !other.Until.IsZero() {
		selected.other = other.Status()
	}
	return selected
}

// WidgetLimit avoids showing a global cap of zero while a measured pool can
// still run. Unknown readings retain the conservative aggregate.
func (l Limit) WidgetLimit() Limit {
	if l.agy != nil && (l.agy.geminiKnown && l.agy.gemini.Until.IsZero() && !l.agy.gemini.blocked ||
		l.agy.thirdPartyKnown && l.agy.thirdParty.Until.IsZero() && !l.agy.thirdParty.blocked) {
		return Limit{}
	}
	return l
}

func (l Limit) SameDeadlines(other Limit) bool {
	return l.Until.Equal(other.Until) &&
		l.ForAgyGroup(AgyGemini).Until.Equal(other.ForAgyGroup(AgyGemini).Until) &&
		l.ForAgyGroup(AgyClaudeGPT).Until.Equal(other.ForAgyGroup(AgyClaudeGPT).Until)
}
