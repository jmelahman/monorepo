package filesync

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
)

// state is what the database and the files share about a ticket.
type state struct {
	Title, Body, Column string
	Archived            bool
	Labels              string // unit-separator-joined labels, comparable
	Reporter            string
}

func joinLabels(labels []string) string {
	return strings.Join(labels, "\x1f")
}

func splitLabels(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\x1f")
}

type side struct {
	states  map[string]state
	order   map[string][]string
	tickets map[string]db.Ticket // the database side only
	ranks   map[string]float64   // the files side only
}

func (s *Syncer) dbState(ctx context.Context, boardID int64) (*side, error) {
	cols, err := s.db.ListColumns(ctx, boardID)
	if err != nil {
		return nil, err
	}
	colName := map[int64]string{}
	for _, c := range cols {
		colName[c.ID] = c.Name
	}
	active, err := s.db.ListTickets(ctx, boardID)
	if err != nil {
		return nil, err
	}
	archived, err := s.db.ListArchivedTickets(ctx, boardID)
	if err != nil {
		return nil, err
	}
	d := &side{states: map[string]state{}, order: map[string][]string{}, tickets: map[string]db.Ticket{}}
	// ListTickets is ordered by column then position.
	for _, t := range active {
		d.states[t.Slug] = state{Title: t.Title, Body: t.Body, Column: colName[t.ColumnID], Labels: joinLabels(t.Labels), Reporter: t.Reporter}
		d.order[colName[t.ColumnID]] = append(d.order[colName[t.ColumnID]], t.Slug)
		d.tickets[t.Slug] = t
	}
	for _, t := range archived {
		d.states[t.Slug] = state{Title: t.Title, Body: t.Body, Column: colName[t.ColumnID], Archived: true, Labels: joinLabels(t.Labels), Reporter: t.Reporter}
		d.tickets[t.Slug] = t
	}
	return d, nil
}

func fileState(fs *board.Store) (*side, map[string]bool, error) {
	ts, problems, err := fs.List(true)
	if err != nil {
		return nil, nil, err
	}
	f := &side{states: map[string]state{}, order: map[string][]string{}, ranks: map[string]float64{}}
	// List is ordered by column then rank.
	for _, t := range ts {
		f.states[t.Slug] = stateOf(&t)
		f.ranks[t.Slug] = t.Rank
		if !t.Archived {
			f.order[t.Column] = append(f.order[t.Column], t.Slug)
		}
	}
	broken := map[string]bool{}
	for _, p := range problems {
		broken[p.Slug] = true
	}
	return f, broken, nil
}

// toDB applies a ticket's file to the database.
func (s *Syncer) toDB(ctx context.Context, boardID int64, sl string, f state, fok bool, t db.Ticket, dok bool) error {
	if !fok {
		s.destroySessionForTicket(ctx, t.ID)
		if err := s.db.DeleteTicket(ctx, t.ID); err != nil {
			return err
		}
		s.publishTicket(ctx, boardID, "ticket_deleted", &t)
		return nil
	}
	col, err := s.db.FindColumnByName(ctx, boardID, f.Column)
	if err != nil {
		return fmt.Errorf("column %q: %w", f.Column, err)
	}
	if !dok {
		t = db.Ticket{BoardID: boardID, ColumnID: col.ID, Title: f.Title, Slug: sl, Body: f.Body, Labels: splitLabels(f.Labels), Reporter: f.Reporter}
		if err := s.db.CreateTicket(ctx, &t); err != nil {
			return err
		}
		if t.Slug != sl {
			// The slug was taken by a ticket the files don't know; undo.
			_ = s.db.DeleteTicket(ctx, t.ID)
			return fmt.Errorf("slug %s is taken in the database", sl)
		}
		s.publishTicket(ctx, boardID, "ticket_created", &t)
		if f.Archived {
			return s.archive(ctx, boardID, t.ID, true)
		}
		return nil
	}
	if t.Title != f.Title || t.Body != f.Body || joinLabels(t.Labels) != f.Labels || t.Reporter != f.Reporter {
		t.Title, t.Body = f.Title, f.Body
		t.Labels, t.Reporter = splitLabels(f.Labels), f.Reporter
		if err := s.db.UpdateTicket(ctx, &t); err != nil {
			return err
		}
		s.publishTicket(ctx, boardID, "ticket_updated", &t)
	}
	if t.ColumnID != col.ID {
		maxPos, err := s.db.MaxTicketPosition(ctx, col.ID)
		if err != nil {
			return err
		}
		if err := s.db.MoveTicket(ctx, t.ID, col.ID, maxPos+1); err != nil {
			return err
		}
		if moved, err := s.db.GetTicket(ctx, t.ID); err == nil {
			s.publishTicket(ctx, boardID, "ticket_moved", moved)
		}
	}
	if (t.ArchivedAt != nil) != f.Archived {
		return s.archive(ctx, boardID, t.ID, f.Archived)
	}
	return nil
}

func (s *Syncer) archive(ctx context.Context, boardID, id int64, archived bool) error {
	typ := "ticket_archived"
	err := s.db.WithTicketArchiveLock(id, func() error {
		if archived {
			s.stopSessionForTicket(ctx, id)
			return s.db.ArchiveTicket(ctx, id)
		}
		typ = "ticket_unarchived"
		return s.db.UnarchiveTicket(ctx, id)
	})
	if err != nil {
		return err
	}
	if archived {
		s.cleanupArchivedSessionForTicket(ctx, id)
	}
	if t, err := s.db.GetTicket(ctx, id); err == nil {
		s.publishTicket(ctx, boardID, typ, t)
	}
	return nil
}

