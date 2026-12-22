package director

import (
	"context"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
)

// limitNoticeCoalesce is how long quick successive worker-limit changes are
// gathered into one notice line before it is queued.
var limitNoticeCoalesce = 200 * time.Millisecond

// limitState is the part of a board's director settings that worker-limit
// notices compare: max_sessions and the per-harness caps.
type limitState struct {
	max     int
	harness map[string]int
}

func limitStateOf(d board.Director) limitState {
	return limitState{max: d.MaxSessions, harness: maps.Clone(d.HarnessLimits)}
}

func (s limitState) equal(o limitState) bool {
	return s.max == o.max && maps.Equal(s.harness, o.harness)
}

type limitBurst struct {
	base    limitState
	current limitState
	seq     uint64
	timer   *time.Timer
}

// readLimitState reads a board's actual board.json worker limits, returning
// ok=false when board.json is missing, unreadable, or invalid so a transient
// error is never mistaken for a change to default limits.
func (d *Director) readLimitState(ctx context.Context, boardID int64) (limitState, bool) {
	_, _, fb, err := d.open(ctx, boardID)
	if err != nil {
		return limitState{}, false
	}
	return limitStateOf(fb.Limits()), true
}

// ObserveLimitsFile compares a board's current board.json worker limits with
// the last limits observed for it and queues a notice when they changed. On
// the first observation it only records the baseline. Filesync calls it when
// a board's board.json is observed changing.
func (d *Director) ObserveLimitsFile(ctx context.Context, boardID int64) {
	if d == nil || d.cfg.Store == nil {
		return
	}
	cur, ok := d.readLimitState(ctx, boardID)
	if !ok {
		return
	}
	d.limitsMu.Lock()
	prev, ok := d.limitsKnown[boardID]
	if !ok {
		d.ensureLimitMapsLocked()
		d.limitsKnown[boardID] = cur
		d.limitsMu.Unlock()
		return
	}
	d.limitsMu.Unlock()
	if cur.equal(prev) {
		return
	}
	d.noteLimitChange(ctx, boardID, prev, cur)
}

func (d *Director) ensureLimitMapsLocked() {
	if d.limitsKnown == nil {
		d.limitsKnown = map[int64]limitState{}
	}
	if d.limitBursts == nil {
		d.limitBursts = map[int64]*limitBurst{}
	}
	if d.limitQueuedBase == nil {
		d.limitQueuedBase = map[int64]limitState{}
	}
}

// noteLimitChange records that boardID's worker limits changed from old to
// cur and schedules a coalesced one-line notice for the board's director.
func (d *Director) noteLimitChange(ctx context.Context, boardID int64, old, cur limitState) {
	if d == nil || old.equal(cur) {
		return
	}
	key := limitNoticeKey(boardID)
	d.limitsMu.Lock()
	d.ensureLimitMapsLocked()
	if prev, ok := d.limitsKnown[boardID]; ok {
		if prev.equal(cur) {
			d.limitsMu.Unlock()
			return
		}
		old = prev
	}
	d.limitsKnown[boardID] = cur

	if b := d.limitBursts[boardID]; b != nil {
		b.current = cur
		d.armLimitBurstLocked(boardID, b)
		d.limitsMu.Unlock()
		return
	}

	// If a line for this board is still pending in the notice queue,
	// update it in place from the original baseline so successive changes
	// become one cumulative line rather than two (and drop it if reverted).
	if d.notices != nil && d.notices.pendingKey(key) {
		if base, ok := d.limitQueuedBase[boardID]; ok {
			d.syncPendingLimitNoticeLocked(ctx, boardID, key, base, cur)
			d.limitsMu.Unlock()
			return
		}
	}

	b := &limitBurst{base: old, current: cur}
	d.limitBursts[boardID] = b
	d.armLimitBurstLocked(boardID, b)
	d.limitsMu.Unlock()
}

func (d *Director) armLimitBurstLocked(boardID int64, b *limitBurst) {
	if b.timer != nil {
		b.timer.Stop()
	}
	b.seq++
	seq := b.seq
	b.timer = time.AfterFunc(limitNoticeCoalesce, func() {
		d.flushLimitBurst(boardID, seq)
	})
}

func (d *Director) flushLimitBurst(boardID int64, seq uint64) {
	d.limitsMu.Lock()
	b := d.limitBursts[boardID]
	if b == nil || b.seq != seq {
		d.limitsMu.Unlock()
		return
	}
	delete(d.limitBursts, boardID)
	base, cur := b.base, b.current
	key := limitNoticeKey(boardID)
	if d.notices != nil && d.notices.pendingKey(key) {
		if qb, ok := d.limitQueuedBase[boardID]; ok {
			base = qb
		}
	}
	d.syncPendingLimitNoticeLocked(context.Background(), boardID, key, base, cur)
	d.limitsMu.Unlock()
}

// syncPendingLimitNoticeLocked updates, queues, or drops boardID's pending
// limit-change notice to match base -> cur. Caller holds d.limitsMu.
func (d *Director) syncPendingLimitNoticeLocked(ctx context.Context, boardID int64, key string, base, cur limitState) {
	if base.equal(cur) {
		if d.notices != nil {
			d.notices.deleteKey(key)
		}
		delete(d.limitQueuedBase, boardID)
		return
	}
	line, target := d.limitNoticeLine(ctx, boardID, base, cur)
	if target == 0 || line == "" {
		if d.notices != nil {
			d.notices.deleteKey(key)
		}
		delete(d.limitQueuedBase, boardID)
		return
	}
	d.limitQueuedBase[boardID] = base
	d.notices.replaceLine(ptyID(target), key, line)
}

// limitNoticeLine formats and routes a worker-limits change notice.
func (d *Director) limitNoticeLine(ctx context.Context, boardID int64, old, cur limitState) (string, int64) {
	change := formatLimitChange(old, cur)
	if change == "" {
		return "", 0
	}
	target, why := d.routeNotice(ctx, boardID)
	if target == 0 {
		log.Printf("director notices: board %d: worker limits changed not delivered: %s", boardID, why)
		return "", 0
	}
	name := fmt.Sprintf("board %d", boardID)
	if b, err := d.cfg.Store.GetBoard(ctx, boardID); err == nil && b != nil {
		switch {
		case b.Slug != "":
			name = b.Slug
		case b.Name != "":
			name = b.Name
		}
	}
	line := fmt.Sprintf("[kanban] worker limits changed on %s: %s", sanitizeInline(name, 80), change)
	return line, target
}

// formatLimitChange renders the differences between two limit states, e.g.
// "max 5 -> 7, claude 2 -> 4".
func formatLimitChange(old, cur limitState) string {
	var parts []string
	if old.max != cur.max {
		parts = append(parts, fmt.Sprintf("max %d -> %d", old.max, cur.max))
	}
	ids := map[string]bool{}
	for id := range old.harness {
		ids[id] = true
	}
	for id := range cur.harness {
		ids[id] = true
	}
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		ov, ook := old.harness[id]
		nv, nok := cur.harness[id]
		if ook == nok && ov == nv {
			continue
		}
		switch {
		case ook && nok:
			parts = append(parts, fmt.Sprintf("%s %d -> %d", id, ov, nv))
		case ook:
			parts = append(parts, fmt.Sprintf("%s %d -> unset", id, ov))
		default:
			parts = append(parts, fmt.Sprintf("%s unset -> %d", id, nv))
		}
	}
	return strings.Join(parts, ", ")
}

func limitNoticeKey(boardID int64) string {
	return fmt.Sprintf("limits:%d", boardID)
}
