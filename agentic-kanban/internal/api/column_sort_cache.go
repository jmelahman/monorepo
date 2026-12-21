package api

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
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
	pathC  string
	info   fileStamp
	loaded bool
	moves  map[string]time.Time
	// doingAt is the latest move/creation into a Doing column,
	// reviewRound the latest auto-review round note in the ticket file, and
	// waiting records an unanswered question for the user.
	doingAt     time.Time
	reviewRound int
	waiting     bool
	waitingAt   time.Time
}

var autoReviewRoundNoteRe = regexp.MustCompile(`^Auto-review \(round (\d+)\):`)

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

// ticketStateLocked returns slug's cached file state, reading its file only
// when its stat stamp changed. The caller holds c.mu.
func (c *columnSortCache) ticketStateLocked(st *columnSortState, slug string) *ticketSortState {
	if slug == "" {
		return nil
	}
	entry := st.tickets[slug]
	if entry == nil {
		path := filepath.Join(st.root, board.Dir, "tickets", slug+".json")
		entry = &ticketSortState{path: path, pathC: path + "\x00"}
		st.tickets[slug] = entry
	}
	info, ok := statTicketFile(entry.path, entry.pathC)
	if !ok {
		delete(st.tickets, slug)
		return nil
	}
	if entry.loaded && entry.info.equal(info) {
		return entry
	}
	entry.info, entry.loaded = info, true
	t, err := st.store.Get(slug)
	if err != nil {
		entry.moves, entry.doingAt, entry.reviewRound, entry.waiting, entry.waitingAt = nil, time.Time{}, 0, false, time.Time{}
		return entry
	}
	entry.moves, entry.doingAt, entry.reviewRound, entry.waiting, entry.waitingAt = parseTicketFile(t)
	return entry
}

// parseTicketFile extracts the last move into each normalized column, the
// latest entry into Doing, the latest auto-review round note, and whether an
// unanswered user question is open.
func parseTicketFile(t board.Ticket) (map[string]time.Time, time.Time, int, bool, time.Time) {
	var moves map[string]time.Time
	var doingAt time.Time
	for _, ev := range t.History {
		if ev.Kind == board.EventMoved {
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
		if (ev.Kind == board.EventMoved || ev.Kind == board.EventCreated) && isDoingColumnName(ev.To) {
			if doingAt.IsZero() || ev.At.After(doingAt) {
				doingAt = ev.At
			}
		}
	}
	if doingAt.IsZero() {
		doingAt = t.Created
	}
	reviewRound := 0
	var reviewAt time.Time
	for _, note := range t.Notes {
		m := autoReviewRoundNoteRe.FindStringSubmatch(note.Text)
		if m == nil {
			continue
		}
		round, err := strconv.Atoi(m[1])
		if err != nil || round <= 0 {
			continue
		}
		if reviewRound == 0 || !note.At.Before(reviewAt) {
			reviewRound, reviewAt = round, note.At
		}
	}
	waiting := t.Waiting()
	var waitingAt time.Time
	if waiting && t.NeedsUser != nil {
		waitingAt = t.NeedsUser.Asked
	}
	return moves, doingAt, reviewRound, waiting, waitingAt
}

// lastMovesLocked returns slug's last move time into each normalized column
// name, reading its file only when its stat stamp changed. The caller holds
// c.mu.
func (c *columnSortCache) lastMovesLocked(st *columnSortState, slug string) map[string]time.Time {
	entry := c.ticketStateLocked(st, slug)
	if entry == nil {
		return nil
	}
	return entry.moves
}

// ticketProgressLocked returns slug's cached doing-entry time, latest
// auto-review round and open-question state, reading its file only when its
// stat stamp changed. The caller holds c.mu.
func (c *columnSortCache) ticketProgressLocked(st *columnSortState, slug string) (time.Time, int, bool, time.Time) {
	entry := c.ticketStateLocked(st, slug)
	if entry == nil {
		return time.Time{}, 0, false, time.Time{}
	}
	return entry.doingAt, entry.reviewRound, entry.waiting, entry.waitingAt
}

func isDoingColumnName(name string) bool {
	switch normalizeColumnName(name) {
	case "doing", "in progress", "active":
		return true
	}
	return false
}

func isReviewColumnName(name string) bool {
	switch normalizeColumnName(name) {
	case "review", "in review":
		return true
	}
	return false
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
