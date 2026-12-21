package api

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
)

// columnSortCache keeps each file-backed board's column_sort config and the
// last-move times parsed from its ticket files, keyed by board root. Cached
// entries are checked against the files' mtime and size before use, so the
// hot /state path does not reopen every ticket file on each poll while still
// seeing edits made on disk. See REGRESSIONS.md: "Board state column_sort must
// not rescan ticket files".
type columnSortCache struct {
	mu     sync.Mutex
	boards map[string]*columnSortState
}

type columnSortState struct {
	root      string
	boardPath string
	store     *board.Store
	boardInfo fileStamp
	hasBoard  bool
	board     board.Board
	tickets   map[string]*ticketSortState
}

type ticketSortState struct {
	path   string
	info   fileStamp
	loaded bool
	moves  map[string]time.Time
}

type fileStamp struct {
	modTime time.Time
	size    int64
}

func stampOf(fi os.FileInfo) fileStamp {
	return fileStamp{modTime: fi.ModTime(), size: fi.Size()}
}

func (s fileStamp) equal(o fileStamp) bool {
	return s.size == o.size && s.modTime.Equal(o.modTime)
}

// stateLocked returns the cache state for root, refreshing board.json when
// its stamp changed. The caller holds c.mu.
func (c *columnSortCache) stateLocked(root string) (*columnSortState, error) {
	if c.boards == nil {
		c.boards = map[string]*columnSortState{}
	}
	st := c.boards[root]
	if st == nil {
		st = &columnSortState{
			root:      root,
			boardPath: filepath.Join(root, board.Dir, "board.json"),
			tickets:   map[string]*ticketSortState{},
		}
		c.boards[root] = st
	}
	fi, err := os.Stat(st.boardPath)
	if err != nil {
		return nil, err
	}
	info := stampOf(fi)
	if st.hasBoard && st.boardInfo.equal(info) {
		return st, nil
	}
	fs, err := board.Open(root)
	if err != nil {
		return nil, err
	}
	fb, err := fs.Board()
	if err != nil {
		return nil, err
	}
	st.store = fs
	st.board, st.boardInfo, st.hasBoard = fb, info, true
	return st, nil
}

// lastMovesLocked returns slug's last move time into each normalized column
// name, reading its file only when its stat stamp changed. The caller holds
// c.mu.
func (c *columnSortCache) lastMovesLocked(st *columnSortState, slug string) map[string]time.Time {
	entry := st.tickets[slug]
	if entry == nil {
		entry = &ticketSortState{path: filepath.Join(st.root, board.Dir, "tickets", slug+".json")}
		st.tickets[slug] = entry
	}
	fi, err := os.Stat(entry.path)
	if err != nil {
		delete(st.tickets, slug)
		return nil
	}
	info := stampOf(fi)
	if entry.loaded && entry.info.equal(info) {
		return entry.moves
	}
	entry.info, entry.loaded = info, true
	t, err := st.store.Get(slug)
	if err != nil {
		entry.moves = nil
		return nil
	}
	var moves map[string]time.Time
	for _, ev := range t.History {
		if ev.Kind != board.EventMoved {
			continue
		}
		col := normalizeColumnName(ev.To)
		if col == "" {
			continue
		}
		if moves == nil {
			moves = map[string]time.Time{}
		}
		if old, ok := moves[col]; !ok || ev.At.After(old) {
			moves[col] = ev.At
		}
	}
	entry.moves = moves
	return moves
}

func normalizeColumnName(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

// sortableColumns returns the sorted columns by database id -> normalized
// name, or nil when none are newest-first.
func sortableColumns(b *board.Board, cols []db.Column) map[int64]string {
	var sortCols map[int64]string
	for i := range cols {
		if b.NewestFirst(cols[i].Name) {
			if sortCols == nil {
				sortCols = map[int64]string{}
			}
			sortCols[cols[i].ID] = normalizeColumnName(cols[i].Name)
		}
	}
	return sortCols
}
