package filesync

import (
	"context"
	"log"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
)

// Estimates returns the estimates a ticket's file proves. A size only its
// labels or title state is one too, though not by whom or when.
func Estimates(t *board.Ticket) []db.Estimate {
	var out []db.Estimate
	for _, e := range t.Estimates() {
		out = append(out, db.Estimate{Difficulty: e.To, SetBy: e.Actor, SetAt: e.At, Reestimate: e.AfterDispatch})
	}
	if len(out) == 0 && t.Difficulty != "" {
		out = append(out, db.Estimate{Difficulty: t.Difficulty, Backfilled: true})
	}
	return out
}

// estimateEvents rebuilds a ticket's estimated events from the database, for a
// file being written anew. Estimates of unknown date have none: the ticket's
// title or labels still state them.
func estimateEvents(ctx context.Context, d *db.Store, ticketID int64) []board.Event {
	uid, err := d.GetTicketUID(ctx, ticketID)
	if err != nil || uid == "" {
		return nil
	}
	estimates, err := d.TicketEstimates(ctx, uid)
	if err != nil {
		log.Printf("filesync: ticket %d estimates: %v", ticketID, err)
		return nil
	}
	var out []board.Event
	last := ""
	for _, e := range estimates {
		if !e.SetAt.IsZero() {
			out = append(out, board.Event{At: e.SetAt, Actor: e.SetBy, Kind: board.EventEstimated, From: last, To: e.Difficulty})
		}
		last = e.Difficulty
	}
	return out
}
