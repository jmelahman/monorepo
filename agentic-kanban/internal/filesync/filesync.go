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
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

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
	callbacksMu     sync.RWMutex
	sessions        SessionLifecycle
	onFileChange    func()
	onBoardChange   func(int64)
	onWatchReady    func()
	onSyncDone      func()
	ticketDecorator func(context.Context, *db.Ticket)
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

// SetBoardChangeNotifier installs a callback for observed board.json changes
// (including each board's initial adoption), so subscribers can react to
// settings that live only in the board file, such as worker limits.
func (s *Syncer) SetBoardChangeNotifier(fn func(boardID int64)) {
	s.callbacksMu.Lock()
	s.onBoardChange = fn
	s.callbacksMu.Unlock()
	if fn == nil {
		return
	}
	// Seed subscribers for boards already adopted before registration.
	s.mu.Lock()
	ids := make([]int64, 0, len(s.boards))
	for id := range s.boards {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	for _, id := range ids {
		fn(id)
	}
}

func (s *Syncer) notifyBoardChange(boardID int64) {
	s.callbacksMu.RLock()
	notify := s.onBoardChange
	s.callbacksMu.RUnlock()
	if notify != nil {
		notify(boardID)
	}
}

// SetTicketEventDecorator installs the API's ticket decoration (active
// session and derived progress) so filesync-origin ticket events carry the
// same fields as API responses and SSE payloads.
// See REGRESSIONS.md: "Ticket progress is derived, not stored, and must ride every ticket response".
func (s *Syncer) SetTicketEventDecorator(fn func(context.Context, *db.Ticket)) {
	s.callbacksMu.Lock()
	defer s.callbacksMu.Unlock()
	s.ticketDecorator = fn
}

// notifySyncDone fires the sync-completion callback (used by tests to wait
// for a sync's effects, including its activity baseline, to be settled).
func (s *Syncer) notifySyncDone() {
	s.callbacksMu.RLock()
	notify := s.onSyncDone
	s.callbacksMu.RUnlock()
	if notify != nil {
		notify()
	}
}

func (s *Syncer) publishTicket(ctx context.Context, boardID int64, typ string, t *db.Ticket) {
	if t != nil && typ != "ticket_deleted" && typ != "ticket_archived" {
		s.callbacksMu.RLock()
		decorate := s.ticketDecorator
		s.callbacksMu.RUnlock()
		if decorate != nil {
			decorate(ctx, t)
		}
	}
	s.bus.Publish(boardID, typ, t)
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
// See REGRESSIONS.md: "Filesync watches a board's current root, not its first one".
func (s *Syncer) startWatchLocked(parent context.Context, id int64, slug string, fb *fileBoard) {
	watchCtx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	fb.watchCancel = cancel
	fb.watchDone = done
	ready := make(chan struct{})
	go func() {
		defer close(done)
		if err := fb.store.WatchReady(watchCtx, func() {
			s.callbacksMu.RLock()
			notify := s.onWatchReady
			s.callbacksMu.RUnlock()
			if notify != nil {
				notify()
			}
			select {
			case <-ready:
			default:
				close(ready)
			}
		}, func(c board.Change) {
			s.callbacksMu.RLock()
			notify := s.onFileChange
			s.callbacksMu.RUnlock()
			if notify != nil {
				notify()
			}
			if c.Kind == board.ChangeBoard {
				s.notifyBoardChange(id)
			}
			s.Kick(id)
		}); err != nil && watchCtx.Err() == nil {
			log.Printf("filesync: watch board %s: %v", slug, err)
		}
	}()
	// Don't expose the board or let a sync run until the watcher is actually
	// registered; otherwise an edit right after adopt can be missed.
	select {
	case <-ready:
	case <-done:
	case <-parent.Done():
	}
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

// boardForSync returns a board's adopted state, adopting it on demand when
// the syncer is running and its repo root exists. An unadopted board comes
// from a board created after the last rescan, or from the startup race before
// Run's first scan; adopting it here lets a lookup or run that needs its files
// now proceed instead of failing until the next rescan. Boards without a
// usable root, or with no active Run context, still return nil.
// See REGRESSIONS.md: "Sync adopts a late board before a lookup reads its files".
func (s *Syncer) boardForSync(ctx context.Context, boardID int64) (*fileBoard, bool, error) {
	s.mu.Lock()
	fb := s.boards[boardID]
	s.mu.Unlock()
	if fb != nil {
		return fb, true, nil
	}
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	s.mu.Lock()
	fb = s.boards[boardID]
	s.mu.Unlock()
	if fb != nil {
		return fb, true, nil
	}
	if s.runCtx == nil || s.runCtx.Err() != nil {
		return nil, false, nil
	}
	b, err := s.db.GetBoard(ctx, boardID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, false, nil
		}
		return nil, false, err
	}
	root := Root(b)
	if root == "" {
		return nil, false, nil
	}
	if _, err := os.Stat(root); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	fb, err = s.adopt(ctx, b, root)
	if err != nil {
		return nil, false, err
	}
	s.mu.Lock()
	s.boards[b.ID] = fb
	s.mu.Unlock()
	s.startWatchLocked(s.runCtx, b.ID, b.Slug, fb)
	return fb, true, nil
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
	s.notifyBoardChange(b.ID)
	s.report(ctx, fb) // remember what's there, so only later activity is reported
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
