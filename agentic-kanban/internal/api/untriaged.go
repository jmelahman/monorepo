package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
)

// ticketColumnName returns the board column name a ticket sits in.
func (h *handlers) ticketColumnName(ctx context.Context, ticketID int64) (string, error) {
	t, err := h.store.GetTicket(ctx, ticketID)
	if err != nil {
		return "", err
	}
	col, err := h.store.GetColumn(ctx, t.ColumnID)
	if err != nil {
		return "", err
	}
	return col.Name, nil
}

// requestAgentActor reports whether a request comes from an agent actor
// rather than the user. A worker session counts as its worker actor even
// when no actor header is set.
func requestAgentActor(r *http.Request) bool {
	actor := strings.TrimSpace(r.Header.Get(ActorHeader))
	if actor == "" && strings.TrimSpace(r.Header.Get(SessionIDHeader)) != "" {
		return true
	}
	return board.IsAgentActor(actor)
}

// refuseAgentRunOnUntriaged refuses an agent trying to start a worker on a
// ticket still in Untriaged; the user triages those tickets out first.
func (h *handlers) refuseAgentRunOnUntriaged(w http.ResponseWriter, r *http.Request, ticketID int64) bool {
	if !requestAgentActor(r) {
		return false
	}
	col, err := h.ticketColumnName(r.Context(), ticketID)
	if err == nil && board.IsUntriaged(col) {
		h.httpError(w, errUntriagedAgent, http.StatusForbidden)
		return true
	}
	return false
}

var errUntriagedAgent = errors.New("agents may not start workers on Untriaged tickets; the user moves them out first")

// mayMoveTicketFromUntriaged reports whether actor may move a ticket from
// Untriaged to another column. The user may; the director may when the
// ticket's question has been answered by the user; the server's own sync may.
func (h *handlers) mayMoveTicketFromUntriaged(ctx context.Context, t *db.Ticket, actor string) bool {
	b, err := h.store.GetBoard(ctx, t.BoardID)
	if err == nil {
		if root := filesync.Root(b); root != "" {
			if fs, err := board.Open(root); err == nil {
				if bb, err := fs.Board(); err == nil && !bb.IsAgentActorOn(actor) {
					return true
				}
			}
		}
	}
	if !board.IsAgentActor(actor) {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(actor), "kanban") {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(actor), "director") {
		if root := filesync.Root(b); root != "" {
			if fs, err := board.Open(root); err == nil {
				if ft, err := fs.Get(t.Slug); err == nil && ft.NeedsUser != nil && strings.TrimSpace(ft.NeedsUser.Answer) != "" {
					return true
				}
			}
		}
	}
	return false
}
