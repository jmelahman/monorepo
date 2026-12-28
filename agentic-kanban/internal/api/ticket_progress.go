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

type ticketFileProgress struct {
	doingAt     time.Time
	reviewRound int
	waiting     bool
	waitingAt   time.Time
}

// decorateTicketProgress fills t.Progress for a single ticket response, such
// as a ticket_updated or ticket_moved SSE payload, using the same derivation
// as the board state response.
func (h *handlers) decorateTicketProgress(ctx context.Context, t *db.Ticket, liveReviews map[int64]autoReviewSnapshot) {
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
	h.decorateTicketsWithProgress(ctx, b, cols, tickets, sessions, byTicket, liveReviews)
	t.Progress = tickets[0].Progress
}

// decorateTicketsWithProgress fills each ticket's Progress from its board
// file (last move into Doing and latest auto-review round note), the board's
// live session state and the ticket's column. It is additive and never
// persists.
func (h *handlers) decorateTicketsWithProgress(
	ctx context.Context,
	b *db.Board,
	cols []db.Column,
	tickets []db.Ticket,
	sessions []db.Session,
	byTicket map[int64]*db.Session,
	liveReviews map[int64]autoReviewSnapshot,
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
	doingCols := make(map[int64]bool, len(cols))
	reviewCols := make(map[int64]bool, len(cols))
	for i := range cols {
		if isDoingColumnName(cols[i].Name) {
			doingCols[cols[i].ID] = true
		}
		if isReviewColumnName(cols[i].Name) {
			reviewCols[cols[i].ID] = true
		}
	}

	// Find active workers first: harness limits and model defaults are only
	// loaded when at least one ticket has a live worker.
	var active []*db.Session
	hasReview := false
	for i := range tickets {
		if reviewCols[tickets[i].ColumnID] {
			hasReview = true
		}
		if sess := byTicket[tickets[i].ID]; sess != nil && h.sessionNotExited(sess) {
			active = append(active, sess)
		}
	}
	workers := h.buildWorkerProgress(ctx, b, active, time.Now().UTC())

	root := filesync.Root(b)
	var (
		need         []string
		fileProgress []ticketFileProgress
	)
	fileProgress = make([]ticketFileProgress, len(tickets))
	if root != "" {
		h.columnSortCache.mu.Lock()
		if st, err := h.columnSortCache.stateLocked(root); err == nil {
			need = append(need, st.board.Limits().ReviewRequiredFor...)
			for i := range tickets {
				fileProgress[i].doingAt, fileProgress[i].reviewRound, fileProgress[i].waiting, fileProgress[i].waitingAt =
					h.columnSortCache.ticketProgressLocked(st, tickets[i].Slug)
			}
		}
		h.columnSortCache.mu.Unlock()
	}
	// Landing refusal for guarded harnesses is only computed for Review
	// tickets when a harness is guarded, keeping the hot /state path free of
	// extra git lookups for ordinary boards. Do it outside columnSortCache.mu:
	// sessionBranchHead runs git and landingBlockedReason opens board files,
	// which must not block card sorting or progress decoration for other
	// boards.
	var blockedFor map[int64]string
	if hasReview && len(need) > 0 {
		for i := range tickets {
			t := &tickets[i]
			if !reviewCols[t.ColumnID] {
				continue
			}
			sess := byTicket[t.ID]
			if sess == nil {
				continue
			}
			if reason := h.landingBlockedReason(ctx, b, t.Slug, sess, need); reason != "" {
				if blockedFor == nil {
					blockedFor = map[int64]string{}
				}
				blockedFor[t.ID] = reason
			}
		}
	}

	// One backing array for every ticket's progress avoids a heap object per
	// ticket while keeping the JSON field optional. The same holds for wait
	// states, which point into another slice.
	progs := make([]db.TicketProgress, len(tickets))
	waits := make([]db.TicketWait, len(tickets))
	for i := range tickets {
		t := &tickets[i]
		prog := &progs[i]
		fp := fileProgress[i]
		prog.ReviewRound = fp.reviewRound
		inDoing := doingCols[t.ColumnID]
		inReview := reviewCols[t.ColumnID]
		if !fp.doingAt.IsZero() && inDoing {
			prog.DoingSince = fp.doingAt.Unix()
		}
		var review *autoReviewSnapshot
		if sess := byTicket[t.ID]; sess != nil {
			if snap, ok := liveReviews[sess.ID]; ok {
				prog.ReviewRound = snap.Round
				s := snap
				review = &s
			}
		}
		prog.Worker = workers[t.ID]
		if deriveTicketWait(inDoing, inReview, fp.doingAt, fp.waiting, fp.waitingAt, prog.ReviewRound, review, prog.Worker, blockedFor[t.ID], &waits[i]) {
			prog.Wait = &waits[i]
		}
		if prog.DoingSince != 0 || prog.ReviewRound != 0 || prog.Worker != nil || prog.Wait != nil {
			t.Progress = prog
		} else {
			t.Progress = nil
		}
	}
}

