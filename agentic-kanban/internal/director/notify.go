package director

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/jmelahman/kanban/internal/session"
)

// AgentIO is the subset of session.Manager the director notice queue uses to
// inspect and type into a running director's PTY. *session.Manager implements
// it; tests can plug in a fake PTY.
type AgentIO interface {
	AgentActivity(id int64) session.AgentActivity
	SendAgent(id int64, text string) error
}

// WorkerNotice describes a worker turn-finished or waiting-for-input signal
// to push into the running director's terminal.
type WorkerNotice struct {
	SessionID int64
	Slug      string
	State     string // "finished" or "waiting"
	Summary   string // optional last line of output
	// Staff, when set, names a staff agent to deliver the notice to instead
	// of the board's director.
	Staff string
}

const (
	defaultNoticeQuietWindow = 1500 * time.Millisecond
	defaultNoticePoll        = 200 * time.Millisecond
	maxNoticeStateRunes      = 96
	maxNoticeSummaryRunes    = 160
)

// FormatNotice renders a WorkerNotice as a single line suitable for typing
// into the director's terminal, e.g.:
//
//	[kanban] session 17 (fix-bug) finished: all tests pass
func FormatNotice(n WorkerNotice) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[kanban] session %d", n.SessionID)
	if slug := sanitizeInline(n.Slug, 80); slug != "" {
		fmt.Fprintf(&b, " (%s)", slug)
	}
	state := sanitizeInline(n.State, maxNoticeStateRunes)
	if state == "" {
		state = "finished"
	}
	fmt.Fprintf(&b, " %s", state)
	if summary := sanitizeInline(n.Summary, maxNoticeSummaryRunes); summary != "" {
		fmt.Fprintf(&b, ": %s", summary)
	}
	return b.String()
}

// sanitizeInline collapses s onto a single printable line and trims it to at
// most maxRunes runes.
func sanitizeInline(s string, maxRunes int) string {
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := true
	for _, r := range s {
		switch {
		case r == '\r' || r == '\n' || r == '\t' || unicode.IsSpace(r):
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
		case unicode.IsControl(r):
			continue
		default:
			b.WriteRune(r)
			lastSpace = false
		}
	}
	out := strings.TrimSpace(b.String())
	if maxRunes > 0 {
		runes := []rune(out)
		if len(runes) > maxRunes {
			out = strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
		}
	}
	return out
}

type queuedNotice struct {
	key   string
	line  string
	ptyID int64
}

type boardNoticeQueue struct {
	items    []queuedNotice
	running  bool
	lastSent map[int64]time.Time
	wake     chan struct{}
	cancel   chan struct{}
}

// noticeQueue holds pending one-line worker notices per board and types them
// into the board's director only when its PTY is settled at a prompt and no
// user is mid-typing.
type noticeQueue struct {
	io               AgentIO
	quietWindow      time.Duration
	inputQuietWindow time.Duration
	pollInterval     time.Duration
	now              func() time.Time

	mu     sync.Mutex
	boards map[int64]*boardNoticeQueue
}

func newNoticeQueue(io AgentIO) *noticeQueue {
	return &noticeQueue{
		io:               io,
		quietWindow:      defaultNoticeQuietWindow,
		inputQuietWindow: defaultNoticeQuietWindow,
		pollInterval:     defaultNoticePoll,
		now:              time.Now,
		boards:           map[int64]*boardNoticeQueue{},
	}
}

func (q *noticeQueue) Enqueue(boardID int64, n WorkerNotice) {
	q.enqueue(boardID, ptyID(boardID), n)
}

func (q *noticeQueue) enqueue(boardID, pty int64, n WorkerNotice) {
	if q == nil || q.io == nil {
		return
	}
	key := fmt.Sprintf("%d:%d:%s", pty, n.SessionID, n.State)
	line := FormatNotice(n)

	q.mu.Lock()
	bq := q.boards[boardID]
	if bq == nil {
		bq = &boardNoticeQueue{wake: make(chan struct{}, 1), lastSent: map[int64]time.Time{}}
		q.boards[boardID] = bq
	}
	updated := false
	for i := range bq.items {
		if bq.items[i].key == key {
			bq.items[i].line = line
			updated = true
			break
		}
	}
	if !updated {
		bq.items = append(bq.items, queuedNotice{key: key, line: line, ptyID: pty})
	}
	if !bq.running {
		bq.running = true
		bq.cancel = make(chan struct{})
		go q.flushLoop(boardID, bq)
	} else {
		select {
		case bq.wake <- struct{}{}:
		default:
		}
	}
	q.mu.Unlock()
}

func (q *noticeQueue) Clear(boardID int64) {
	if q == nil {
		return
	}
	q.mu.Lock()
	if bq := q.boards[boardID]; bq != nil {
		if bq.running && bq.cancel != nil {
			close(bq.cancel)
		}
		bq.items = nil
		bq.running = false
		delete(q.boards, boardID)
	}
	q.mu.Unlock()
}

