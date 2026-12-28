package usage

import (
	"strings"
	"time"
)

// AgyGroup identifies an independent Antigravity quota pool.
type AgyGroup string

const (
	AgyGemini    AgyGroup = "gemini"
	AgyClaudeGPT AgyGroup = "3p"
)

var agyGroups = [...]AgyGroup{AgyGemini, AgyClaudeGPT}

func (g AgyGroup) Label() string {
	switch g {
	case AgyGemini:
		return "Gemini"
	case AgyClaudeGPT:
		return "Claude and GPT"
	default:
		return ""
	}
}

func AgyModelGroup(model string) AgyGroup {
	model = strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.HasPrefix(model, "gemini-"), model == "gemini",
		model == "orchestrator", strings.HasPrefix(model, "orchestrator-"):
		return AgyGemini
	case strings.HasPrefix(model, "claude-"), strings.HasPrefix(model, "gpt-"):
		return AgyClaudeGPT
	default:
		return ""
	}
}

func agyGroupName(name string) AgyGroup {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "gemini", "gemini models":
		return AgyGemini
	case "claude and gpt", "claude and gpt models":
		return AgyClaudeGPT
	default:
		return ""
	}
}

func agyBucketGroup(id string) AgyGroup {
	switch {
	case strings.HasPrefix(id, "gemini-"):
		return AgyGemini
	case strings.HasPrefix(id, "3p-"):
		return AgyClaudeGPT
	default:
		return ""
	}
}

func agyWindowKind(window string) string {
	switch strings.ToLower(strings.TrimSpace(window)) {
	case "weekly", "7d", "week":
		return "weekly"
	case "5h", "5-hour", "five-hour", "session", "hourly":
		return "session"
	case "monthly", "30d", "month":
		return "monthly"
	default:
		return ""
	}
}

func agyKeepFullest(p *PlanUsage, kind string, w Window) {
	cur := p.window(kind)
	if cur.Percent == nil || *w.Percent > *cur.Percent ||
		(*w.Percent == *cur.Percent && w.ResetsAt != nil && (cur.ResetsAt == nil || w.ResetsAt.After(*cur.ResetsAt))) {
		p.setWindow(kind, w)
	}
}

func (p *PlanUsage) agyGroup(group AgyGroup) *PlanUsage {
	if p == nil {
		return nil
	}
	return p.AgyGroups[group]
}

func (p *PlanUsage) setAgyGroup(group AgyGroup, scoped *PlanUsage) {
	if p.AgyGroups == nil {
		p.AgyGroups = make(map[AgyGroup]*PlanUsage)
	}
	p.AgyGroups[group] = scoped
}

// UpdateAgyScreenCache keeps the old screen/hold logic independent for each
// pool. Only a complete, newer CLI snapshot can replace pre-group CLI holds.
func UpdateAgyScreenCache(screen, reading *PlanUsage, banners map[AgyGroup][]AgyLimit, now time.Time) (*PlanUsage, bool) {
	out, changed := MergeAgyScreenTracked(screen, banners[""], now)
	if out == nil {
		out = &PlanUsage{Source: "agy-screen"}
	}
	if reading != nil && !reading.agyCompleteAt.IsZero() {
		for _, kind := range windowKinds {
			w := out.window(kind)
			if w.Source == "agy-usage" && (w.AsOf == nil || reading.agyCompleteAt.After(*w.AsOf)) {
				out.setWindow(kind, Window{})
				changed = true
			}
		}
	}
	raw := reading
	if reading != nil && len(reading.AgyGroups) > 0 {
		raw = reading.agyGroup("")
	}
	// Keep new unclassified CLI limits separate from the legacy flat hold;
	// otherwise the next complete sample would mistake them for old data.
	unscoped, held := HoldAgyLimits(out.agyGroup(""), raw, now)
	cleared := ClearAgyScreenLimits(out, reading, now)
	if unscoped != nil {
		cleared = ClearAgyScreenLimits(unscoped, reading, now) || cleared
		out.setAgyGroup("", unscoped)
	}
	changed = changed || held || cleared
	for _, group := range agyGroups {
		p, observed := MergeAgyScreenTracked(out.agyGroup(group), banners[group], now)
		p, held = HoldAgyLimits(p, reading.agyGroup(group), now)
		cleared = reading != nil && !reading.agyCompleteAt.IsZero() && ClearAgyScreenLimits(p, reading.agyGroup(group), now)
		if p != nil {
			out.setAgyGroup(group, p)
		}
		changed = changed || observed || held || cleared
	}
	return out, changed
}

// AgyDisplayPlan projects scoped readings onto the existing widget fields.
// When a measured pool is usable, show it rather than a spent pool's meters.
func (p *PlanUsage) AgyDisplayPlan(now time.Time) *PlanUsage {
	if p == nil || len(p.AgyGroups) == 0 {
		return p
	}
	out := *p
	out.AgyGroups = nil
	usable := false
	for _, group := range agyGroups {
		l := p.agyGroup(group).limitAt(now)
		usable = usable || (!l.blocked && l.Warning != "usage unknown")
	}
	for _, group := range agyGroups {
		scoped := p.agyGroup(group)
		if scoped == nil || (usable && scoped.limitAt(now).blocked) {
			continue
		}
		for _, kind := range windowKinds {
			if w := scoped.window(kind); w.Percent != nil {
				agyKeepFullest(&out, kind, w)
				out.Stale = out.Stale || w.Stale
				if w.AsOf != nil && (out.LastSeenAt == nil || w.AsOf.After(*out.LastSeenAt)) {
					out.LastSeenAt = w.AsOf
				}
			}
		}
	}
	return &out
}
