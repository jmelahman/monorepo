package board

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Change is one file of the board changing on disk, whoever changed it.
type Change struct {
	// Kind is ChangeBoard for board.json, else ChangeTicket or ChangeRemoved.
	Kind string `json:"kind"`
	Slug string `json:"slug,omitempty"`
}

// Change kinds.
const (
	ChangeBoard   = "board.updated"
	ChangeTicket  = "ticket.updated"
	ChangeRemoved = "ticket.removed"
)

// settle is how long a file must be quiet before its change is reported, so
// an editor's write-then-rename, or several quick edits, report once.
const settle = 75 * time.Millisecond

// Watch reports changes to the board's files until ctx ends. Each change is
// reported once its file has been quiet for a moment; a removal is reported
// as ChangeRemoved. Temporary files and the lock are ignored.
func (s *Store) Watch(ctx context.Context, report func(Change)) error {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer w.Close()
	if err := os.MkdirAll(s.ticketDir(), 0o755); err != nil {
		return err
	}
	for _, d := range []string{s.dir(), s.ticketDir()} {
		if err := w.Add(d); err != nil {
			return err
		}
	}
	pending := map[string]time.Time{}
	tick := time.NewTicker(settle / 3)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-w.Events:
			if !ok {
				return nil
			}
			if s.relevant(ev.Name) {
				pending[ev.Name] = time.Now()
			}
		case err, ok := <-w.Errors:
			if !ok {
				return nil
			}
			if errors.Is(err, fsnotify.ErrEventOverflow) {
				// Events were lost: say the whole board changed.
				report(Change{Kind: ChangeBoard})
				continue
			}
			return err
		case now := <-tick.C:
			for path, at := range pending {
				if now.Sub(at) < settle {
					continue
				}
				delete(pending, path)
				report(s.changeFor(path))
			}
		}
	}
}

func (s *Store) relevant(path string) bool {
	if path == s.boardPath() {
		return true
	}
	if filepath.Dir(path) != s.ticketDir() {
		return false
	}
	_, ok := slugOf(filepath.Base(path))
	return ok && !strings.HasPrefix(filepath.Base(path), tmpPrefix)
}

func (s *Store) changeFor(path string) Change {
	if path == s.boardPath() {
		return Change{Kind: ChangeBoard}
	}
	sl, _ := slugOf(filepath.Base(path))
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return Change{Kind: ChangeRemoved, Slug: sl}
	}
	return Change{Kind: ChangeTicket, Slug: sl}
}