// deriveTicketWait picks the single phrase describing what a Doing or Review
// ticket is waiting on, in priority order: an open user question, a running
// auto-review, a worker addressing review findings, a live worker state, then
// Review's landing block or director handoff, and finally an unattended Doing
// ticket.
func deriveTicketWait(
	inDoing, inReview bool,
	doingAt time.Time,
	waiting bool,
	waitingAt time.Time,
	reviewRound int,
	review *autoReviewSnapshot,
	worker *db.TicketWorkerProgress,
	landingReason string,
	out *db.TicketWait,
) bool {
	if !inDoing && !inReview {
		return false
	}
	if waiting {
		*out = db.TicketWait{Kind: "waiting-input"}
		if !waitingAt.IsZero() {
			out.Since = waitingAt.Unix()
		}
		return true
	}
	if review != nil && review.Active {
		*out = db.TicketWait{Kind: "auto-review", Round: review.Round}
		return true
	}
	if review != nil && review.AwaitingFix {
		*out = db.TicketWait{Kind: "worker-fixing"}
		return true
	}
	if worker != nil {
		activity := strings.TrimSpace(worker.Activity)
		status := strings.TrimSpace(worker.Status)
		if worker.LimitedUntil > 0 {
			*out = db.TicketWait{Kind: "limited", Until: worker.LimitedUntil}
			return true
		}
		if activity == "waiting-for-input" {
			*out = db.TicketWait{Kind: "waiting-input"}
			return true
		}
		if activity == "prompt-blocked" || status == db.SessionStatusAwaitingPerm {
			*out = db.TicketWait{Kind: "waiting-permission"}
			return true
		}
		if (status == db.SessionStatusReviewing || activity == "reviewing") && reviewRound > 0 {
			*out = db.TicketWait{Kind: "auto-review", Round: reviewRound}
			return true
		}
		if activity == "working" || status == db.SessionStatusWorking || status == db.SessionStatusStarting {
			w := db.TicketWait{Kind: "worker-running", Since: worker.StartedAt}
			if w.Since == 0 && inDoing && !doingAt.IsZero() {
				w.Since = doingAt.Unix()
			}
			*out = w
			return true
		}
	}
	if inReview {
		if landingReason != "" {
			*out = db.TicketWait{Kind: "landing-blocked", Reason: landingReason}
			return true
		}
		*out = db.TicketWait{Kind: "waiting-director"}
		return true
	}
	if worker != nil {
		*out = db.TicketWait{Kind: "worker-idle"}
		return true
	}
	*out = db.TicketWait{Kind: "stale"}
	return true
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
	// Share the poll's one merged config load between the fallback-harness
	// resolution and worker-model resolution.
	projectPath := boardProjectPath(b)
	var config kanbantoml.File
	var configLoaded bool
	loadConfig := func() kanbantoml.File {
		if !configLoaded {
			config = kanbantoml.LoadFrom(b.RepoPath, projectPath)
			configLoaded = true
		}
		return config
	}
	resolveHarness := sessionHarnessForBoard(b.RepoPath, projectPath, loadConfig)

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
				model = harness.WorkerModelFromConfig(loadConfig().Harness, harnessID)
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
		limit := quotas[harnessID]
		if harnessID == "agy" {
			quotaModel := model
			if h.sessions != nil {
				if launched, running := h.sessions.AgentModel(sess.ID); running {
					quotaModel = launched
				}
			}
			limit = limit.ForModel(quotaModel)
		}
		if limit.Until.After(now) {
			wp.LimitedUntil = limit.Until.Unix()
		}
		workers[sess.TicketID] = wp
	}
	return workers
}

