package director

import (
	"context"
	"log"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/usage"
)

// SetUsageReader wires the shared server sampler before check-ins start.
func (d *Director) SetUsageReader(read func(context.Context) (map[string]usage.Limit, error)) {
	d.readUsage = read
}

func (d *Director) usageLimits(ctx context.Context) map[string]usage.Limit {
	if d.readUsage == nil {
		return nil
	}
	limits, err := d.readUsage(ctx)
	if err != nil {
		log.Printf("director: usage: %v", err)
	}
	return limits
}

func (d *Director) loadLimitNotices(ctx context.Context) bool {
	if d.limitsLoaded {
		return true
	}
	if d.cfg.Store == nil {
		d.limitsLoaded = true
		return true
	}
	saved, err := d.cfg.Store.HarnessLimitNotices(ctx)
	if err != nil {
		log.Printf("director: load usage notices: %v", err)
		return false
	}
	d.limited = saved
	d.limitsLoaded = true
	return true
}

// ObserveLimits is called serially by the usage sampler. Quotas are global;
// send once per destination, even when many projects share a root director.
func (d *Director) ObserveLimits(ctx context.Context, limits map[string]usage.Limit) {
	if !d.loadLimitNotices(ctx) {
		return
	}
	// Persist a separate transition history for each worker model group.
	// A director gets only the decisions that apply to the boards it runs.
	current := limits
	if l := limits["agy"]; l.HasAgyGroups() || !d.limited["agy:gemini"].Until.IsZero() || !d.limited["agy:3p"].Until.IsZero() {
		current = maps.Clone(limits)
		if current == nil {
			current = make(map[string]usage.Limit)
		}
		current["agy:gemini"] = l.ForAgyGroup(usage.AgyGemini)
		current["agy:3p"] = l.ForAgyGroup(usage.AgyClaudeGPT)
	}
	changes := map[string]string{}
	seen := map[string]bool{}
	for id := range current {
		seen[id] = true
	}
	for id := range d.limited {
		seen[id] = true
	}
	for id := range seen {
		l := current[id]
		prev, ok := d.limited[id]
		// On upgrade, the old harness-wide block applied to every group.
		if !ok && strings.HasPrefix(id, "agy:") && !strings.Contains(d.limited["agy"].Source, ":") {
			prev = d.limited["agy"]
		}
		if prev.Until.Equal(l.Until) && (l.Until.IsZero() || prev.Source == noticeSource(l)) {
			continue
		}
		name, group, _ := strings.Cut(id, ":")
		if l.Until.IsZero() {
			if label := usage.AgyGroup(group).Label(); label != "" {
				name += " " + label + " models"
			}
			changes[id] = name + " limit lifted"
			if l.HasAdvisory() {
				changes[id] += "; " + l.SlotStatus()
			}
		} else {
			changes[id] = name + " " + l.SlotStatus()
		}
	}
	if len(changes) == 0 {
		return
	}
	boards, err := d.cfg.Store.ListBoards(ctx)
	if err != nil {
		log.Printf("director: usage notices: %v", err)
		return
	}
	next := map[string]db.HarnessLimitNotice{}
	for id, l := range current {
		if !l.Until.IsZero() {
			next[id] = db.HarnessLimitNotice{Until: l.Until, Source: noticeSource(l)}
		}
	}
	if err := d.cfg.Store.SetHarnessLimitNotices(ctx, next); err != nil {
		log.Printf("director: persist usage notices: %v", err)
	}
	d.limited = next
	ids := slices.Sorted(maps.Keys(changes))
	sent := map[int64]map[string]bool{}
	for _, b := range boards {
		target := d.notifyTarget(ctx, b.ID)
		if target == 0 {
			continue
		}
		if sent[target] == nil {
			sent[target] = map[string]bool{}
		}
		agyKey := "agy"
		if _, scoped := current["agy:gemini"]; scoped {
			if group := usage.AgyModelGroup(agyWorkerModel(&b)); group != "" {
				agyKey += ":" + string(group)
			}
		}
		for _, id := range ids {
			if (id == "agy" || strings.HasPrefix(id, "agy:")) && id != agyKey {
				continue
			}
			change := changes[id]
			if !sent[target][change] {
				d.notices.enqueueLine(ptyID(target), "usage:"+change, "[kanban] "+change)
				sent[target][change] = true
			}
		}
	}
}

func noticeSource(l usage.Limit) string {
	if l.Group == "" {
		return l.Window
	}
	return l.Window + ":" + string(l.Group)
}

func agyWorkerModel(b *db.Board) string {
	if b == nil {
		return ""
	}
	project, err := session.NormalizeProjectDir(b.ProjectDir)
	if err != nil || project == "" || b.RepoPath == "" {
		return harness.ModelFor(b.RepoPath, "agy")
	}
	return harness.ModelForFrom(b.RepoPath, filepath.Join(b.RepoPath, filepath.FromSlash(project)), "agy")
}

// BoardUsageLimits selects the model pool used for automatic refill on b.
func BoardUsageLimits(b *db.Board, quotas map[string]usage.Limit) map[string]usage.Limit {
	l, ok := quotas["agy"]
	if !ok || !l.HasAgyGroups() {
		return quotas
	}
	out := maps.Clone(quotas)
	out["agy"] = l.ForModel(agyWorkerModel(b))
	return out
}

// EffectiveLimits overlays current usage without modifying board settings.
func EffectiveLimits(limits board.Director, quotas map[string]usage.Limit) board.Director {
	limits.HarnessLimits = maps.Clone(limits.HarnessLimits)
	for id, q := range quotas {
		if !q.Until.IsZero() {
			if limits.HarnessLimits == nil {
				limits.HarnessLimits = map[string]int{}
			}
			limits.HarnessLimits[id] = 0
		}
	}
	return limits
}

func limitSummary(quotas map[string]usage.Limit) string {
	var lines []string
	for _, id := range slices.Sorted(maps.Keys(quotas)) {
		if q := quotas[id]; !q.Until.IsZero() || q.HasAdvisory() {
			lines = append(lines, id+" "+q.SlotStatus())
		}
	}
	return strings.Join(lines, ", ")
}
