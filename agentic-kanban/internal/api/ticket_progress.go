package api

import (
	"context"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/kanbantoml"
	"github.com/jmelahman/kanban/internal/usage"
)

// decorateTicketProgress fills t.Progress for a single ticket response, such
// as a ticket_updated or ticket_moved SSE payload, using the same derivation
// as the board state response.
func (h *handlers) decorateTicketProgress(ctx context.Context, t *db.Ticket) {
	if t == nil || h.store == nil {
		return
	}
	b, err := h.store.GetBoard(ctx, t.BoardID)
	if err != nil {
		return
	}
	cols, err := h.store.ListColumns(ctx, t.BoardID)
	if err != nil {
		return
	}
	var sessions []db.Session
	if sess, err := h.store.GetSessionByTicket(ctx, t.ID); err == nil && sess != nil {
		sessions = []db.Session{*sess}
	}
	tickets := []db.Ticket{*t}
	byTicket := h.decorateTicketsWithSessions(tickets, sessions)
	h.decorateTicketsWithProgress(ctx, b, cols, tickets, sessions, byTicket)
	t.Progress = tickets[0].Progress
}

// decorateTicketsWithProgress fills each ticket's Progress from its board
// file (last move into Doing and latest auto-review round note) and the
// board's live session state. It is additive and never persists.
func (h *handlers) decorateTicketsWithProgress(
	ctx context.Context,
	b *db.Board,
	cols []db.Column,
	tickets []db.Ticket,
	sessions []db.Session,
	byTicket map[int64]*db.Session,
) {
	if len(tickets) == 0 || b == nil {
		return
	}
	if byTicket == nil {
		byTicket = make(map[int64]*db.Session, len(sessions))
		for i := range sessions {
			byTicket[sessions[i].TicketID] = &sessions[i]
		}
	}
	now := time.Now().UTC()
	doingCols := make(map[int64]bool, len(cols))
	for i := range cols {
		if isDoingColumnName(cols[i].Name) {
			doingCols[cols[i].ID] = true
		}
	}
	liveRounds := h.liveAutoReviewRounds()

	// Find active workers first: harness limits and model defaults are only
	// loaded when at least one ticket has a live worker.
	var active []*db.Session
	for i := range tickets {
		if sess := byTicket[tickets[i].ID]; sess != nil && h.sessionNotExited(sess) {
			active = append(active, sess)
		}
	}
	workers := h.buildWorkerProgress(ctx, b, active, now)

	root := filesync.Root(b)
	var st *columnSortState
	h.columnSortCache.mu.Lock()
	defer h.columnSortCache.mu.Unlock()
	if root != "" {
		if s, err := h.columnSortCache.stateLocked(root); err == nil {
			st = s
		}
	}
	// One backing array for every ticket's progress avoids a heap object per
	// ticket while keeping the JSON field optional.
	progs := make([]db.TicketProgress, len(tickets))
	for i := range tickets {
		t := &tickets[i]
		prog := &progs[i]
		var doingAt time.Time
		if st != nil {
			doingAt, prog.ReviewRound = h.columnSortCache.ticketProgressLocked(st, t.Slug)
		}
		if !doingAt.IsZero() && doingCols[t.ColumnID] {
			prog.DoingSince = doingAt.Unix()
		}
		if sess := byTicket[t.ID]; sess != nil {
			if round, ok := liveRounds[sess.ID]; ok {
				prog.ReviewRound = round
			}
		}
		prog.Worker = workers[t.ID]
		if prog.DoingSince != 0 || prog.ReviewRound != 0 || prog.Worker != nil {
			t.Progress = prog
		} else {
			t.Progress = nil
		}
	}
}

// buildWorkerProgress describes each non-exited worker session for the
// progress chip, loading harness limits and model defaults only when at least
// one ticket has a live worker.
func (h *handlers) buildWorkerProgress(
	ctx context.Context,
	b *db.Board,
	active []*db.Session,
	now time.Time,
) map[int64]*db.TicketWorkerProgress {
	if len(active) == 0 {
		return nil
	}
	var quotas map[string]usage.Limit
	if h.quotas.now != nil {
		if limits, err := h.usageLimits(ctx, false); err == nil {
			quotas = limits
		}
	}
	resolveHarness := sessionHarnessForBoard(b.RepoPath)
	projectPath := boardProjectPath(b)
	var modelConfig *kanbantoml.HarnessSection
	var modelConfigLoaded bool

	workers := make(map[int64]*db.TicketWorkerProgress, len(active))
	for _, sess := range active {
		status := h.sessionViewStatus(sess)
		info := h.sessionActivityInfo(sess)
		harnessID := ""
		if h.sessions != nil {
			if id, running := h.sessions.AgentHarness(sess.ID); running {
				harnessID = id
			}
		}
		if harnessID == "" {
			harnessID = resolveHarness(sess.Harness)
		}
		model := ""
		if harness.Get(harnessID).SupportsModel() {
			model = strings.TrimSpace(sess.Model)
			if model == "" {
				if !modelConfigLoaded {
					modelConfig = kanbantoml.LoadFrom(b.RepoPath, projectPath).Harness
					modelConfigLoaded = true
				}
				model = harness.WorkerModelFromConfig(modelConfig, harnessID)
			}
		}
		wp := &db.TicketWorkerProgress{
			SessionID:   sess.ID,
			Status:      status,
			Activity:    info.State,
			Harness:     harnessID,
			Model:       model,
			IdleSeconds: info.IdleSeconds,
		}
		if sess.StartedAt != nil {
			wp.StartedAt = *sess.StartedAt
		}
		if info.LastOutputAt != nil {
			wp.LastOutputAt = info.LastOutputAt.Unix()
		}
		if l, ok := quotas[harnessID]; ok && l.Until.After(now) {
			wp.LimitedUntil = l.Until.Unix()
		}
		workers[sess.TicketID] = wp
	}
	return workers
}

// publishTicketProgress re-decorates a ticket and publishes it as
// ticket_updated so clients see a new live review round or note-derived round
// without waiting for their next board-state fetch.
func (h *handlers) publishTicketProgress(ctx context.Context, ticketID int64) {
	if h.bus == nil || h.store == nil || ticketID <= 0 {
		return
	}
	t, err := h.store.GetTicket(ctx, ticketID)
	if err != nil || t == nil {
		return
	}
	h.decorateTicket(ctx, t)
	h.bus.Publish(t.BoardID, "ticket_updated", t)
}

// liveAutoReviewRounds snapshots the in-memory round counters keyed by
// session id.
func (h *handlers) liveAutoReviewRounds() map[int64]int {
	h.reviewMu.Lock()
	defer h.reviewMu.Unlock()
	if len(h.autoReviews) == 0 {
		return nil
	}
	out := make(map[int64]int, len(h.autoReviews))
	for sessionID, st := range h.autoReviews {
		if st != nil {
			out[sessionID] = st.round
		}
	}
	return out
}
