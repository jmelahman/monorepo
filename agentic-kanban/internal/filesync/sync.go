package filesync

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"time"

	"github.com/jmelahman/kanban/internal/activity"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
)

// Ensure rewrites any missing part of a board's .board/ mirror from the
// database while holding the board's sync lock, using the metadata last read
// from a valid board.json. It is what the API calls before reading a file for
// a board whose mirror may have been deleted, so a concurrent or queued Sync
// can never mistake the restored directory for deleted tickets.
func (s *Syncer) Ensure(ctx context.Context, boardID int64) error {
	s.mu.Lock()
	fb := s.boards[boardID]
	s.mu.Unlock()
	if fb == nil {
		b, err := s.db.GetBoard(ctx, boardID)
		if err != nil {
			return err
		}
		return Ensure(ctx, s.db, b)
	}
	fb.mu.Lock()
	defer fb.mu.Unlock()
	if fb.detached {
		return nil
	}
	rebuilt, err := s.ensureFiles(ctx, fb)
	if err != nil {
		return err
	}
	if rebuilt {
		return writeAllTickets(ctx, s.db, fb.store, fb.id)
	}
	return nil
}

// Sync carries each change since the last sync to the other side. A board
// the syncer has not adopted yet is adopted first when Run is active and its
// root exists, so callers needing freshly written files do not wait for the
// next rescan.
func (s *Syncer) Sync(ctx context.Context, boardID int64) error {
	fb, ok, err := s.boardForSync(ctx, boardID)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	return s.syncBoard(ctx, fb)
}

func (s *Syncer) syncBoard(ctx context.Context, fb *fileBoard) error {
	boardID := fb.id
	fb.mu.Lock()
	defer fb.mu.Unlock()
	if fb.detached {
		return nil
	}

	if _, err := s.ensureFiles(ctx, fb); err != nil {
		return err
	}
	if err := s.syncColumns(ctx, fb); err != nil {
		return err
	}
	d, err := s.dbState(ctx, boardID)
	if err != nil {
		return err
	}
	f, broken, err := fileState(fb.store)
	if err != nil {
		return err
	}
	// The new snapshot records only what this pass read and applied: a
	// later read could include edits this pass never carried over.
	snap := make(map[string]state, len(d.states))
	keep := func(sl string, v state, ok bool) {
		if ok {
			snap[sl] = v
		} else {
			delete(snap, sl)
		}
	}
	maps.Copy(snap, d.states)
	for _, sl := range unionKeys(d.states, f.states, fb.snap) {
		if broken[sl] {
			sv, sok := fb.snap[sl]
			keep(sl, sv, sok)
			continue // leave a broken file and its ticket alone until it is fixed
		}
		dv, dok := d.states[sl]
		fv, fok := f.states[sl]
		sv, sok := fb.snap[sl]
		if dok == fok && dv == fv {
			continue // the two sides agree
		}
		dChanged := dok != sok || dv != sv
		fChanged := fok != sok || fv != sv
		if fChanged || !dChanged {
			// The files changed, or both did and the files win.
			if err := s.toDB(ctx, boardID, sl, fv, fok, d.tickets[sl], dok); err != nil {
				log.Printf("filesync: board %d: %s to the database: %v", boardID, sl, err)
				sv, sok := fb.snap[sl]
				keep(sl, sv, sok)
				continue
			}
			keep(sl, fv, fok)
			continue
		}
		wrote, wroteOK, err := s.toFile(ctx, fb.store, sl, dv, dok, d.tickets[sl], fv, fok)
		if err != nil {
			if !errors.Is(err, errStale) {
				log.Printf("filesync: board %d: %s to its file: %v", boardID, sl, err)
			}
			sv, sok := fb.snap[sl]
			keep(sl, sv, sok)
			continue
		}
		// Record the state this sync wrote, as Put returned it, not a fresh
		// read of the file: an edit landing between the write and such a
		// read would be recorded as already synced, and the next sync would
		// revert it from the database instead of carrying it over.
		// See REGRESSIONS.md: "A file edit between a sync's write and its
		// snapshot is un-synced, not carried".
		keep(sl, wrote, wroteOK)
	}
	order := d.order

	// Order within columns: a reorder in the files is carried to the
	// database; then the files' ranks follow the database's order.
	if d, err = s.dbState(ctx, boardID); err != nil {
		return err
	}
	for col, want := range f.order {
		if slices.Equal(want, fb.order[col]) || slices.Equal(want, d.order[col]) {
			continue
		}
		if err := s.reorderDB(ctx, boardID, col, want, d); err != nil {
			log.Printf("filesync: board %d: reorder %s: %v", boardID, col, err)
		}
	}
	if d, err = s.dbState(ctx, boardID); err != nil {
		return err
	}
	before := f
	if f, broken, err = fileState(fb.store); err != nil {
		return err
	}
	for col, slugs := range d.order {
		if slices.Equal(slugs, f.order[col]) {
			continue
		}
		if !slices.Equal(f.order[col], before.order[col]) && !slices.Equal(f.order[col], fb.order[col]) {
			// Reordered in the files during this sync: the next sync
			// carries that over instead of undoing it here.
			continue
		}
		for i, sl := range slugs {
			if broken[sl] || f.ranks[sl] == float64(i+1) {
				continue
			}
			rank := float64(i + 1)
			if _, err := fb.store.Put(sl, Actor, func(t *board.Ticket, _ bool) error { t.Rank = rank; return nil }); err != nil {
				log.Printf("filesync: board %d: rank %s: %v", boardID, sl, err)
			}
		}
	}

	fb.snap, fb.order = snap, order
	// Whoever wrote the files, they may now differ from git; the commit
	// finds out.
	fb.dirty, fb.lastWr = true, time.Now()
	s.notifyBoardChange(boardID)
	s.report(ctx, fb)
	s.notifySyncDone()
	return nil
}

