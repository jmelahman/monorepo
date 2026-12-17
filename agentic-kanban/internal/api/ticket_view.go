package api

import (
	"context"

	"github.com/jmelahman/kanban/internal/board"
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
	if t == nil || h.store == nil {
		return
	}
	sess, err := h.store.GetSessionByTicket(ctx, t.ID)
	if err != nil || sess == nil || !h.sessionNotExited(sess) {
		t.ActiveSessionID = nil
		return
	}
	id := sess.ID
	t.ActiveSessionID = &id
}

func (h *handlers) decorateTickets(ctx context.Context, tickets []db.Ticket) {
	for i := range tickets {
		h.decorateTicket(ctx, &tickets[i])
	}
}

// fileTicketMeta looks up a file ticket's database row for its number and
// active session id without forcing a sync.
func (h *handlers) fileTicketMeta(ctx context.Context, boardID int64, slug string, ft *board.Ticket) *int64 {
	tickets, err := h.store.ListTickets(ctx, boardID)
	if err == nil {
		for i := range tickets {
			if tickets[i].Slug != slug {
				continue
			}
			if ft != nil {
				ft.ID = tickets[i].ID
			}
			h.decorateTicket(ctx, &tickets[i])
			return tickets[i].ActiveSessionID
		}
	}
	if ft != nil && ft.ID != 0 {
		t := db.Ticket{ID: ft.ID}
		h.decorateTicket(ctx, &t)
		return t.ActiveSessionID
	}
	return nil
}
