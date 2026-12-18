package director

import (
	"context"

	"fmt"
	"log"

	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/systemone"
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
	Title     string // optional ticket title, filled from the store when empty
	State     string // "finished" or "waiting"
	Summary   string // optional last line of output
	Harness   string // optional worker harness id, filled from the store when empty
	// WaitingOnUser marks a notice that needs a user decision or permission.
	// It is derived from the notice state and ticket when not set explicitly.
	WaitingOnUser bool
	// Tag is an optional compact prefix for the rendered line, such as the
	// advisory finished-work triage score. Attention separately shows queue priority.
	Tag string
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
	if tag := sanitizeInline(n.Tag, 120); tag != "" {
		fmt.Fprintf(&b, "%s ", tag)
	}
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
	key    string
	line   string
	ptyID  int64
	score  float64            // -1 ranks fallback below even a valid zero
	cancel context.CancelFunc // non-nil while scoring
}

type boardNoticeQueue struct {
	items    []*queuedNotice
	deadline time.Time
	lastSent map[int64]time.Time
	wake     chan struct{}
	cancel   chan struct{}
}

// NoticeTriage annotates a pending finish before attention scoring.
type NoticeTriage func(context.Context, WorkerNotice) WorkerNotice

func (b *boardNoticeQueue) signal() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

func (item *queuedNotice) stopScoring() {
	if item.cancel != nil {
		item.cancel()
		item.cancel = nil
	}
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

	// decision optionally scores each notice for how much the director needs
	// to see it now. Nil keeps arrival order and leaves lines unchanged.
	decision     systemone.Asker
	scoreTimeout time.Duration

	mu     sync.Mutex
	boards map[int64]*boardNoticeQueue

	slots chan struct{}
}

func newNoticeQueue(io AgentIO) *noticeQueue {
	return &noticeQueue{
		io:               io,
		quietWindow:      defaultNoticeQuietWindow,
		inputQuietWindow: defaultNoticeQuietWindow,
		pollInterval:     defaultNoticePoll,
		now:              time.Now,
		scoreTimeout:     systemone.DefaultTimeout,
		boards:           map[int64]*boardNoticeQueue{},
		slots:            make(chan struct{}, 8),
	}
}

func (q *noticeQueue) Enqueue(boardID int64, n WorkerNotice) {
	q.enqueue(boardID, ptyID(boardID), n, nil)
}

func (q *noticeQueue) enqueue(boardID, pty int64, n WorkerNotice, triage NoticeTriage) {
	if q == nil || q.io == nil {
		return
	}
	key := fmt.Sprintf("%d:%d:%s", pty, n.SessionID, n.State)
	item := &queuedNotice{key: key, line: FormatNotice(n), ptyID: pty, score: -1}

	q.mu.Lock()
	bq := q.boards[boardID]
	if bq == nil {
		bq = &boardNoticeQueue{wake: make(chan struct{}, 1), lastSent: map[int64]time.Time{}}
		q.boards[boardID] = bq
	}
	// Replace in place so fallback and tied scores retain original FIFO order.
	i := slices.IndexFunc(bq.items, func(old *queuedNotice) bool { return old.key == key })
	if i < 0 {
		bq.items = append(bq.items, item)
	} else {
		bq.items[i].stopScoring()
		bq.items[i] = item
	}
	// See REGRESSIONS.md: "Worker notice scores belong to a pending turn"
	if q.decision != nil || triage != nil {
		select {
		case q.slots <- struct{}{}:
			if bq.deadline.IsZero() {
				timeout := q.scoreTimeout
				if timeout <= 0 {
					timeout = systemone.DefaultTimeout
				}
				bq.deadline = time.Now().Add(timeout)
			}
			ctx, cancel := context.WithDeadline(context.Background(), bq.deadline)
			item.cancel = cancel
			go q.scoreNotice(ctx, bq, item, n, triage)
		default: // Saturated: leave the notice in the queue unscored.
		}
	}
	if bq.cancel == nil {
		bq.cancel = make(chan struct{})
		go q.flushLoop(boardID, bq)
	} else {
		bq.signal()
	}
	q.mu.Unlock()
}

func (q *noticeQueue) Clear(boardID int64) {
	if q == nil {
		return
	}
	q.mu.Lock()
	if bq := q.boards[boardID]; bq != nil {
		close(bq.cancel)
		for _, item := range bq.items {
			item.stopScoring()
		}
		bq.items = nil
		delete(q.boards, boardID)
	}
	q.mu.Unlock()
}

