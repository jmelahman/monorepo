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

// boardFilesConfig loads the board's .board/ config and store when it keeps
// files. Both are nil for a database-only board or an unreadable mirror.
func (h *handlers) boardFilesConfig(ctx context.Context, boardID int64) (*board.Board, *board.Store) {
	b, err := h.store.GetBoard(ctx, boardID)
	if err != nil {
		return nil, nil
	}
	root := filesync.Root(b)
	if root == "" {
		return nil, nil
	}
	fs, err := board.Open(root)
	if err != nil {
		return nil, nil
	}
	fb, err := fs.Board()
	if err != nil {
		return nil, nil
	}
	return &fb, fs
}

// requestAgentActor reports whether a request comes from an agent actor
// rather than the user. A worker session counts as its worker actor even
// when no actor header is set. Configured staff names are recognized when
// the board's files are available.
func requestAgentActor(r *http.Request, fb *board.Board) bool {
	if strings.TrimSpace(r.Header.Get(SessionIDHeader)) != "" {
		return true
	}
	actor := strings.TrimSpace(r.Header.Get(ActorHeader))
	if actor == "" {
		return false
	}
	if fb != nil {
		return fb.IsAgentActorOn(actor)
	}
	return board.IsAgentActor(actor)
}

// refuseAgentRunOnUntriaged refuses an agent trying to start a worker on a
// ticket still in Untriaged; the user triages those tickets out first.
func (h *handlers) refuseAgentRunOnUntriaged(w http.ResponseWriter, r *http.Request, ticketID int64) bool {
	t, err := h.store.GetTicket(r.Context(), ticketID)
	if err != nil {
		return false
	}
	col, err := h.store.GetColumn(r.Context(), t.ColumnID)
	if err != nil || !board.IsUntriaged(col.Name) {
		return false
	}
	fb, _ := h.boardFilesConfig(r.Context(), t.BoardID)
	if !requestAgentActor(r, fb) {
		return false
	}
	h.httpError(w, errUntriagedAgent, http.StatusForbidden)
	return true
}

var errUntriagedAgent = errors.New("agents may not start workers on Untriaged tickets; the user moves them out first")

// mayMoveTicketFromUntriaged reports whether actor may move a ticket from
// Untriaged to another column. The user may; the director may when the
// ticket's question has been answered by the user; the server's own sync may.
func (h *handlers) mayMoveTicketFromUntriaged(ctx context.Context, t *db.Ticket, actor string) bool {
	if t == nil {
		return false
	}
	fb, fs := h.boardFilesConfig(ctx, t.BoardID)
	isAgent := board.IsAgentActor(actor)
	if fb != nil {
		isAgent = fb.IsAgentActorOn(actor)
	}
	if !isAgent {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(actor), "kanban") {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(actor), "director") && fb != nil && fs != nil {
		if ft, err := fs.Get(t.Slug); err == nil && fb.AnsweredByUser(&ft) {
			return true
		}
	}
	return false
}
