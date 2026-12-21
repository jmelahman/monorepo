package api

import (
	"slices"
	"time"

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
	h.columnSortCache.mu.Lock()
	defer h.columnSortCache.mu.Unlock()
	st, err := h.columnSortCache.stateLocked(root)
	if err != nil {
		return
	}
	sortCols := sortableColumns(&st.board, cols)
	if len(sortCols) == 0 {
		return
	}

	// Gather each sorted column's tickets by their original positions so
	// sorting one column never moves it relative to another.
	indices := map[int64][]int{}
	values := map[int64][]db.Ticket{}
	for i, t := range tickets {
		if _, ok := sortCols[t.ColumnID]; ok {
			indices[t.ColumnID] = append(indices[t.ColumnID], i)
			values[t.ColumnID] = append(values[t.ColumnID], t)
		}
	}
	for colID, vals := range values {
		name := sortCols[colID]
		positions := make([]int, len(vals))
		lastMove := make(map[string]time.Time, len(vals))
		hasMove := make(map[string]bool, len(vals))
		for i, t := range vals {
			positions[i] = t.Position
			if moves := h.columnSortCache.lastMovesLocked(st, t.Slug); moves != nil {
				if at, ok := moves[name]; ok {
					lastMove[t.Slug], hasMove[t.Slug] = at, true
				}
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
