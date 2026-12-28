package director

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/kanbantoml"
)

type checkinBoard struct {
	columns  []db.Column
	tickets  []db.Ticket
	sessions []db.Session
	// waiting reports whether a ticket holds an unanswered question; nil
	// when no file is read (a board queueing from Ready).
	waiting func(slug string) bool
	// globalCaps are the caps counted across all boards, and elsewhere the
	// harness of each worker on the other boards (nil without global caps).
	globalCaps board.WorkerCaps
	elsewhere  []string
}

func (d *Director) loadCheckinBoard(ctx context.Context, boardID int64) (checkinBoard, error) {
	cols, err := d.cfg.Store.ListColumns(ctx, boardID)
	if err != nil {
		return checkinBoard{}, err
	}
	tickets, err := d.cfg.Store.ListTickets(ctx, boardID)
	if err != nil {
		return checkinBoard{}, err
	}
	sessions, err := d.cfg.Store.ListSessionsByBoard(ctx, boardID)
	if err != nil {
		return checkinBoard{}, err
	}
	out := checkinBoard{columns: cols, tickets: tickets, sessions: sessions}
	if out.globalCaps, err = d.cfg.Store.WorkerCaps(ctx); err != nil {
		return checkinBoard{}, err
	}
	if !out.globalCaps.Empty() {
		out.elsewhere = d.cfg.Sessions.WorkersElsewhere(sessions)
	}
	if q := QueueColumn(cols); q.ColumnID != 0 && !q.Legacy {
		out.waiting = WaitingOnUser(ctx, d.cfg.Store, boardID)
	}
	return out, nil
}

type capacitySnapshot struct {
	// queue is where the board's queue comes from; its ColumnID is 0 when
	// the board has no queue column.
	queue       QueueSource
	queued      int
	slots       board.WorkerSlots
	lastStarted time.Time
}

func (d *Director) sampleCapacity(b checkinBoard, limits board.Director) capacitySnapshot {
	c := capacitySnapshot{slots: board.NewWorkerSlots(limits.MaxSessions, limits.HarnessLimits)}
	c.slots.WithGlobal(b.globalCaps, b.elsewhere)
	c.queue = QueueColumn(b.columns)
	if c.queue.ColumnID == 0 {
		return c
	}
	c.queued = CountQueuedTickets(c.queue, b.tickets, b.waiting)
	for _, s := range b.sessions {
		if s.StartedAt != nil && *s.StartedAt > 0 {
			if started := time.Unix(*s.StartedAt, 0); started.After(c.lastStarted) {
				c.lastStarted = started
			}
		}
		if d.cfg.Sessions != nil {
			if id, running := d.cfg.Sessions.AgentHarness(s.ID); running {
				c.slots.Occupy(id)
			}
		}
	}
	return c
}

// freeCapacity describes the usable worker slots, respecting the total and
// per-harness caps, the board's and the global ones, and any fixed choice of
// worker harness.
func (c capacitySnapshot) freeCapacity(limits board.Director) string {
	if c.queue.ColumnID == 0 || !limits.May(board.ActWorkers) || c.slots.Used >= c.slots.Total() {
		return ""
	}
	overallFree := c.slots.Total() - c.slots.Used
	hasUncapped := false
	usableCap := 0
	sumFree := 0
	parts := make([]string, 0, len(harness.Registry))
	for _, h := range harness.Registry {
		if limits.WorkerHarness != "" && limits.WorkerHarness != h.ID {
			continue
		}
		slot := c.slots.ByHarness[h.ID]
		if limit, capped := slot.Cap(); !capped {
			hasUncapped = true
		} else {
			if limit <= 0 {
				continue
			}
			usableCap += limit
		}
		hFree := c.slots.Free(h.ID)
		if hFree == 0 {
			continue
		}
		sumFree += hFree
		parts = append(parts, fmt.Sprintf("%s %s used", h.ID, slot.Count()))
	}
	if len(parts) == 0 {
		return ""
	}
	free := overallFree
	total := c.slots.Total()
	if !hasUncapped {
		free = min(overallFree, sumFree)
		total = min(total, usableCap)
	}
	if g := c.slots.GlobalLimit; g != nil {
		parts = append(parts, fmt.Sprintf("all workers %d/%d overall", *c.slots.GlobalUsed, *g))
	}
	return fmt.Sprintf("%d/%d usable slots free (%s)", free, total, strings.Join(parts, ", "))
}

func idleCapacityLine(q QueueSource, free string) string {
	if q.Legacy {
		return "idle capacity: " + free + "; queue is empty: nothing in " + q.Name + ", groom Backlog into " + q.Name
	}
	return "idle capacity: " + free + "; queue is empty: nothing in " + q.Name + " without an open question"
}