func (q *noticeQueue) Pending(boardID int64) int {
	if q == nil {
		return 0
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if bq := q.boards[boardID]; bq != nil {
		return len(bq.items)
	}
	return 0
}

func (q *noticeQueue) ready(act session.AgentActivity, lastSent time.Time) bool {
	if !act.Running || !act.HasOutput || act.UserTyping {
		return false
	}
	now := q.now()
	if act.LastOutput.IsZero() || now.Sub(act.LastOutput) < q.quietWindow {
		return false
	}
	if !act.LastInput.IsZero() && now.Sub(act.LastInput) < q.inputQuietWindow {
		return false
	}
	if !lastSent.IsZero() && now.Sub(lastSent) < q.quietWindow {
		return false
	}
	return true
}

func (q *noticeQueue) flushLoop(boardID int64, bq *boardNoticeQueue) {
	for {
		q.mu.Lock()
		if q.boards[boardID] != bq || len(bq.items) == 0 {
			bq.running = false
			delete(q.boards, boardID)
			q.mu.Unlock()
			return
		}
		item := bq.items[0]
		lastSent := bq.lastSent[item.ptyID]
		cancel := bq.cancel
		wake := bq.wake
		q.mu.Unlock()

		act := q.io.AgentActivity(item.ptyID)
		if !act.Running {
			// Drop only the notice for the agent that isn't running; another
			// target (the director or another staff agent) may still be up.
			q.mu.Lock()
			if q.boards[boardID] == bq && len(bq.items) > 0 &&
				bq.items[0].key == item.key && bq.items[0].ptyID == item.ptyID {
				bq.items = bq.items[1:]
			}
			cancel = bq.cancel
			q.mu.Unlock()
			select {
			case <-cancel:
				return
			default:
			}
			continue
		}

		if q.ready(act, lastSent) {
			q.mu.Lock()
			if q.boards[boardID] != bq || len(bq.items) == 0 {
				bq.running = false
				delete(q.boards, boardID)
				q.mu.Unlock()
				return
			}
			item := bq.items[0]
			bq.items = bq.items[1:]
			bq.lastSent[item.ptyID] = q.now()
			q.mu.Unlock()

			if err := q.io.SendAgent(item.ptyID, item.line); errors.Is(err, session.ErrAgentNotRunning) {
				continue
			}
			continue
		}

		timer := time.NewTimer(q.pollInterval)
		select {
		case <-cancel:
			timer.Stop()
			return
		case <-wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}

// NotifyWorker queues a one-line notice for the director running boardID (or
// its repo-root director in a monorepo) when director notifications are
// enabled for that board and the director is running. It reports whether a
// notice was queued.
func (d *Director) NotifyWorker(ctx context.Context, boardID int64, n WorkerNotice) bool {
	if d == nil || d.notices == nil {
		return false
	}
	if n.Staff != "" {
		pty, ok := d.staffPTY(ctx, boardID, n.Staff)
		if !ok || d.notices.io == nil || !d.notices.io.AgentActivity(pty).Running {
			return false
		}
		d.notices.enqueue(boardID, pty, n)
		return true
	}
	target := d.notifyTarget(ctx, boardID)
	if target == 0 {
		return false
	}
	d.notices.Enqueue(target, n)
	return true
}

func (d *Director) notifyTarget(ctx context.Context, boardID int64) int64 {
	if d.agentRunning(boardID) {
		if d.Limits(ctx, boardID).NotifyEnabled() {
			return boardID
		}
		return 0
	}
	if d.cfg.Store == nil {
		return 0
	}
	b, err := d.cfg.Store.GetBoard(ctx, boardID)
	if err != nil || b.ProjectDir == "" {
		return 0
	}
	// If this subproject board explicitly disabled notify, respect it.
	if lim := d.Limits(ctx, boardID); lim.Notify != nil && !*lim.Notify {
		return 0
	}
	all, err := d.cfg.Store.ListBoards(ctx)
	if err != nil {
		return 0
	}
	for _, o := range all {
		if o.RepoPath == b.RepoPath && o.ProjectDir == "" && o.Kind == "" && d.agentRunning(o.ID) {
			if d.Limits(ctx, o.ID).NotifyEnabled() {
				return o.ID
			}
			return 0
		}
	}
	return 0
}

func (d *Director) agentRunning(boardID int64) bool {
	if d.notices != nil && d.notices.io != nil {
		return d.notices.io.AgentActivity(ptyID(boardID)).Running
	}
	if d.cfg.Sessions != nil {
		return d.cfg.Sessions.AgentRunning(ptyID(boardID))
	}
	return false
}
