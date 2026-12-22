package api

import (
	"context"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/db"
)

type ticketTurnKey struct {
	boardID int64
	slug    string
}

func turnObservedModels(t db.WorkerTurn) []string {
	if len(t.ObservedModels) > 0 {
		out := make([]string, 0, len(t.ObservedModels))
		for _, m := range t.ObservedModels {
			if m = strings.TrimSpace(m); m != "" {
				out = append(out, m)
			}
		}
		return out
	}
	if m := strings.TrimSpace(t.ObservedModel); m != "" {
		return []string{m}
	}
	return nil
}

// turnInterval returns the turn's observed active interval. A running turn
// with no end yet extends to now so a window catches work that began before
// its start boundary; a turn with no start has no usable interval.
func turnInterval(t db.WorkerTurn, now time.Time) (start, end time.Time, ok bool) {
	if t.StartedAt != nil && *t.StartedAt > 0 {
		start = time.Unix(*t.StartedAt, 0).UTC()
	} else if t.FirstSeenAt > 0 {
		start = time.Unix(t.FirstSeenAt, 0).UTC()
	} else {
		return time.Time{}, time.Time{}, false
	}
	end = start
	if t.EndedAt != nil && *t.EndedAt > 0 {
		end = time.Unix(*t.EndedAt, 0).UTC()
	} else if t.Status == "running" && now.After(start) {
		end = now
	}
	if end.Before(start) {
		end = start
	}
	return start, end, true
}

// turnStartedAfter reports whether a turn's observed start is after at.
// Turns with no usable start are treated as part of the ticket's landed work
// rather than post-landing follow-up.
func turnStartedAfter(t db.WorkerTurn, at time.Time) bool {
	start, _, ok := turnInterval(t, at)
	return ok && start.After(at)
}

// doneTickets names the tickets done in [since, until], as Done events that
// only say which ticket.
func doneTickets(files []insightsFileBoard, since, until time.Time) []doneEvent {
	var out []doneEvent
	for _, fb := range files {
		for _, t := range fb.tickets {
			if _, _, ok := cycleSpan(t.History, since, until); ok {
				out = append(out, doneEvent{boardID: fb.id, slug: t.Slug})
			}
		}
	}
	return out
}

// insightsTurns loads, in one query, the worker turn evidence the Done breakdown
// reads: turns overlapping the window plus every turn of a Done ticket, whose
// older turns still attribute it.
func (h *handlers) insightsTurns(ctx context.Context, done []doneEvent, turnBoards []int64, since, now time.Time) ([]db.WorkerTurn, error) {
	if h.store == nil || len(turnBoards) == 0 {
		return nil, nil
	}
	tickets := make([]db.WorkerTurnTicket, 0, len(done))
	seen := make(map[ticketTurnKey]bool, len(done))
	add := func(boardID int64, slug string) {
		key := ticketTurnKey{boardID: boardID, slug: slug}
		if !seen[key] {
			seen[key] = true
			tickets = append(tickets, db.WorkerTurnTicket{BoardID: boardID, TicketSlug: slug})
		}
	}
	for _, d := range done {
		add(d.boardID, d.slug)
	}
	return h.store.ListWorkerTurnsInWindow(ctx, turnBoards, since.Unix(), now.Unix(), tickets)
}
