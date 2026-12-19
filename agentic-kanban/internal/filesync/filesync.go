// Package filesync keeps each repo board's tickets in two places at once: the
// server's database, which the API and web UI use, and the .board/ files in
// the board's repo, which agents and people edit directly. A change on either
// side is carried to the other; when both sides changed the same ticket since
// the last sync, the files win. Boards without a repo (the errors board) stay
// in the database only.
package filesync

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jmelahman/kanban/internal/activity"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/eventbus"
)

// Actor is who the history says made the changes the server carries over
// from the web UI.
const Actor = "kanban"

// SessionLifecycle is the session teardown the syncer runs when a ticket
// disappears or is archived in the files, so workers don't keep running
// against a deleted or archived ticket.
type SessionLifecycle interface {
	StopSessionForTicket(ctx context.Context, ticketID int64) error
	DestroySessionForTicket(ctx context.Context, ticketID int64) error
}

// Options tune a Syncer. The zero value is usable.
type Options struct {
	// Settle is how long a board must be quiet before it is synced.
	Settle time.Duration
	// Rescan is how often new boards are looked for.
	Rescan time.Duration
	// Commit, when set, is called for a board's root once its files have
	// been quiet for CommitAfter, to record them in git.
	Commit      func(ctx context.Context, root string) error
	CommitAfter time.Duration
	// Sessions tears down the session attached to a ticket when the files
	// delete or archive it. Nil skips session teardown.
	Sessions SessionLifecycle
}

// Syncer mirrors repo boards between the database and their files.
type Syncer struct {
	db   *db.Store
	bus  eventbus.Publisher
	opts Options

	mu     sync.Mutex
	boards map[int64]*fileBoard
	kicks  chan int64

	// lifecycleMu serializes scan/adopt with ForgetBoard/Reboard and guards
	// runCtx, the per-board watchers' parent context.
	lifecycleMu sync.Mutex
	runCtx      context.Context

	// callbacksMu guards the API callbacks, which can be set after New.
	callbacksMu  sync.RWMutex
	sessions     SessionLifecycle
	onFileChange func()
}

type fileBoard struct {
	id    int64
	store *board.Store

	mu    sync.Mutex // one sync at a time
	snap  map[string]state
	order map[string][]string // column → active slugs, top first
	// cols are the columns both sides had after the last sync, so a column
	// one side lacks can be told apart as added on the other or removed
	// from this one.
	cols []string
	// known is the last valid board.json's metadata, so a board.json deleted
	// while the server runs can be re-exported with its lanes and settings.
	known *board.Board

	dirty  bool // synced since the last commit
	lastWr time.Time

	// seen counts each ticket's history and notes already reported as
	// activity. nil until the first report, which reports nothing.
	seen map[string][2]int

	watchCancel context.CancelFunc
	watchDone   chan struct{}
	detached    bool // guarded by mu; set when forgotten so a queued Sync no-ops
}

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

// New returns a Syncer. Call Run to start it, and Kick when the database
// changes.
func New(store *db.Store, bus eventbus.Publisher, opts Options) *Syncer {
	if opts.Settle == 0 {
		opts.Settle = 150 * time.Millisecond
	}
	if opts.Rescan == 0 {
		opts.Rescan = 30 * time.Second
	}
	if opts.CommitAfter == 0 {
		opts.CommitAfter = 30 * time.Second
	}
	return &Syncer{db: store, bus: bus, opts: opts, boards: map[int64]*fileBoard{}, kicks: make(chan int64, 256), sessions: opts.Sessions}
}

// SetSessionLifecycle installs the session teardown used for tickets deleted
// or archived from the files. Call before Run, or while Sync is not running
// against the board.
func (s *Syncer) SetSessionLifecycle(l SessionLifecycle) {
	s.callbacksMu.Lock()
	s.sessions = l
	s.callbacksMu.Unlock()
}

