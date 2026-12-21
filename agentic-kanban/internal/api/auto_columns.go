package api

import (
	"context"
	"log"
	"strings"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/git"
	"github.com/jmelahman/kanban/internal/session"
)

// Tickets move between columns on their own as their workers run, unless the
// board's board.json sets "auto_columns": false:
//
//   - into Doing when a worker starts on a ticket that sits left of it
//     (Backlog, Ready, ...): its session is started or restarted, or its
//     agent reports it is working;
//   - into Doing from any column short of Done when work is handed to a
//     worker with POST /api/boards/{id}/run, so a ticket sent back from
//     Review goes back to Doing;
//   - on to Review when a worker in Doing finishes its turn (or its session
//     is stopped) and its branch has commits ahead of the base branch.
//
// Done tickets and archived tickets never move. The moves are made as the
// server (filesync.Actor), in the ticket's file as well as the database, like
// landing a ticket.

// How a worker event moves a ticket toward Doing.
type doingMove int

const (
	// doingFromEarlier moves only a ticket left of Doing.
	doingFromEarlier doingMove = iota
	// doingFromAnyOpen also moves a ticket right of Doing but short of
	// Done, such as one in Review.
	doingFromAnyOpen
)

// columnRoles finds the board's Doing, Review and Done columns by name, the
// way a person reads them: Doing is "Doing" or else "In Progress", Review is
// "Review" or else "In Review", Done is "Done" or else the last column. Each
// is an index into names, or -1 when the board has none.
func columnRoles(names []string) (doing, review, done int) {
	find := func(want ...string) int {
		for _, w := range want {
			for i, n := range names {
				if strings.EqualFold(strings.TrimSpace(n), w) {
					return i
				}
			}
		}
		return -1
	}
	doing = find("Doing", "In Progress")
	review = find("Review", "In Review")
	done = find("Done")
	if done < 0 {
		done = len(names) - 1
	}
	return doing, review, done
}

// autoColumnsTarget loads what an automatic move needs: the ticket's board,
// its columns, and its file store when the board keeps .board/ files. ok is
// false when the ticket can't move: it is archived, or the board turned
// auto_columns off.
func (h *handlers) autoColumnsTarget(ctx context.Context, ticketID int64) (t *db.Ticket, b *db.Board, cols []db.Column, fs *board.Store, ok bool) {
	t, err := h.store.GetTicket(ctx, ticketID)
	if err != nil || t.ArchivedAt != nil {
		return nil, nil, nil, nil, false
	}
	if b, err = h.store.GetBoard(ctx, t.BoardID); err != nil {
		return nil, nil, nil, nil, false
	}
	if root := filesync.Root(b); root != "" {
		if s, err := board.Open(root); err == nil {
			fb, err := s.Board()
			if err == nil && !fb.AutoColumnsEnabled() {
				return nil, nil, nil, nil, false
			}
			if err == nil {
				fs = s
			}
		}
	}
	if cols, err = h.store.ListColumns(ctx, b.ID); err != nil || len(cols) == 0 {
		return nil, nil, nil, nil, false
	}
	return t, b, cols, fs, true
}

// autoMoveToDoing moves a ticket whose worker started into the board's Doing
// column, as how allows. It is best-effort: a failure is logged.
func (h *handlers) autoMoveToDoing(ctx context.Context, ticketID int64, how doingMove) {
	t, b, cols, fs, ok := h.autoColumnsTarget(ctx, ticketID)
	if !ok {
		return
	}
	names, cur := columnNames(cols, t.ColumnID)
	doing, review, done := columnRoles(names)
	if doing < 0 || cur < 0 || cur == doing || cur == done {
		return
	}
	// Untriaged tickets leave only when the user (or the director on an
	// answered question) moves them; starting a worker doesn't triage them.
	if board.IsUntriaged(names[cur]) {
		return
	}
	switch how {
	case doingFromAnyOpen:
		// A run brings the ticket back to Doing from any open column.
	case doingFromEarlier:
		if cur > doing || cur == review {
			return
		}
	}
	h.autoMove(ctx, b, t, cols[doing], fs)
}

// autoMoveToReview moves the ticket of a worker that has finished from Doing
// on to Review, when its branch has commits ahead of the base branch.
func (h *handlers) autoMoveToReview(ctx context.Context, sess *db.Session) {
	t, b, cols, fs, ok := h.autoColumnsTarget(ctx, sess.TicketID)
	if !ok {
		return
	}
	names, cur := columnNames(cols, t.ColumnID)
	doing, review, _ := columnRoles(names)
	if doing < 0 || review < 0 || cur != doing {
		return
	}
	if !h.branchHasWork(b, sess) {
		return
	}
	h.autoMove(ctx, b, t, cols[review], fs)
}

// branchHasWork reports whether the session's branch has commits its board's
// base branch doesn't.
func (h *handlers) branchHasWork(b *db.Board, sess *db.Session) bool {
	paths := session.ResolvePaths(b, nil)
	if !paths.HasRepo || sess.BranchName == "" {
		return false
	}
	base := strings.TrimSpace(b.BaseBranch)
	if base == "" {
		base, _ = git.DefaultBranch(paths.RepoPath)
	}
	if base == "" {
		return false
	}
	n, err := git.CommitsAhead(paths.RepoPath, sess.BranchName, base)
	if err != nil {
		return false
	}
	return n > 0
}

// columnNames returns the columns' names and the index of the column with id
// colID, or -1.
func columnNames(cols []db.Column, colID int64) ([]string, int) {
	names := make([]string, len(cols))
	cur := -1
	for i, c := range cols {
		names[i] = c.Name
		if c.ID == colID {
			cur = i
		}
	}
	return names, cur
}

// autoMove moves a ticket to the bottom of col, in its file (recording the
// move in its history as the server) and in the database.
func (h *handlers) autoMove(ctx context.Context, b *db.Board, t *db.Ticket, col db.Column, fs *board.Store) {
	if fs != nil {
		if _, err := fs.Move(t.Slug, col.Name, "", filesync.Actor); err != nil {
			// The file may lag the database; the syncer carries the
			// database's move to it instead, still as the server.
			log.Printf("auto columns: move file ticket %s to %s: %v", t.Slug, col.Name, err)
		}
	}
	maxPos, err := h.store.MaxTicketPosition(ctx, col.ID)
	if err != nil {
		log.Printf("auto columns: move ticket %d to %s: %v", t.ID, col.Name, err)
		return
	}
	if err := h.store.MoveTicket(ctx, t.ID, col.ID, maxPos+1); err != nil {
		log.Printf("auto columns: move ticket %d to %s: %v", t.ID, col.Name, err)
		return
	}
	if moved, _ := h.store.GetTicket(ctx, t.ID); moved != nil {
		h.decorateTicket(ctx, moved)
		h.bus.Publish(b.ID, "ticket_moved", moved)
	}
	if h.kick != nil {
		h.kick(b.ID)
	}
}

// wasWorking reports whether a session in status was in the middle of a turn:
// working, or stopped at a permission prompt partway through one.
func wasWorking(status string) bool {
	return status == db.SessionStatusWorking || status == db.SessionStatusAwaitingPerm
}
