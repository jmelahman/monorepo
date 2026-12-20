package director

import (
	"context"
	"strings"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
)

// QueueSource is the column a board's work queue is read from.
type QueueSource struct {
	// ColumnID is the queue column's id, or 0 when the board has none.
	ColumnID int64
	// Name is the queue column's name as the board spells it.
	Name string
	// Legacy is true for a board that still has a Ready column: every
	// ticket in Ready is queued, and open questions aren't consulted.
	Legacy bool
}

// QueueColumn picks the column a board's queue comes from. A board that
// still has a Ready column keeps queueing from it. Otherwise the queue is
// the top of Backlog (or, without one, the first column other than
// Untriaged), minus tickets waiting on the user's answer.
func QueueColumn(cols []db.Column) QueueSource {
	var ready, backlog, first *db.Column
	for i := range cols {
		c := &cols[i]
		switch strings.ToLower(strings.TrimSpace(c.Name)) {
		case "ready":
			if ready == nil || c.Position < ready.Position {
				ready = c
			}
		case "backlog":
			if backlog == nil || c.Position < backlog.Position {
				backlog = c
			}
		case "untriaged":
		default:
			if first == nil || c.Position < first.Position {
				first = c
			}
		}
	}
	if ready != nil {
		return QueueSource{ColumnID: ready.ID, Name: ready.Name, Legacy: true}
	}
	if backlog == nil {
		backlog = first
	}
	if backlog == nil {
		return QueueSource{}
	}
	return QueueSource{ColumnID: backlog.ID, Name: backlog.Name}
}

// CountQueuedTickets counts unarchived tickets in the queue column, skipping
// unanswered questions outside a legacy Ready column. The queue status and
// check-in only need the count; don't copy and sort full ticket rows.
func CountQueuedTickets(src QueueSource, tickets []db.Ticket, waiting func(slug string) bool) int {
	if src.ColumnID == 0 {
		return 0
	}
	count := 0
	for i := range tickets {
		t := &tickets[i]
		if t.ColumnID != src.ColumnID || t.ArchivedAt != nil {
			continue
		}
		if !src.Legacy && waiting != nil && waiting(t.Slug) {
			continue
		}
		count++
	}
	return count
}

// WaitingOnUser returns a check for whether a ticket of the board holds an
// unanswered question (kanban files ask), read from its .board/ file. A
// board without files has no questions. Ticket files are read on demand,
// so only the tickets asked about are opened.
func WaitingOnUser(ctx context.Context, store *db.Store, boardID int64) func(slug string) bool {
	none := func(string) bool { return false }
	if store == nil {
		return none
	}
	b, err := store.GetBoard(ctx, boardID)
	if err != nil || b == nil {
		return none
	}
	root := filesync.Root(b)
	if root == "" {
		return none
	}
	fs, err := board.Open(root)
	if err != nil {
		return none
	}
	return func(slug string) bool {
		if slug == "" {
			return false
		}
		t, err := fs.Get(slug)
		return err == nil && t.NeedsUser != nil && strings.TrimSpace(t.NeedsUser.Answer) == ""
	}
}