// report publishes the history events and notes added to the files since the
// last report, as activity for agents waiting on the board. A ticket whose
// notes or history changed also emits a decorated ticket_updated so progress
// derived from them (Doing time, auto-review round) refreshes in clients.
// See REGRESSIONS.md: "Ticket progress is derived, not stored, and must ride every ticket response".
func (s *Syncer) report(ctx context.Context, fb *fileBoard) {
	ts, _, err := fb.store.List(true)
	if err != nil {
		return
	}
	first := fb.seen == nil
	seen := make(map[string][2]int, len(ts))
	estimates := map[string][]db.Estimate{}
	for i := range ts {
		t := &ts[i]
		seen[t.Slug] = [2]int{len(t.History), len(t.Notes)}
		if slices.ContainsFunc(t.History[min(fb.seen[t.Slug][0], len(t.History)):], func(ev board.Event) bool {
			return ev.Kind == board.EventEstimated
		}) {
			estimates[t.Slug] = Estimates(t)
		}
		if first {
			continue
		}
		was, known := fb.seen[t.Slug]
		historyChanged := len(t.History) > was[0]
		notesChanged := len(t.Notes) > was[1]
		for _, ev := range t.History[min(was[0], len(t.History)):] {
			e := activity.Entry{At: ev.At, Kind: ev.Kind, Slug: t.Slug, Actor: ev.Actor}
			switch ev.Kind {
			case board.EventMoved:
				e.Text = ev.From + " → " + ev.To
			case board.EventEdited:
				e.Text = ev.To
			case board.EventDismissed, board.EventWithdrawn:
				// The question is gone from the ticket; the event keeps it.
				e.Text = ev.From
			case board.EventAsked, board.EventAnswered:
				if q := t.NeedsUser; q != nil {
					e.Text = q.Question
					if ev.Kind == board.EventAnswered {
						e.Text = q.Answer
					}
				}
			}
			s.bus.Publish(fb.id, activity.EventType, e)
		}
		for _, n := range t.Notes[min(was[1], len(t.Notes)):] {
			s.bus.Publish(fb.id, activity.EventType, activity.Entry{
				At: n.At, Kind: activity.KindNoted, Slug: t.Slug, Actor: n.Author, Text: n.Text,
			})
		}
		if known && (historyChanged || notesChanged) {
			if ticket, err := s.db.GetTicketBySlug(ctx, fb.id, t.Slug); err == nil {
				s.publishTicket(ctx, fb.id, "ticket_updated", ticket)
			}
		}
	}
	fb.seen = seen
	if len(estimates) > 0 {
		if err := s.db.AddEstimates(ctx, fb.id, estimates); err != nil {
			log.Printf("filesync: board %d: store estimates: %v", fb.id, err)
		}
	}
}

