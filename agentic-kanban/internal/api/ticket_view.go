package api

import (
	"context"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/session"
)

// sessionNotExited reports whether a session's agent is still live: working,
// waiting for input or reviewing, or idle with its agent running. Stopped,
// errored and exited-agent sessions are not active.
func (h *handlers) sessionNotExited(sess *db.Session) bool {
	if sess == nil {
		return false
	}
	if sess.Status == db.SessionStatusStopped || sess.Status == db.SessionStatusError {
		return false
	}
	view := h.sessionViewStatus(sess)
	if view == db.SessionStatusReviewing {
		return true
	}
	if sess.Status == db.SessionStatusStarting {
		return true
	}
	if h.sessions == nil {
		return view == db.SessionStatusWorking || view == db.SessionStatusIdle || view == db.SessionStatusAwaitingPerm
	}
	info := h.sessionActivityInfo(sess)
	if info.AgentRunning || info.State == session.ActivityReviewing {
		return true
	}
	return false
}

// decorateTicket fills ActiveSessionID when the ticket has a session that
// hasn't exited.
func (h *handlers) decorateTicket(ctx context.Context, t *db.Ticket) {
	h.decorateTicketWithRounds(ctx, t, h.liveAutoReviewSnapshots())
}

// decorateTicketWithRounds decorates a ticket using a pre-snapshotted
// live-rounds map, so auto-review paths can publish while holding activityMu
// without re-entering reviewMu.
func (h *handlers) decorateTicketWithRounds(ctx context.Context, t *db.Ticket, liveReviews map[int64]autoReviewSnapshot) {
	if t == nil || h.store == nil {
		return
	}
	sess, err := h.store.GetSessionByTicket(ctx, t.ID)
	if err != nil || sess == nil || !h.sessionNotExited(sess) {
		t.ActiveSessionID = nil
	} else {
		id := sess.ID
		t.ActiveSessionID = &id
	}
	h.decorateTicketProgress(ctx, t, liveReviews)
}

func (h *handlers) decorateTickets(ctx context.Context, boardID int64, tickets []db.Ticket) {
	if h.store == nil || len(tickets) == 0 {
		return
	}
	sessions, err := h.store.ListSessionsByBoard(ctx, boardID)
	if err != nil {
		for i := range tickets {
			tickets[i].ActiveSessionID = nil
		}
		return
	}
	byTicket := h.decorateTicketsWithSessions(tickets, sessions)
	b, err := h.store.GetBoard(ctx, boardID)
	if err != nil {
		return
	}
	cols, err := h.store.ListColumns(ctx, boardID)
	if err != nil {
		return
	}
	h.decorateTicketsWithProgress(ctx, b, cols, tickets, sessions, byTicket, h.liveAutoReviewSnapshots())
}

// decorateTicketsWithSessions fills ActiveSessionID for a batch of tickets
// from sessions already loaded for their board, avoiding a per-ticket query.
// It returns the sessions indexed by ticket id for progress decoration.
func (h *handlers) decorateTicketsWithSessions(tickets []db.Ticket, sessions []db.Session) map[int64]*db.Session {
	byTicket := make(map[int64]*db.Session, len(sessions))
	for i := range sessions {
		byTicket[sessions[i].TicketID] = &sessions[i]
	}
	for i := range tickets {
		sess := byTicket[tickets[i].ID]
		if sess == nil || !h.sessionNotExited(sess) {
			tickets[i].ActiveSessionID = nil
			continue
		}
		id := sess.ID
		tickets[i].ActiveSessionID = &id
	}
	return byTicket
}

// fileTicketMeta looks up a file ticket's database row for its number and
// active session id without forcing a sync. They are returned separately from
// the file ticket so the id is only in the API response, never written back
// to the git-tracked .board/tickets file.
func (h *handlers) fileTicketMeta(ctx context.Context, boardID int64, slug string) (int64, *int64) {
	tickets, err := h.store.ListTickets(ctx, boardID)
	if err == nil {
		for i := range tickets {
			if tickets[i].Slug != slug {
				continue
			}
			h.decorateTicket(ctx, &tickets[i])
			return tickets[i].ID, tickets[i].ActiveSessionID
		}
	}
	if archived, err := h.store.ListArchivedTickets(ctx, boardID); err == nil {
		for i := range archived {
			if archived[i].Slug != slug {
				continue
			}
			h.decorateTicket(ctx, &archived[i])
			return archived[i].ID, archived[i].ActiveSessionID
		}
	}
	return 0, nil
}