// attentionQuestions asks the one decision-model question used to rank
// pending notices: how much the director needs to see this notice now.
func attentionQuestions() []systemone.Question {
	return []systemone.Question{{
		ID:   "attention",
		Type: systemone.KindNoul,
		Instructions: "How much does the director need to see this pending worker notice right now? " +
			"Answer true when it needs prompt attention: a worker waiting on user input or permissions, " +
			"a failed or blocked task, an urgent or risky change, or a decision only the user can make. " +
			"Answer false when it is a routine completion that can wait its turn.",
		True:  "needs the director's attention now",
		False: "routine; can wait its turn",
	}}
}

func (q *noticeQueue) scoreNotice(ctx context.Context, bq *boardNoticeQueue, item *queuedNotice, n WorkerNotice, triage NoticeTriage) {
	defer func() { <-q.slots }()
	if ctx.Err() != nil {
		return
	}
	if triage != nil {
		n = triage(ctx, n)
		// Keep successful triage even when the subsequent attention call times out.
		q.mu.Lock()
		if item.cancel != nil && ctx.Err() == nil {
			item.line = FormatNotice(n)
		}
		q.mu.Unlock()
	}
	line := FormatNotice(n)
	score := -1.0
	if q.decision != nil && ctx.Err() == nil {
		res, err := q.decision.Ask(ctx, renderNoticeState(n, line), attentionQuestions())
		if err != nil {
			log.Printf("director: notice attention score failed for session %d (%s), using arrival order: %v", n.SessionID, n.Slug, err)
		} else if ans, ok := res["attention"]; ok && ans.Type == systemone.KindNoul && ans.Noul >= 0 && ans.Noul <= 1 {
			score = ans.Noul
			line = fmt.Sprintf("[attention %.2f] %s", score, line)
		}
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	// Replacement, timeout and Clear revoke this particular item's result.
	if item.cancel == nil || ctx.Err() != nil {
		return
	}
	item.line, item.score = line, score
	item.stopScoring()
	bq.signal()
}

// renderNoticeState builds the compact state sent to the decision model for
// one pending notice: kind, ticket identity, worker harness, any existing
// triage/attention tag, and whether the notice is waiting on the user.
func renderNoticeState(n WorkerNotice, line string) string {
	kind := sanitizeInline(n.State, maxNoticeStateRunes)
	if kind == "" {
		kind = "finished"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Pending worker notice queued for the board's director.\n")
	fmt.Fprintf(&b, "notice-kind: %s\n", kind)
	if slug := sanitizeInline(n.Slug, 80); slug != "" {
		fmt.Fprintf(&b, "slug: %s\n", slug)
	}
	if title := sanitizeInline(n.Title, 160); title != "" {
		fmt.Fprintf(&b, "title: %s\n", title)
	}
	harness := sanitizeInline(n.Harness, 60)
	if harness == "" {
		harness = "unknown"
	}
	fmt.Fprintf(&b, "worker-harness: %s\n", harness)
	waiting := n.WaitingOnUser || strings.EqualFold(kind, "waiting")
	waitingText := "no"
	if waiting {
		waitingText = "yes"
	}
	fmt.Fprintf(&b, "waiting-on-user: %s\n", waitingText)
	if tag := existingPriorityTag(line); tag != "" {
		fmt.Fprintf(&b, "existing-tag: %s\n", tag)
	} else {
		b.WriteString("existing-tag: none\n")
	}
	fmt.Fprintf(&b, "notice-line: %s\n", sanitizeInline(line, 400))
	return b.String()
}

func existingPriorityTag(line string) string {
	lower := strings.ToLower(line)
	start := -1
	for _, prefix := range []string{"[triage", "[attention"} {
		if i := strings.Index(lower, prefix); i >= 0 && (start < 0 || i < start) {
			start = i
		}
	}
	if start < 0 {
		return ""
	}
	end := strings.IndexByte(line[start:], ']')
	if end < 0 {
		return sanitizeInline(line[start:], 120)
	}
	return sanitizeInline(line[start:start+end+1], 120)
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

// next waits for the batch to settle, but new arrivals cannot extend its
// deadline. Keep the slice in arrival order even as scores change.
func (b *boardNoticeQueue) next() *queuedNotice {
	best := b.items[0]
	for _, item := range b.items {
		if item.cancel != nil {
			if time.Now().Before(b.deadline) {
				return nil
			}
			item.stopScoring()
		}
		if item.score > best.score {
			best = item
		}
	}
	b.deadline = time.Time{}
	return best
}

func (q *noticeQueue) flushLoop(boardID int64, bq *boardNoticeQueue) {
	for {
		q.mu.Lock()
		if q.boards[boardID] != bq {
			q.mu.Unlock()
			return
		}
		if len(bq.items) == 0 {
			delete(q.boards, boardID)
			q.mu.Unlock()
			return
		}
		item := bq.next()
		delay := q.pollInterval
		if item == nil {
			delay = time.Until(bq.deadline)
			q.mu.Unlock()
		} else {
			lastSent := bq.lastSent[item.ptyID]
			q.mu.Unlock()
			act := q.io.AgentActivity(item.ptyID)
			if !act.Running || q.ready(act, lastSent) {
				q.mu.Lock()
				if q.boards[boardID] != bq || bq.next() != item {
					q.mu.Unlock()
					continue
				}
				i := slices.Index(bq.items, item)
				bq.items = slices.Delete(bq.items, i, i+1)
				if act.Running {
					bq.lastSent[item.ptyID] = q.now()
				}
				q.mu.Unlock()
				if act.Running {
					_ = q.io.SendAgent(item.ptyID, item.line)
				}
				continue
			}
		}
		timer := time.NewTimer(delay)
		select {
		case <-bq.cancel:
			timer.Stop()
			return
		case <-bq.wake:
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
	return d.NotifyWorkerWithTriage(ctx, boardID, n, nil)
}

// NotifyWorkerWithTriage reserves the delivery position before running optional
// finished-work triage under the same deadline as attention scoring.
func (d *Director) NotifyWorkerWithTriage(ctx context.Context, boardID int64, n WorkerNotice, triage NoticeTriage) bool {
	if d == nil || d.notices == nil {
		return false
	}
	n = d.enrichNotice(ctx, boardID, n)
	if n.Staff != "" {
		pty, ok := d.staffPTY(ctx, boardID, n.Staff)
		if !ok || d.notices.io == nil || !d.notices.io.AgentActivity(pty).Running {
			return false
		}
		d.notices.enqueue(boardID, pty, n, triage)
		return true
	}
	target := d.notifyTarget(ctx, boardID)
	if target == 0 {
		return false
	}
	d.notices.enqueue(target, ptyID(target), n, triage)
	return true
}

// enrichNotice fills the fields the attention score uses (title, harness and
// waiting-on-user) from the store and board files. It is best effort: missing
// rows or unreadable files leave the notice as given.
func (d *Director) enrichNotice(ctx context.Context, boardID int64, n WorkerNotice) WorkerNotice {
	if d == nil || d.cfg.Store == nil || n.SessionID == 0 {
		return n
	}
	if strings.EqualFold(strings.TrimSpace(n.State), "waiting") {
		n.WaitingOnUser = true
	}
	sess, err := d.cfg.Store.GetSession(ctx, n.SessionID)
	if err != nil || sess == nil {
		return n
	}
	if n.Harness == "" {
		n.Harness = sess.Harness
	}
	if n.Harness == "" && d.cfg.Sessions != nil {
		if id, running := d.cfg.Sessions.AgentHarness(n.SessionID); running {
			n.Harness = id
		}
	}
	ticket, err := d.cfg.Store.GetTicket(ctx, sess.TicketID)
	if err != nil || ticket == nil {
		return n
	}
	if n.Slug == "" {
		n.Slug = ticket.Slug
	}
	if n.Title == "" {
		n.Title = ticket.Title
	}
	bid := ticket.BoardID
	if bid == 0 {
		bid = boardID
	}
	if b, err := d.cfg.Store.GetBoard(ctx, bid); err == nil && b != nil {
		if root := filesync.Root(b); root != "" {
			if fs, err := board.Open(root); err == nil {
				if ft, err := fs.Get(ticket.Slug); err == nil && ft.NeedsUser != nil &&
					strings.TrimSpace(ft.NeedsUser.Answer) == "" {
					n.WaitingOnUser = true
				}
			}
		}
	}
	return n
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
