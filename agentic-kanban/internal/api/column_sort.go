package api

import (
	"slices"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
)

// sortTicketsForBoard applies board.json's presentation-only column_sort to
// the API's ticket list. A newest-first column is ordered by each ticket's
// last move into that column, newest first; tickets with no such move event
// keep their rank order after the event-sorted group. Ranks in the ticket
// files are never changed.
func (h *handlers) sortTicketsForBoard(b *db.Board, cols []db.Column, tickets []db.Ticket) {
	root := filesync.Root(b)
	if root == "" || len(tickets) < 2 {
		return
	}
	fs, err := board.Open(root)
	if err != nil {
		return
	}
	fb, err := fs.Board()
	if err != nil || len(fb.ColumnSort) == 0 {
		return
	}
	colName := make(map[int64]string, len(cols))
	sortCols := map[int64]bool{}
	for i := range cols {
		colName[cols[i].ID] = cols[i].Name
		if fb.NewestFirst(cols[i].Name) {
			sortCols[cols[i].ID] = true
		}
	}
	if len(sortCols) == 0 {
		return
	}
	fileTickets, _, err := fs.List(true)
	if err != nil {
		return
	}
	bySlug := make(map[string]board.Ticket, len(fileTickets))
	for _, t := range fileTickets {
		bySlug[t.Slug] = t
	}

	// Gather each configured column's tickets by their original positions so
	// sorting one column never moves it relative to another.
	indices := map[int64][]int{}
	values := map[int64][]db.Ticket{}
	for i, t := range tickets {
		if sortCols[t.ColumnID] {
			indices[t.ColumnID] = append(indices[t.ColumnID], i)
			values[t.ColumnID] = append(values[t.ColumnID], t)
		}
	}
	for colID, vals := range values {
		name := colName[colID]
		positions := make([]int, len(vals))
		lastMove := make(map[string]time.Time, len(vals))
		hasMove := make(map[string]bool, len(vals))
		for i, t := range vals {
			positions[i] = t.Position
			if ft, ok := bySlug[t.Slug]; ok {
				lastMove[t.Slug], hasMove[t.Slug] = lastMoveTo(ft, name)
			}
		}
		slices.Sort(positions)
		slices.SortStableFunc(vals, func(a, b db.Ticket) int {
			ah, bh := hasMove[a.Slug], hasMove[b.Slug]
			if ah != bh {
				if ah {
					return -1
				}
				return 1
			}
			if !ah {
				return 0
			}
			at, bt := lastMove[a.Slug], lastMove[b.Slug]
			switch {
			case at.After(bt):
				return -1
			case at.Before(bt):
				return 1
			}
			return 0
		})
		// Clients sort tickets by position, so give the response-only tickets
		// the column's positions in the sorted order. The database rows and
		// ticket files keep their real ranks.
		for i, idx := range indices[colID] {
			t := vals[i]
			t.Position = positions[i]
			tickets[idx] = t
		}
	}
}

// lastMoveTo returns the time of the ticket's last moved event into column,
// and whether it has one.
func lastMoveTo(t board.Ticket, column string) (time.Time, bool) {
	var last time.Time
	found := false
	for _, ev := range t.History {
		if ev.Kind != board.EventMoved || !strings.EqualFold(ev.To, column) {
			continue
		}
		if !found || ev.At.After(last) {
			last, found = ev.At, true
		}
	}
	return last, found
}
