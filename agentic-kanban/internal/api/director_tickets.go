package api

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
)

var numeric = regexp.MustCompile(`^[0-9]+$`)

// findTicket finds a board's ticket by slug or database id. A ticket file
// written moments ago may not be in the database yet, so a miss syncs the
// board's files and looks once more.
func (h *handlers) findTicket(ctx context.Context, boardID int64, ref string) (*db.Ticket, error) {
	t, err := h.lookupTicket(ctx, boardID, ref)
	if err != nil && errors.Is(err, errNoTicket) && h.sync != nil {
		if serr := h.sync(ctx, boardID); serr != nil {
			return nil, errors.Join(err, serr)
		}
		return h.lookupTicket(ctx, boardID, ref)
	}
	return t, err
}

var errNoTicket = errors.New("ticket not known")

func (h *handlers) lookupTicket(ctx context.Context, boardID int64, ref string) (*db.Ticket, error) {
	if numeric.MatchString(ref) {
		id, _ := strconv.ParseInt(ref, 10, 64)
		if t, err := h.store.GetTicket(ctx, id); err == nil && t.BoardID == boardID {
			return t, nil
		}
	}
	tickets, err := h.store.ListTickets(ctx, boardID)
	if err != nil {
		return nil, err
	}
	for i := range tickets {
		if tickets[i].Slug == ref {
			return &tickets[i], nil
		}
	}
	return nil, fmt.Errorf("%w yet: %q on board %d (not in the database or the board's .board/tickets files)", errNoTicket, ref, boardID)
}

func ticketTaskCategory(labels []string) string { return board.TicketCategory(labels) }