// stopSessionForTicket best-effort stops the session attached to ticketID
// before the ticket archive is written.
func (s *Syncer) stopSessionForTicket(ctx context.Context, ticketID int64) {
	if l := s.sessionLifecycle(); l != nil {
		if err := l.StopSessionForTicket(ctx, ticketID); err != nil {
			log.Printf("filesync: stop session for ticket %d: %v", ticketID, err)
		}
	}
}

// cleanupArchivedSessionForTicket removes the archived ticket's worktree and
// branch when safe, only after the archive write succeeded.
//
// See REGRESSIONS.md: "Filesync archive cleanup follows the archive write".
func (s *Syncer) cleanupArchivedSessionForTicket(ctx context.Context, ticketID int64) {
	l := s.sessionLifecycle()
	if l == nil {
		return
	}
	if c, ok := l.(interface {
		CleanupArchivedSessionForTicket(context.Context, int64) error
	}); ok {
		if err := c.CleanupArchivedSessionForTicket(ctx, ticketID); err != nil {
			log.Printf("filesync: cleanup archived session for ticket %d: %v", ticketID, err)
		}
	}
}

func (s *Syncer) sessionLifecycle() SessionLifecycle {
	s.callbacksMu.RLock()
	defer s.callbacksMu.RUnlock()
	return s.sessions
}

// destroySessionForTicket best-effort tears down the session attached to
// ticketID before its ticket is deleted from the files.
func (s *Syncer) destroySessionForTicket(ctx context.Context, ticketID int64) {
	if l := s.sessionLifecycle(); l != nil {
		if err := l.DestroySessionForTicket(ctx, ticketID); err != nil {
			log.Printf("filesync: destroy session for ticket %d: %v", ticketID, err)
		}
	}
}

// errStale means a file changed after this sync read it.
var errStale = errors.New("the file changed during the sync")

// toFile applies a ticket's database row to its file, unless the file no
// longer holds f, what this sync read: then it was edited meanwhile, and the
// next sync, which the edit set off, decides. It returns the state the write
// left in the file (from Put, so post-derive fields like an inferred
// reporter are exact), for the sync's snapshot; a removed file reports
// wroteOK false.
// See REGRESSIONS.md: "Filesync reporter backfill must not overwrite a newer ticket".
func (s *Syncer) toFile(ctx context.Context, fs *board.Store, sl string, d state, dok bool, t db.Ticket, f state, fok bool) (state, bool, error) {
	if !dok {
		cur, err := fs.Get(sl)
		if err == nil && (!fok || stateOf(&cur) != f) {
			return state{}, false, errStale
		}
		return state{}, false, fs.Remove(sl)
	}
	actor := Actor
	if !fok && strings.TrimSpace(d.Reporter) != "" {
		actor = d.Reporter
	}
	var estimates []board.Event
	if !fok {
		estimates = estimateEvents(ctx, s.db, t.ID)
	}
	written, err := fs.Put(sl, actor, func(ft *board.Ticket, created bool) error {
		if created == fok || (!created && stateOf(ft) != f) {
			return errStale
		}
		ft.Title, ft.Body, ft.Column, ft.Archived = d.Title, d.Body, d.Column, d.Archived
		ft.Labels, ft.Reporter = splitLabels(d.Labels), d.Reporter
		if created {
			// Keep when the ticket was made and archived, not when its file
			// was first written.
			ft.Created = time.Unix(t.CreatedAt, 0).UTC()
			ft.Rank = float64(t.Position)
			ft.History = append(ft.History, estimates...)
			if d.Archived && t.ArchivedAt != nil {
				ft.History = append(ft.History, board.Event{At: time.Unix(*t.ArchivedAt, 0).UTC(), Actor: Actor, Kind: board.EventArchived})
			}
		}
		return nil
	})
	if err != nil {
		return state{}, false, err
	}
	if t.Reporter == "" && strings.TrimSpace(written.Reporter) != "" {
		// Keep the in-memory snapshot in step with the file; only the
		// empty reporter is written back to SQLite.
		t.Reporter = written.Reporter
		if uerr := s.db.BackfillTicketReporter(ctx, t.ID, written.Reporter); uerr != nil {
			log.Printf("filesync: board ticket %s reporter: %v", sl, uerr)
		}
	}
	return stateOf(&written), true, nil
}

// reorderDB puts a column's tickets in the database in the files' order.
func (s *Syncer) reorderDB(ctx context.Context, boardID int64, col string, want []string, d *side) error {
	c, err := s.db.FindColumnByName(ctx, boardID, col)
	if err != nil {
		return err
	}
	// Positions are 1-based; moving each ticket in turn to its slot leaves
	// the ones above it in place.
	pos := 0
	for _, sl := range want {
		t, ok := d.tickets[sl]
		if !ok || t.ColumnID != c.ID || t.ArchivedAt != nil {
			continue
		}
		pos++
		if err := s.db.MoveTicket(ctx, t.ID, c.ID, pos); err != nil {
			return err
		}
	}
	if tickets, err := s.db.ListTicketsInColumn(ctx, c.ID); err == nil {
		for i := range tickets {
			s.publishTicket(ctx, boardID, "ticket_moved", &tickets[i])
		}
	}
	return nil
}

func stateOf(t *board.Ticket) state {
	return state{Title: t.Title, Body: t.Body, Column: t.Column, Archived: t.Archived, Labels: joinLabels(t.Labels), Reporter: t.Reporter}
}

func unionKeys[V any, W any, X any](a map[string]V, b map[string]W, c map[string]X) []string {
	seen := map[string]bool{}
	var out []string
	add := func(k string) {
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	for k := range a {
		add(k)
	}
	for k := range b {
		add(k)
	}
	for k := range c {
		add(k)
	}
	slices.Sort(out)
	return out
}