// SetFileChangeNotifier installs a callback for observed board-file edits,
// including changes to notes/history that don't change a DB ticket.
func (s *Syncer) SetFileChangeNotifier(fn func()) {
	s.callbacksMu.Lock()
	defer s.callbacksMu.Unlock()
	s.onFileChange = fn
}

// Root is where a board's .board/ lives, or "" for a board kept only in the
// database.
func Root(b *db.Board) string {
	if b.Kind != "" || b.RepoPath == "" {
		return ""
	}
	return filepath.Join(b.RepoPath, filepath.FromSlash(b.ProjectDir))
}

// Kick asks for a board to be synced soon. It never blocks.
func (s *Syncer) Kick(boardID int64) {
	select {
	case s.kicks <- boardID:
	default:
	}
}

// Run adopts the repo boards, writing .board/ for any that lack it, then
// keeps them in sync until ctx ends.
func (s *Syncer) Run(ctx context.Context) error {
	s.lifecycleMu.Lock()
	s.runCtx = ctx
	s.lifecycleMu.Unlock()
	if err := s.scan(ctx); err != nil {
		return err
	}
	rescan := time.NewTicker(s.opts.Rescan)
	defer rescan.Stop()
	commit := time.NewTicker(s.opts.CommitAfter / 3)
	defer commit.Stop()
	pending := map[int64]time.Time{}
	tick := time.NewTicker(s.opts.Settle / 3)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case id := <-s.kicks:
			pending[id] = time.Now()
		case <-tick.C:
			for id, at := range pending {
				if time.Since(at) < s.opts.Settle {
					continue
				}
				delete(pending, id)
				if err := s.Sync(ctx, id); err != nil {
					log.Printf("filesync: board %d: %v", id, err)
				}
			}
		case <-rescan.C:
			if err := s.scan(ctx); err != nil {
				log.Printf("filesync: scan: %v", err)
			}
		case <-commit.C:
			s.commitQuiet(ctx)
		}
	}
}

// scan adopts repo boards not yet watched.
func (s *Syncer) scan(ctx context.Context) error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	boards, err := s.db.ListBoards(ctx)
	if err != nil {
		return err
	}
	for i := range boards {
		b := &boards[i]
		s.mu.Lock()
		_, known := s.boards[b.ID]
		s.mu.Unlock()
		root := Root(b)
		if known || root == "" {
			continue
		}
		if _, err := os.Stat(root); err != nil {
			continue // the repo isn't on this machine
		}
		fb, err := s.adopt(ctx, b, root)
		if err != nil {
			log.Printf("filesync: board %s: %v", b.Slug, err)
			continue
		}
		s.mu.Lock()
		s.boards[b.ID] = fb
		s.mu.Unlock()
		s.startWatchLocked(ctx, b.ID, b.Slug, fb)
		// Edits made to the files while the server was down come in now.
		s.Kick(b.ID)
	}
	return nil
}

// startWatchLocked starts a board's file watcher on parent. The caller holds
// lifecycleMu.
func (s *Syncer) startWatchLocked(parent context.Context, id int64, slug string, fb *fileBoard) {
	watchCtx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	fb.watchCancel = cancel
	fb.watchDone = done
	go func() {
		defer close(done)
		if err := fb.store.Watch(watchCtx, func(board.Change) {
			s.callbacksMu.RLock()
			notify := s.onFileChange
			s.callbacksMu.RUnlock()
			if notify != nil {
				notify()
			}
			s.Kick(id)
		}); err != nil && watchCtx.Err() == nil {
			log.Printf("filesync: watch board %s: %v", slug, err)
		}
	}()
}

// detachLocked removes a board's entry, stops its watcher and waits for an
// in-flight sync of it to finish. The caller holds lifecycleMu.
func (s *Syncer) detachLocked(ctx context.Context, id int64) {
	s.mu.Lock()
	fb := s.boards[id]
	if fb != nil {
		delete(s.boards, id)
	}
	s.mu.Unlock()
	if fb == nil {
		return
	}
	if fb.watchCancel != nil {
		fb.watchCancel()
	}
	fb.mu.Lock()
	fb.detached = true
	fb.mu.Unlock()
	if fb.watchDone != nil {
		select {
		case <-fb.watchDone:
		case <-ctx.Done():
		}
	}
}