// ensureFiles re-exports any missing part of a board's mirror from the
// database before a sync. A missing board.json or tickets/ is never read as a
// deletion: restoring tickets/ clears the snapshot so every database ticket is
// written back out. The caller holds fb.mu.
// See REGRESSIONS.md: "A missing `.board/` mirror is not a deletion"
func (s *Syncer) ensureFiles(ctx context.Context, fb *fileBoard) (rebuiltTickets bool, err error) {
	missing, err := board.Missing(fb.store.Root())
	if err != nil {
		return false, err
	}
	if !missing {
		if b, err := fb.store.Board(); err == nil {
			fb.known = &b
		}
		return false, nil
	}
	b, err := s.db.GetBoard(ctx, fb.id)
	if err != nil {
		return false, err
	}
	fs, rebuiltTickets, err := ensureMirror(ctx, s.db, b, fb.store.Root(), fb.known)
	if err != nil {
		return false, err
	}
	fb.store = fs
	if rebuiltTickets {
		fb.snap = map[string]state{}
		fb.order = map[string][]string{}
	}
	if fbBoard, err := fs.Board(); err == nil {
		fb.known = &fbBoard
	}
	fb.dirty = true
	return rebuiltTickets, nil
}

// syncColumns makes both sides have the same columns. A column only
// board.json has is added to the database. A column only the database has is
// added to board.json, unless board.json had it at the last sync: then it was
// taken out of board.json, and it is deleted from the database, its tickets,
// in both places, moving to the board's first column.
func (s *Syncer) syncColumns(ctx context.Context, fb *fileBoard) error {
	cols, err := s.db.ListColumns(ctx, fb.id)
	if err != nil {
		return err
	}
	fbBoard, err := fb.store.Board()
	if err != nil {
		return err
	}
	inDB := map[string]bool{}
	maxPos := -1
	for _, c := range cols {
		inDB[c.Name] = true
		maxPos = max(maxPos, c.Position)
	}
	changed := false
	for _, name := range fbBoard.Columns {
		if inDB[name] {
			continue
		}
		maxPos++
		if err := s.db.CreateColumn(ctx, &db.Column{BoardID: fb.id, Name: name, Position: maxPos}); err != nil {
			return err
		}
		changed = true
	}
	var missing, removed []string
	var removedCols []db.Column
	for _, c := range cols {
		switch {
		case slices.Contains(fbBoard.Columns, c.Name):
		case slices.Contains(fb.cols, c.Name):
			removed = append(removed, c.Name)
			removedCols = append(removedCols, c)
		default:
			missing = append(missing, c.Name)
		}
	}
	if len(removed) > 0 {
		home := fbBoard.DefaultColumn("user")
		if home == "" {
			home = fbBoard.Columns[0]
		}
		moved, err := fb.store.Rehome(removed, home, Actor)
		if err != nil {
			return fmt.Errorf("move tickets out of removed columns %q: %w", removed, err)
		}
		if len(moved) > 0 {
			log.Printf("filesync: board %d: columns %q were removed from board.json; moved %d tickets to %s", fb.id, removed, len(moved), home)
		}
		to, err := s.db.FindColumnByName(ctx, fb.id, home)
		if err != nil {
			return fmt.Errorf("column %q: %w", home, err)
		}
		for _, c := range removedCols {
			if err := s.db.DeleteColumn(ctx, c.ID, to.ID); err != nil {
				return fmt.Errorf("delete column %q: %w", c.Name, err)
			}
		}
		changed = true
	}
	if len(missing) > 0 {
		if fbBoard, err = fb.store.UpdateBoard(func(b *board.Board) error {
			b.Columns = append(b.Columns, missing...)
			return nil
		}); err != nil {
			return err
		}
	}
	// Keep the database's column order in step with board.json, including
	// columns that were already there in a different order.
	cols, err = s.db.ListColumns(ctx, fb.id)
	if err != nil {
		return err
	}
	inOrder := len(cols) == len(fbBoard.Columns)
	for i, c := range cols {
		if !inOrder || c.Name != fbBoard.Columns[i] || c.Position != i {
			inOrder = false
			break
		}
	}
	if !inOrder {
		if err := s.db.ReorderColumns(ctx, fb.id, fbBoard.Columns); err != nil {
			return err
		}
		changed = true
	}
	fb.cols = slices.Clone(fbBoard.Columns)
	if changed {
		s.bus.Publish(fb.id, "board_updated", map[string]any{"id": fb.id})
	}
	return nil
}

// commitQuiet records in git the boards written to and quiet since.
func (s *Syncer) commitQuiet(ctx context.Context) {
	if s.opts.Commit == nil {
		return
	}
	s.mu.Lock()
	var due []*fileBoard
	for _, fb := range s.boards {
		fb.mu.Lock()
		if !fb.detached && fb.dirty && time.Since(fb.lastWr) >= s.opts.CommitAfter {
			due = append(due, fb)
			fb.dirty = false
		}
		fb.mu.Unlock()
	}
	s.mu.Unlock()
	for _, fb := range due {
		if err := s.opts.Commit(ctx, fb.store.Root()); err != nil {
			log.Printf("filesync: commit %s: %v", fb.store.Root(), err)
		}
	}
}
