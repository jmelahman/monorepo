package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/kanbantoml"
	"github.com/jmelahman/kanban/internal/slug"
)

// Tickets

type createTicketReq struct {
	ColumnID int64    `json:"column_id,omitempty"`
	Column   string   `json:"column,omitempty"`
	Title    string   `json:"title"`
	Body     string   `json:"body"`
	Labels   []string `json:"labels,omitempty"`
	As       string   `json:"as,omitempty"`
}

func (h *handlers) createTicket(w http.ResponseWriter, r *http.Request) {
	bd, err := h.resolveBoardIdent(r.Context(), r.PathValue("id"))
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	req, err := decodeBody[createTicketReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	if req.Title == "" {
		h.httpError(w, errors.New("title required"), 400)
		return
	}
	actor := requestActor(r, req.As)
	var columnID int64
	if req.ColumnID == 0 && strings.TrimSpace(req.Column) == "" {
		columns, err := h.store.ListColumns(r.Context(), bd.ID)
		if err != nil {
			h.httpError(w, err, 500)
			return
		}
		bb := board.Board{}
		for _, c := range columns {
			bb.Columns = append(bb.Columns, c.Name)
		}
		if names := boardStaffNames(bd); len(names) > 0 {
			bb.Director = &board.Director{}
			for _, name := range names {
				bb.Director.Staff = append(bb.Director.Staff, board.StaffAgent{Name: name})
			}
		}
		want := bb.DefaultColumn(actor)
		for _, c := range columns {
			if c.Name == want {
				columnID = c.ID
				break
			}
		}
		if columnID == 0 {
			h.httpError(w, errors.New("board has no columns"), 400)
			return
		}
	} else {
		var err error
		columnID, err = h.resolveColumn(r.Context(), bd.ID, req.ColumnID, req.Column)
		if err != nil {
			h.httpError(w, err, 400)
			return
		}
	}
	t := &db.Ticket{
		BoardID:  bd.ID,
		ColumnID: columnID,
		Title:    req.Title,
		Slug:     slug.Make(req.Title, "x"),
		Body:     req.Body,
		Labels:   board.NormalizeLabels(req.Labels),
		Reporter: actor,
	}
	if err := h.store.CreateTicket(r.Context(), t); err != nil {
		h.httpError(w, err, 500)
		return
	}
	h.decorateTicket(r.Context(), t)
	h.bus.Publish(bd.ID, "ticket_created", t)
	h.hooks.Fire(&bd.ID, hooks.EventTicketCreated, map[string]string{
		"ticket_id": strconv.FormatInt(t.ID, 10),
		"board":     bd.Name,
	})
	writeJSON(w, 201, t)
}

// getTicket returns one ticket by id. Unlike the board-scoped listings it
// needs no board context, so callers holding only a ticket id (the CLI's
// `ticket info <id>`) can find the board it lives on.
func (h *handlers) getTicket(w http.ResponseWriter, r *http.Request) {
	t, err := h.store.GetTicket(r.Context(), pathID(r))
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	h.decorateTicket(r.Context(), t)
	writeJSON(w, 200, t)
}

type updateTicketReq struct {
	Title *string `json:"title"`
	Body  *string `json:"body"`
}

func (h *handlers) updateTicket(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	t, err := h.store.GetTicket(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	req, err := decodeBody[updateTicketReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	if req.Title != nil {
		title := strings.TrimSpace(*req.Title)
		if title == "" {
			h.httpError(w, errors.New("title cannot be empty"), 400)
			return
		}
		t.Title = title
	}
	if req.Body != nil {
		t.Body = *req.Body
	}
	if err := h.store.UpdateTicket(r.Context(), t); err != nil {
		h.httpError(w, err, 500)
		return
	}
	h.decorateTicket(r.Context(), t)
	h.bus.Publish(t.BoardID, "ticket_updated", t)
	writeJSON(w, 200, t)
}

// resolveBoardIdent looks up a board by numeric id first, then by slug. The
// numeric path stays the canonical form for back-compat; slug is a fallback
// so programmatic callers don't need to pre-resolve IDs.
func (h *handlers) resolveBoardIdent(ctx context.Context, ident string) (*db.Board, error) {
	if ident == "" {
		return nil, errors.New("board identifier required")
	}
	if id, err := strconv.ParseInt(ident, 10, 64); err == nil {
		if b, err := h.store.GetBoard(ctx, id); err == nil {
			return b, nil
		}
	}
	b, err := h.store.GetBoardBySlug(ctx, ident)
	if errors.Is(err, db.ErrNotFound) {
		return nil, fmt.Errorf("board %q is not known yet (no such board in the database)", ident)
	}
	return b, err
}

// resolveColumn picks a column for a new ticket. Precedence: numeric column_id
// > column (numeric string or case-insensitive name) > leftmost column.
func (h *handlers) resolveColumn(ctx context.Context, boardID int64, columnID int64, column string) (int64, error) {
	cols, err := h.store.ListColumns(ctx, boardID)
	if err != nil {
		return 0, err
	}
	if len(cols) == 0 {
		return 0, errors.New("board has no columns")
	}
	if columnID > 0 {
		for _, c := range cols {
			if c.ID == columnID {
				return c.ID, nil
			}
		}
		return 0, fmt.Errorf("column_id %d not found on this board", columnID)
	}
	if column != "" {
		if id, err := strconv.ParseInt(column, 10, 64); err == nil {
			for _, c := range cols {
				if c.ID == id {
					return c.ID, nil
				}
			}
		}
		for _, c := range cols {
			if strings.EqualFold(c.Name, column) {
				return c.ID, nil
			}
		}
		return 0, fmt.Errorf("column %q not found on this board", column)
	}
	return cols[0].ID, nil
}

type moveTicketReq struct {
	ColumnID int64 `json:"column_id"`
	Position int   `json:"position"`
}

func (h *handlers) moveTicket(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	req, err := decodeBody[moveTicketReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	before, err := h.store.GetTicket(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	if col, err := h.store.GetColumn(r.Context(), before.ColumnID); err == nil && board.IsUntriaged(col.Name) && req.ColumnID != before.ColumnID {
		if !h.mayMoveTicketFromUntriaged(r.Context(), before, requestActor(r, "")) {
			h.httpError(w, board.ErrUntriaged, http.StatusForbidden)
			return
		}
	}
	if err := h.store.MoveTicket(r.Context(), id, req.ColumnID, req.Position); err != nil {
		h.httpError(w, err, 500)
		return
	}
	t, _ := h.store.GetTicket(r.Context(), id)
	if t != nil {
		h.decorateTicket(r.Context(), t)
		h.bus.Publish(t.BoardID, "ticket_moved", t)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handlers) archiveTicket(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	unlock := h.store.LockTicketArchive(id)
	t, err := h.store.GetTicket(r.Context(), id)
	if err != nil {
		unlock()
		h.httpError(w, err, 404)
		return
	}
	h.stopSessionForTicket(r.Context(), id)
	if err := h.store.ArchiveTicket(r.Context(), id); err != nil {
		unlock()
		h.httpError(w, err, 500)
		return
	}
	unlock()
	// Cleanup re-checks that the ticket is still archived under the same lock,
	// so an unarchive that lands after the write keeps the session and worktree.
	h.cleanupArchivedSessionForTicket(r.Context(), id)
	h.publishTicketArchived(r.Context(), t)
	w.WriteHeader(http.StatusNoContent)
}

func (h *handlers) unarchiveTicket(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	unlock := h.store.LockTicketArchive(id)
	t, err := h.store.GetTicket(r.Context(), id)
	if err != nil {
		unlock()
		h.httpError(w, err, 404)
		return
	}
	if t.ArchivedAt == nil {
		unlock()
		h.httpError(w, errors.New("ticket is not archived"), 400)
		return
	}
	if err := h.store.UnarchiveTicket(r.Context(), id); err != nil {
		unlock()
		h.httpError(w, err, 500)
		return
	}
	unlock()
	updated, _ := h.store.GetTicket(r.Context(), id)
	if updated != nil {
		h.decorateTicket(r.Context(), updated)
		h.bus.Publish(updated.BoardID, "ticket_unarchived", updated)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handlers) listArchivedTickets(w http.ResponseWriter, r *http.Request) {
	boardID := pathID(r)
	tickets, err := h.store.ListArchivedTickets(r.Context(), boardID)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	h.decorateTickets(r.Context(), boardID, tickets)
	writeJSON(w, 200, tickets)
}

func (h *handlers) deleteTicket(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	t, err := h.store.GetTicket(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	if t.ArchivedAt == nil {
		h.httpError(w, errors.New("ticket must be archived before deletion"), 400)
		return
	}
	h.destroySessionForTicket(r.Context(), id)
	if err := h.store.DeleteTicket(r.Context(), id); err != nil {
		h.httpError(w, err, 500)
		return
	}
	h.decorateTicket(r.Context(), t)
	h.bus.Publish(t.BoardID, "ticket_deleted", t)
	w.WriteHeader(http.StatusNoContent)
}

// archiveColumnTickets archives every non-archived ticket in a column. Mirrors
// archiveTicket per-ticket: stops any running session, archives, then publishes
// a ticket_archived SSE + EventTicketArchived hook for each ticket affected.
func (h *handlers) archiveColumnTickets(w http.ResponseWriter, r *http.Request) {
	columnID := pathID(r)
	tickets, err := h.store.ListTicketsInColumn(r.Context(), columnID)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	ids := make([]int64, 0, len(tickets))
	for _, t := range tickets {
		ids = append(ids, t.ID)
	}
	err = h.store.WithTicketArchiveLocks(ids, func() error {
		for _, t := range tickets {
			h.stopSessionForTicket(r.Context(), t.ID)
		}
		_, err := h.store.ArchiveTicketsInColumn(r.Context(), columnID)
		return err
	})
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	for i := range tickets {
		h.cleanupArchivedSessionForTicket(r.Context(), tickets[i].ID)
	}
	for i := range tickets {
		h.publishTicketArchived(r.Context(), &tickets[i])
	}
	w.WriteHeader(http.StatusNoContent)
}

// deleteAllArchived permanently deletes every archived ticket on a board.
// Mirrors deleteTicket per-ticket: destroys any associated session, deletes
// the ticket, then publishes a ticket_deleted SSE for each.
func (h *handlers) deleteAllArchived(w http.ResponseWriter, r *http.Request) {
	boardID := pathID(r)
	tickets, err := h.store.ListArchivedTickets(r.Context(), boardID)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	for _, t := range tickets {
		h.destroySessionForTicket(r.Context(), t.ID)
	}
	if _, err := h.store.DeleteAllArchivedTickets(r.Context(), boardID); err != nil {
		h.httpError(w, err, 500)
		return
	}
	for i := range tickets {
		h.decorateTicket(r.Context(), &tickets[i])
		h.bus.Publish(boardID, "ticket_deleted", &tickets[i])
	}
	w.WriteHeader(http.StatusNoContent)
}

type strategyReq struct {
	Strategy string `json:"strategy"`
}

func (h *handlers) syncTicket(w http.ResponseWriter, r *http.Request) {
	h.ticketStrategyAction(w, r,
		[]string{"rebase", "merge"},
		func(string) string { return "rebase" },
		func(repo, strategy string) bool { return loadSyncConfig(repo).allows(strategy) },
		h.sessions.Sync,
		true,
	)
}

func (h *handlers) mergeTicket(w http.ResponseWriter, r *http.Request) {
	h.ticketStrategyAction(w, r,
		kanbantoml.MergeStrategies,
		func(repo string) string { return loadMergeConfig(repo).DefaultStrategy },
		func(repo, strategy string) bool { return loadMergeConfig(repo).allows(strategy) },
		h.sessions.Merge,
		false,
	)
}

// ticketStrategyAction is the shared body of syncTicket and mergeTicket: parse
// strategy, validate against the allowed set and the per-board config, ensure
// a session exists, run the action, optionally publish session_updated.
func (h *handlers) ticketStrategyAction(
	w http.ResponseWriter, r *http.Request,
	allowed []string, defaultFor func(repoPath string) string,
	isAllowed func(repoPath, strategy string) bool,
	action func(ctx context.Context, sessID int64, strategy string) error,
	publishOnSuccess bool,
) {
	id := pathID(r)
	req, err := decodeBody[strategyReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	// Resolve the board before validating: the per-board config decides which
	// of `allowed` the caller can actually pick, and an error that advertises
	// a strategy the next request will reject just costs a round trip.
	_, board, code, err := h.ticketBoard(r.Context(), id)
	if err != nil {
		h.httpError(w, err, code)
		return
	}
	enabled := make([]string, 0, len(allowed))
	for _, s := range allowed {
		if isAllowed(board.RepoPath, s) {
			enabled = append(enabled, s)
		}
	}
	if len(enabled) == 0 {
		h.httpError(w, errors.New("every strategy is disabled for this board"), 400)
		return
	}
	explicit := req.Strategy != ""
	if !explicit {
		req.Strategy = defaultFor(board.RepoPath)
		// A default the board disables is worth no more than no default at
		// all, and when there's exactly one way to do it there's nothing for
		// the caller to choose.
		if !slices.Contains(enabled, req.Strategy) && len(enabled) == 1 {
			req.Strategy = enabled[0]
		}
		if req.Strategy == "" {
			h.httpError(w, fmt.Errorf("strategy is required; enabled: %s", joinStrategies(enabled)), 400)
			return
		}
	}
	if !slices.Contains(enabled, req.Strategy) {
		// Three ways to be wrong, and the caller can only act on the right
		// one: their own typo, their own disabled pick, or a configured
		// default that the same config turns off.
		switch {
		case !explicit:
			h.httpError(w, fmt.Errorf("default strategy %s is disabled for this board; enabled: %s",
				req.Strategy, joinStrategies(enabled)), 400)
		case slices.Contains(allowed, req.Strategy):
			h.httpError(w, fmt.Errorf("strategy %s is disabled for this board; enabled: %s",
				req.Strategy, joinStrategies(enabled)), 400)
		default:
			h.httpError(w, fmt.Errorf("strategy must be %s", joinStrategies(enabled)), 400)
		}
		return
	}
	sess, err := h.store.GetSessionByTicket(r.Context(), id)
	if err != nil || sess == nil {
		h.httpError(w, errors.New("no session for ticket"), 404)
		return
	}
	if err := action(r.Context(), sess.ID, req.Strategy); err != nil {
		h.httpError(w, err, 409)
		return
	}
	if publishOnSuccess {
		h.publishSessionUpdated(r.Context(), sess.ID)
	}
	w.WriteHeader(http.StatusNoContent)
}

// joinStrategies renders an allowed-strategy slice as English ("a or b",
// "a, b, or c") for the strategy-validation error message.
func joinStrategies(s []string) string {
	switch len(s) {
	case 0:
		return ""
	case 1:
		return s[0]
	case 2:
		return s[0] + " or " + s[1]
	default:
		return strings.Join(s[:len(s)-1], ", ") + ", or " + s[len(s)-1]
	}
}

func (h *handlers) doneTicket(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	t, err := h.store.GetTicket(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	cols, err := h.store.ListColumns(r.Context(), t.BoardID)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	if len(cols) == 0 {
		h.httpError(w, errors.New("board has no columns"), 409)
		return
	}
	if cur, err := h.store.GetColumn(r.Context(), t.ColumnID); err == nil && board.IsUntriaged(cur.Name) && t.ColumnID != cols[len(cols)-1].ID {
		if !h.mayMoveTicketFromUntriaged(r.Context(), t, requestActor(r, "")) {
			h.httpError(w, board.ErrUntriaged, http.StatusForbidden)
			return
		}
	}
	doneCol := cols[len(cols)-1]
	if sess, err := h.store.GetSessionByTicket(r.Context(), id); err == nil && sess != nil {
		h.cancelDeferredFinishForStop(sess.ID)
		if err := h.sessions.Stop(r.Context(), sess.ID); err != nil {
			log.Printf("done: stop session %d: %v", sess.ID, err)
		}
	}
	maxPos, err := h.store.MaxTicketPosition(r.Context(), doneCol.ID)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	if err := h.store.MoveTicket(r.Context(), t.ID, doneCol.ID, maxPos+1); err != nil {
		h.httpError(w, err, 500)
		return
	}
	if updated, _ := h.store.GetTicket(r.Context(), id); updated != nil {
		h.decorateTicket(r.Context(), updated)
		h.bus.Publish(updated.BoardID, "ticket_moved", updated)
	}
	w.WriteHeader(http.StatusNoContent)
}

// publishTicketArchived emits the "ticket_archived" SSE and fires the
// EventTicketArchived hook in one go — the standard pair after any
// archive-ticket store mutation.
func (h *handlers) publishTicketArchived(ctx context.Context, t *db.Ticket) {
	h.decorateTicket(ctx, t)
	h.bus.Publish(t.BoardID, "ticket_archived", t)
	h.hooks.Fire(&t.BoardID, hooks.EventTicketArchived, map[string]string{
		"ticket_id": strconv.FormatInt(t.ID, 10),
	})
}
