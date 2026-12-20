package director

import (
	"context"
	"log"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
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

// ObserveLimits is called serially by the usage sampler. Quotas are global;
// send once per destination, even when many projects share a root director.
func (d *Director) ObserveLimits(ctx context.Context, limits map[string]usage.Limit) {
	var changes []string
	for id, l := range limits {
		if l.Until.Equal(d.limited[id]) {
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
	d.limited = map[string]time.Time{}
	for id, l := range limits {
		if !l.Until.IsZero() {
			d.limited[id] = l.Until
		}
	}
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
