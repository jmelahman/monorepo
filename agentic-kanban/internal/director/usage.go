package director

import (
	"context"
	"log"
	"maps"
	"slices"
	"strings"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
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
	var changes []string
	seen := map[string]bool{}
	for id := range limits {
		seen[id] = true
	}
	for id := range d.limited {
		seen[id] = true
	}
	for _, id := range slices.Sorted(maps.Keys(seen)) {
		l := limits[id]
		prev := d.limited[id]
		if prev.Until.Equal(l.Until) && (l.Until.IsZero() || prev.Source == l.Window) {
			continue
		}
		if l.Until.IsZero() {
			changes = append(changes, id+" limit lifted")
		} else {
			changes = append(changes, id+" "+l.Status())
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
	for id, l := range limits {
		if !l.Until.IsZero() {
			next[id] = db.HarnessLimitNotice{Until: l.Until, Source: l.Window}
		}
	}
	if err := d.cfg.Store.SetHarnessLimitNotices(ctx, next); err != nil {
		log.Printf("director: persist usage notices: %v", err)
	}
	d.limited = next
	sent := map[int64]bool{}
	for _, b := range boards {
		target := d.notifyTarget(ctx, b.ID)
		if target == 0 || sent[target] {
			continue
		}
		sent[target] = true
		for _, change := range changes {
			d.notices.enqueueLine(ptyID(target), "usage:"+change, "[kanban] "+change)
		}
	}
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
		if q := quotas[id]; !q.Until.IsZero() {
			lines = append(lines, id+" "+q.Status())
		}
	}
	return strings.Join(lines, ", ")
}