// queueStalledLine reports queued work and free slots that have gone unused.
func queueStalledLine(c capacitySnapshot, age time.Duration, free string) string {
	return fmt.Sprintf("queue stalled: %d queued in %s, no worker started for %s; %s", c.queued, c.queue.Name, formatCheckinDuration(age), free)
}

// RecordWorkerStart resets the queue stall clock after a successful dispatch,
// including when the work is sent to a session whose PTY is already running.
func (d *Director) RecordWorkerStart(boardID int64, now time.Time) {
	if d == nil || d.checkins == nil || !d.capacityAlertsEnabled() || d.readyStallAfter() == 0 {
		return
	}
	d.checkins.mu.Lock()
	defer d.checkins.mu.Unlock()
	if d.checkins.readySince[boardID].Before(now) {
		d.checkins.readySince[boardID] = now
	}
}

// readyStallAge tracks how long queued work and free capacity have coexisted
// without a start. A failure to sample breaks the observation window.
func (t *checkinTracker) readyStallAge(boardID int64, now time.Time, waiting bool, lastStarted time.Time) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !waiting {
		delete(t.readySince, boardID)
		return 0
	}
	since := t.readySince[boardID]
	if since.IsZero() {
		since = now
	}
	if lastStarted.After(since) {
		since = lastStarted
	}
	t.readySince[boardID] = since
	return now.Sub(since)
}

func (d *Director) capacityAlertsEnabled() bool {
	return d.cfg.CapacityAlerts == nil || *d.cfg.CapacityAlerts
}

func (d *Director) idleCapacityCooldown() time.Duration {
	if v := d.cfg.IdleCapacityCooldown; v != nil && *v >= 0 {
		return *v
	}
	return kanbantoml.DefaultIdleCapacityCooldown
}

func (d *Director) readyStallAfter() time.Duration {
	if v := d.cfg.ReadyStallAfter; v != nil && *v >= 0 {
		return *v
	}
	return kanbantoml.DefaultReadyStallAfter
}

func idleCapacityKey(boardID int64) string {
	return fmt.Sprintf("idle-capacity:%d", boardID)
}

// notifyIdleCapacity queues a deterministic line alongside a finish notice
// without running the decision model or waiting for the next check-in.
func (d *Director) notifyIdleCapacity(ctx context.Context, boardID, target int64) {
	cooldown := d.idleCapacityCooldown()
	if !d.capacityAlertsEnabled() || cooldown == 0 || d.cfg.Store == nil || d.Paused() {
		return
	}
	key := idleCapacityKey(boardID)
	// Leave an already-pending idle-capacity notice untouched until delivered or dropped.
	if d.notices.pendingKey(key) {
		return
	}
	now := d.notices.now()
	t := d.checkins
	t.mu.Lock()
	withinCooldown := now.Sub(t.lastCapacityNotice[boardID]) < cooldown
	t.mu.Unlock()
	if withinCooldown {
		return
	}
	sample, err := d.loadCheckinBoard(ctx, boardID)
	if err != nil {
		return
	}
	quotas := d.usageLimits(ctx)
	if quotas["agy"].HasAgyGroups() {
		b, _ := d.cfg.Store.GetBoard(ctx, boardID)
		quotas = BoardUsageLimits(b, quotas)
	}
	limits := EffectiveLimits(d.Limits(ctx, boardID), quotas)
	c := d.sampleCapacity(sample, limits)
	free := c.freeCapacity(limits)
	if c.queued != 0 || free == "" {
		t.mu.Lock()
		delete(t.idleCapacity, boardID)
		t.mu.Unlock()
		return
	}

	title := "[kanban] "
	if target != boardID {
		b, err := d.cfg.Store.GetBoard(ctx, boardID)
		if err != nil {
			return
		}
		title += fmt.Sprintf("(%s) ", sanitizeInline(b.Slug, 80))
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	// Recheck under the lock: concurrent finish reports share a board budget,
	// and idle capacity is sent only when it newly becomes true.
	if t.idleCapacity[boardID] || now.Sub(t.lastCapacityNotice[boardID]) < cooldown {
		return
	}
	prevLast := t.lastCapacityNotice[boardID]
	t.pendingIdleCapacity[boardID] = pendingIdleState{prevLast: prevLast}
	t.idleCapacity[boardID] = true
	t.lastCapacityNotice[boardID] = now
	d.notices.enqueueLine(ptyID(target), key, title+idleCapacityLine(c.queue, free))
}