// ForgetBoard stops watching and syncing a board, e.g. after it is deleted
// from the database. The board's files are left alone.
func (s *Syncer) ForgetBoard(ctx context.Context, boardID int64) error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	s.detachLocked(ctx, boardID)
	return nil
}

// Reboard forgets a board's old root/watcher and adopts its current root
// from b, initializing .board/ there if needed. A board without a repo root
// is only forgotten. If Run has not installed its context (--in-memory, or
// the startup race before Run), only the old watcher is detached; Run's scan
// adopts the current root once it starts.
// See REGRESSIONS.md: "Filesync watches a board's current root, not its first one".
func (s *Syncer) Reboard(ctx context.Context, b *db.Board) error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	s.detachLocked(ctx, b.ID)
	root := Root(b)
	if root == "" {
		return nil
	}
	if s.runCtx == nil || s.runCtx.Err() != nil {
		return nil
	}
	if _, err := os.Stat(root); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil // the repo isn't on this machine
		}
		return err
	}
	fb, err := s.adopt(ctx, b, root)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.boards[b.ID] = fb
	s.mu.Unlock()
	s.startWatchLocked(s.runCtx, b.ID, b.Slug, fb)
	s.Kick(b.ID)
	return nil
}

// adopt opens a board's files, first writing whatever is missing from the
// database.
func (s *Syncer) adopt(ctx context.Context, b *db.Board, root string) (*fileBoard, error) {
	fs, fresh, err := ensureMirror(ctx, s.db, b, root, nil)
	if err != nil {
		return nil, err
	}
	if fresh {
		log.Printf("filesync: board %s: wrote %s", b.Slug, filepath.Join(root, board.Dir))
	}
	fb := &fileBoard{id: b.ID, store: fs}
	if fbBoard, err := fs.Board(); err == nil {
		fb.known = &fbBoard
	}
	s.report(fb) // remember what's there, so only later activity is reported
	// Like the tickets, the columns start as the database's, so a column
	// taken out of board.json while the server was down is removed.
	dbCols, err := s.db.ListColumns(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	for _, c := range dbCols {
		fb.cols = append(fb.cols, c.Name)
	}
	// The snapshot starts as the database, so whatever differs in the files
	// was edited while the server was down and wins. A fresh board's files
	// start empty instead, so the database's tickets are written out.
	snap, err := s.dbState(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	if fresh {
		fb.snap, fb.order = map[string]state{}, map[string][]string{}
		fb.dirty = true
	} else {
		fb.snap, fb.order = snap.states, snap.order
	}
	return fb, nil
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

// Sync carries each change since the last sync to the other side.
func (s *Syncer) Sync(ctx context.Context, boardID int64) error {
	s.mu.Lock()
	fb := s.boards[boardID]
	s.mu.Unlock()
	if fb == nil {
		return nil
	}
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
		if err := s.toFile(ctx, fb.store, sl, dv, dok, d.tickets[sl], fv, fok); err != nil {
			if !errors.Is(err, errStale) {
				log.Printf("filesync: board %d: %s to its file: %v", boardID, sl, err)
			}
			sv, sok := fb.snap[sl]
			keep(sl, sv, sok)
			continue
		}
		keepWrittenFile(fb.store, sl, keep)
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
	s.report(fb)
	return nil
}

// report publishes the history events and notes added to the files since the
// last report, as activity for agents waiting on the board.
func (s *Syncer) report(fb *fileBoard) {
	ts, _, err := fb.store.List(true)
	if err != nil {
		return
	}
	first := fb.seen == nil
	seen := make(map[string][2]int, len(ts))
	for i := range ts {
		t := &ts[i]
		seen[t.Slug] = [2]int{len(t.History), len(t.Notes)}
		if first {
			continue
		}
		was := fb.seen[t.Slug]
		for _, ev := range t.History[min(was[0], len(t.History)):] {
			e := activity.Entry{At: ev.At, Kind: ev.Kind, Slug: t.Slug, Actor: ev.Actor}
			switch ev.Kind {
			case board.EventMoved:
				e.Text = ev.From + " → " + ev.To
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
	}
	fb.seen = seen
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

// toDB applies a ticket's file to the database.
func (s *Syncer) toDB(ctx context.Context, boardID int64, sl string, f state, fok bool, t db.Ticket, dok bool) error {
	if !fok {
		s.destroySessionForTicket(ctx, t.ID)
		if err := s.db.DeleteTicket(ctx, t.ID); err != nil {
			return err
		}
		s.bus.Publish(boardID, "ticket_deleted", &t)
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
		s.bus.Publish(boardID, "ticket_created", &t)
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
		s.bus.Publish(boardID, "ticket_updated", &t)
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
			s.bus.Publish(boardID, "ticket_moved", moved)
		}
	}
	if (t.ArchivedAt != nil) != f.Archived {
		return s.archive(ctx, boardID, t.ID, f.Archived)
	}
	return nil
}

func (s *Syncer) archive(ctx context.Context, boardID, id int64, archived bool) error {
	typ := "ticket_archived"
	var err error
	if archived {
		s.stopSessionForTicket(ctx, id)
		err = s.db.ArchiveTicket(ctx, id)
	} else {
		typ = "ticket_unarchived"
		err = s.db.UnarchiveTicket(ctx, id)
	}
	if err != nil {
		return err
	}
	if t, err := s.db.GetTicket(ctx, id); err == nil {
		s.bus.Publish(boardID, typ, t)
	}
	return nil
}

// stopSessionForTicket best-effort stops the session attached to ticketID
// before its ticket is archived from the files.
func (s *Syncer) stopSessionForTicket(ctx context.Context, ticketID int64) {
	if l := s.sessionLifecycle(); l != nil {
		if err := l.StopSessionForTicket(ctx, ticketID); err != nil {
			log.Printf("filesync: stop session for ticket %d: %v", ticketID, err)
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

// keepWrittenFile records the file state just written in the sync snapshot.
func keepWrittenFile(fs *board.Store, sl string, keep func(string, state, bool)) {
	if written, err := fs.Get(sl); err == nil {
		keep(sl, stateOf(&written), true)
	}
}

// toFile applies a ticket's database row to its file, unless the file no
// longer holds f, what this sync read: then it was edited meanwhile, and the
// next sync, which the edit set off, decides.
func (s *Syncer) toFile(ctx context.Context, fs *board.Store, sl string, d state, dok bool, t db.Ticket, f state, fok bool) error {
	if !dok {
		cur, err := fs.Get(sl)
		if err == nil && (!fok || stateOf(&cur) != f) {
			return errStale
		}
		return fs.Remove(sl)
	}
	actor := Actor
	if !fok && strings.TrimSpace(d.Reporter) != "" {
		actor = d.Reporter
	}
	_, err := fs.Put(sl, actor, func(ft *board.Ticket, created bool) error {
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
			if d.Archived && t.ArchivedAt != nil {
				ft.History = append(ft.History, board.Event{At: time.Unix(*t.ArchivedAt, 0).UTC(), Actor: Actor, Kind: board.EventArchived})
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if t.Reporter == "" {
		if written, gerr := fs.Get(sl); gerr == nil && strings.TrimSpace(written.Reporter) != "" {
			t.Reporter = written.Reporter
			if uerr := s.db.UpdateTicket(ctx, &t); uerr != nil {
				log.Printf("filesync: board ticket %s reporter: %v", sl, uerr)
			}
		}
	}
	return nil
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
			s.bus.Publish(boardID, "ticket_moved", &tickets[i])
		}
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