// publishTicketProgress re-decorates a ticket and publishes it as
// ticket_updated so clients see a new live review round or note-derived round
// without waiting for their next board-state fetch. It must not be called
// while holding reviewMu; callers that already hold it pass a snapshot to
// publishTicketProgressWithRounds instead.
func (h *handlers) publishTicketProgress(ctx context.Context, ticketID int64) {
	h.publishTicketProgressWithRounds(ctx, ticketID, h.liveAutoReviewSnapshots())
}

// ticketProgressUpdate is a deferred ticket_updated publication captured
// while activityMu is held. Callers publish it after releasing activityMu so
// decoration can read live session/review state without lock re-entry.
type ticketProgressUpdate struct {
	ticketID    int64
	liveReviews map[int64]autoReviewSnapshot
	hasSnapshot bool
}

func (h *handlers) publishTicketProgressUpdate(ctx context.Context, u ticketProgressUpdate) {
	if u.ticketID <= 0 {
		return
	}
	if u.hasSnapshot {
		h.publishTicketProgressWithRounds(ctx, u.ticketID, u.liveReviews)
		return
	}
	h.publishTicketProgress(ctx, u.ticketID)
}

func (h *handlers) publishTicketProgressWithRounds(ctx context.Context, ticketID int64, liveReviews map[int64]autoReviewSnapshot) {
	if h.bus == nil || h.store == nil || ticketID <= 0 {
		return
	}
	t, err := h.store.GetTicket(ctx, ticketID)
	if err != nil || t == nil {
		return
	}
	h.decorateTicketWithRounds(ctx, t, liveReviews)
	h.bus.Publish(t.BoardID, "ticket_updated", t)
}

// autoReviewSnapshot is the in-memory auto-review state needed by progress
// decoration, copied while reviewMu is held so decoration never re-enters it.
type autoReviewSnapshot struct {
	Round       int
	Active      bool
	AwaitingFix bool
}

// liveAutoReviewSnapshots snapshots the in-memory auto-review state keyed by
// session id. Callers already holding reviewMu use
// liveAutoReviewSnapshotsLocked so progress decoration never re-enters the
// lock.
// See REGRESSIONS.md: "Ticket progress is derived, not stored, and must ride every ticket response".
func (h *handlers) liveAutoReviewSnapshots() map[int64]autoReviewSnapshot {
	h.reviewMu.Lock()
	defer h.reviewMu.Unlock()
	return h.liveAutoReviewSnapshotsLocked()
}

func (h *handlers) liveAutoReviewSnapshotsLocked() map[int64]autoReviewSnapshot {
	if len(h.autoReviews) == 0 {
		return nil
	}
	out := make(map[int64]autoReviewSnapshot, len(h.autoReviews))
	for sessionID, st := range h.autoReviews {
		if st == nil {
			continue
		}
		out[sessionID] = autoReviewSnapshot{
			Round:       st.round,
			Active:      st.active != nil,
			AwaitingFix: st.awaitingFix,
		}
	}
	return out
}
