package director

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/modeltext"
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
	// RunID identifies the agent PTY run ($KANBAN_PTY_ID) that produced this
	// notice. A queued notice whose run was stopped or replaced is dropped
	// before delivery.
	RunID   string
	Slug    string
	Title   string // optional ticket title, filled from the store when empty
	State   string // "finished" or "waiting"
	Summary string // optional last line of output
	Harness string // optional worker harness id, filled from the store when empty
	// WaitingOnUser marks a notice that needs a user decision or permission.
	// It is derived from the notice state and ticket when not set explicitly.
	WaitingOnUser    bool
	permissionPrompt string
	permissionScope  string
	// Tag is an optional compact prefix for the rendered line, such as the
	// finished-work triage score; its urgency is also the notice's attention
	// priority.
	Tag string
	// Staff, when set, names a staff agent to deliver the notice to instead
	// of the board's director.
	Staff string
}

const (
	defaultNoticeQuietWindow = 1500 * time.Millisecond
	defaultNoticePoll        = 200 * time.Millisecond
	// dialogHoldPoll is the least wait before retrying a notice that a dialog
	// refused: each try renders the target's screen.
	dialogHoldPoll = time.Second
	// defaultTypingStaleAfter bounds how long a typing count can hold
	// notices once input stops: a count the broker failed to reset (an
	// encoded Enter, a line cleared with Ctrl-W) must not hold them forever.
	defaultTypingStaleAfter = 2 * time.Minute
	// defaultNoticeHoldLog is how long the oldest notice waits before the
	// queue logs why it is held, and then how often it logs again.
	defaultNoticeHoldLog = 5 * time.Minute
	// defaultNoticeForceAfter is how long a notice may be held for a soft
	// reason (output or input not quiet, scoring) before the queue types it
	// anyway: a director whose screen never settles, or whose prompt the
	// broker never recognises, must not hide workers forever.
	defaultNoticeForceAfter = 10 * time.Minute
	maxNoticeStateRunes     = 96
	// MaxNoticeSummaryRunes bounds the single-line summary rendered into a
	// director notice.
	MaxNoticeSummaryRunes = 160
	maxNoticeSummaryRunes = MaxNoticeSummaryRunes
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

// FormatAnswerNotice renders the user's answer to a ticket's question as a
// single line suitable for typing into the director's terminal, e.g.:
//
//	[kanban] answer on pick-a-colour: "Red" (question: Red or blue?)
func FormatAnswerNotice(slug, answer, question string) string {
	var b strings.Builder
	b.WriteString("[kanban] answer on ")
	if s := sanitizeInline(slug, 80); s != "" {
		b.WriteString(s)
	} else {
		b.WriteString("ticket")
	}
	fmt.Fprintf(&b, `: "%s"`, sanitizeInline(answer, maxNoticeSummaryRunes))
	if q := sanitizeInline(question, maxNoticeSummaryRunes); q != "" {
		fmt.Fprintf(&b, " (question: %s)", q)
	}
	return b.String()
}

// FormatDismissedNotice is the line for a dismissed question. It carries no
// quoted answer, so it can't be read as a choice.
func FormatDismissedNotice(slug, reason, question string) string {
	s := sanitizeInline(slug, 80)
	if s == "" {
		s = "ticket"
	}
	line := "[kanban] question dismissed on " + s
	if q := sanitizeInline(question, maxNoticeSummaryRunes); q != "" {
		line += " (question: " + q + ")"
	}
	if r := sanitizeInline(reason, maxNoticeSummaryRunes); r != "" {
		line += " reason: " + r
	}
	return line
}

// sanitizeInline collapses s onto a single printable line and trims it to at
// most maxRunes runes.
func sanitizeInline(s string, maxRunes int) string {
	s = modeltext.Strip(s)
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

// scoringBatchSettle lets concurrent notices arriving in the same millisecond
// burst finish scoring together so they rank by score, without holding ready
// notices behind a slow call.
const scoringBatchSettle = 50 * time.Millisecond

type queuedNotice struct {
	key       string
	line      string
	ptyID     int64
	sessionID int64
	runID     string
	state     string
	score     float64                 // -1 ranks fallback below even a valid zero
	urgent    bool                    // user answers and permission prompts never wait for scoring siblings
	cancel    context.CancelCauseFunc // non-nil while scoring
	deadline  time.Time               // when this item's scoring budget ends
	queued    time.Time               // first enqueue; a replacement keeps it
}

type targetNoticeQueue struct {
	items    []*queuedNotice
	lastSent map[int64]time.Time
	wake     chan struct{}
	cancel   chan struct{}
	// holdLogged is when the queue last logged that its oldest notice was
	// held; zero until it first does.
	holdLogged time.Time
}

// NoticeTriage annotates a pending finish and reports the attention score
// computed from the same decision-model call, when it scored the notice.
type NoticeTriage func(context.Context, WorkerNotice) (WorkerNotice, float64, bool)

func (b *targetNoticeQueue) signal() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

func (item *queuedNotice) stopScoring() {
	if item.cancel != nil {
		item.cancel(context.Canceled)
		item.cancel = nil
	}
}

func (item *queuedNotice) expireScoring() {
	if item.cancel != nil {
		item.cancel(context.DeadlineExceeded)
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
	typingStaleAfter time.Duration
	holdLogAfter     time.Duration
	forceAfter       time.Duration
	now              func() time.Time

	// decision optionally scores each notice for how much the director needs
	// to see it now. Nil keeps arrival order and leaves lines unchanged.
	decision            systemone.Asker
	permission          systemone.Asker
	permissionThreshold float64
	scoreTimeout        time.Duration
	// runID optionally returns the active $KANBAN_PTY_ID marker for a session
	// so notices from a replaced agent run are dropped before delivery.
	runID func(sessionID int64) (string, bool)
	// onDrop and onDelivered report when a pending line leaves the queue
	// undelivered (Clear, agent stopped, send error) or after SendAgent succeeds.
	// Called without holding mu.
	onDrop      func(key string)
	onDelivered func(key string)

	mu sync.Mutex
	// targets keys one queue per destination PTY: the board's director
	// (ptyID) or one of its staff agents. An unready target never delays
	// another target's notices.
	targets map[int64]*targetNoticeQueue

	slots chan struct{}
}

func newNoticeQueue(io AgentIO) *noticeQueue {
	return &noticeQueue{
		io:               io,
		quietWindow:      defaultNoticeQuietWindow,
		inputQuietWindow: defaultNoticeQuietWindow,
		pollInterval:     defaultNoticePoll,
		typingStaleAfter: defaultTypingStaleAfter,
		holdLogAfter:     defaultNoticeHoldLog,
		forceAfter:       defaultNoticeForceAfter,
		now:              time.Now,
		scoreTimeout:     systemone.DefaultTimeout,
		targets:          map[int64]*targetNoticeQueue{},
		slots:            make(chan struct{}, 8),
	}
}

func (q *noticeQueue) Enqueue(boardID int64, n WorkerNotice) {
	q.enqueue(ptyID(boardID), n, nil)
}

func (q *noticeQueue) enqueue(pty int64, n WorkerNotice, triage NoticeTriage) {
	if q == nil || q.io == nil {
		return
	}
	key := fmt.Sprintf("%d:%d:%s", pty, n.SessionID, n.State)
	item := &queuedNotice{
		key:       key,
		line:      FormatNotice(n),
		ptyID:     pty,
		sessionID: n.SessionID,
		runID:     n.RunID,
		state:     n.State,
		score:     -1,
		urgent:    n.WaitingOnUser || n.permissionPrompt != "",
	}

	q.mu.Lock()
	tq := q.insertLocked(pty, item)
	if q.decision != nil || triage != nil || (q.permission != nil && n.permissionPrompt != "") {
		select {
		case q.slots <- struct{}{}:
			timeout := q.scoreTimeout
			if timeout <= 0 {
				timeout = systemone.DefaultTimeout
			}
			item.deadline = time.Now().Add(timeout)
			dlCtx, dlCancel := context.WithDeadline(context.Background(), item.deadline)
			ctx, cancelCause := context.WithCancelCause(dlCtx)
			item.cancel = func(cause error) {
				cancelCause(cause)
				dlCancel()
			}
			go q.scoreNotice(ctx, tq, item, n, triage)
		default: // Saturated: leave the notice in the queue unscored.
		}
	}
	q.startLocked(pty, tq)
	q.mu.Unlock()
}

// enqueueLine queues a pre-rendered line, such as a check-in, for the target
// PTY. A pending line with the same key is replaced in place. It is never
// scored: any decision-model annotation is already in the line.
func (q *noticeQueue) enqueueLine(pty int64, key, line string) {
	q.enqueueLinePriority(pty, key, line, false)
}

func (q *noticeQueue) enqueueUrgentLine(pty int64, key, line string) {
	q.enqueueLinePriority(pty, key, line, true)
}

func (q *noticeQueue) enqueueLinePriority(pty int64, key, line string, urgent bool) {
	if q == nil || q.io == nil {
		return
	}
	q.mu.Lock()
	tq := q.insertLocked(pty, &queuedNotice{key: key, line: line, ptyID: pty, score: -1, urgent: urgent})
	q.startLocked(pty, tq)
	q.mu.Unlock()
}

// insertLocked adds item to the target's queue, replacing a pending item
// with the same key in place so fallback and tied scores retain original
// FIFO order. Caller holds q.mu.
func (q *noticeQueue) insertLocked(pty int64, item *queuedNotice) *targetNoticeQueue {
	tq := q.targets[pty]
	if tq == nil {
		tq = &targetNoticeQueue{wake: make(chan struct{}, 1), lastSent: map[int64]time.Time{}}
		q.targets[pty] = tq
	}
	i := slices.IndexFunc(tq.items, func(old *queuedNotice) bool { return old.key == item.key })
	if i < 0 {
		item.queued = q.now()
		tq.items = append(tq.items, item)
	} else {
		tq.items[i].stopScoring()
		item.queued = tq.items[i].queued
		tq.items[i] = item
	}
	return tq
}

// startLocked starts the target's flush loop, or wakes it. Caller holds q.mu.
func (q *noticeQueue) startLocked(pty int64, tq *targetNoticeQueue) {
	if tq.cancel == nil {
		tq.cancel = make(chan struct{})
		go q.flushLoop(pty, tq)
	} else {
		tq.signal()
	}
}

// Clear drops the board director's pending notices, leaving each staff
// target's own queue untouched.
func (q *noticeQueue) Clear(boardID int64) {
	q.clearTarget(ptyID(boardID))
}

func (q *noticeQueue) clearTarget(target int64) {
	if q == nil {
		return
	}
	var dropped []string
	q.mu.Lock()
	if tq := q.targets[target]; tq != nil {
		close(tq.cancel)
		for _, item := range tq.items {
			item.stopScoring()
			dropped = append(dropped, item.key)
		}
		tq.items = nil
		delete(q.targets, target)
	}
	onDrop := q.onDrop
	q.mu.Unlock()
	if onDrop != nil {
		for _, key := range dropped {
			onDrop(key)
		}
	}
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

func (q *noticeQueue) scoreNotice(ctx context.Context, tq *targetNoticeQueue, item *queuedNotice, n WorkerNotice, triage NoticeTriage) {
	defer func() { <-q.slots }()
	applied := false
	score := -1.0
	var permissionTrace *systemone.Trace
	permissionTagged := false
	var attentionTrace *systemone.Trace
	attentionScored := false
	line := FormatNotice(n)
	if ctx.Err() == nil {
		if q.permission != nil && n.permissionPrompt != "" {
			permissionTrace = noticeTrace(q, tq, item, n)
			originalTag := n.Tag
			n = q.classifyPermission(ctx, permissionTrace, n)
			permissionTagged = n.Tag != originalTag
		}
		if triage != nil {
			var scored bool
			n, score, scored = triage(ctx, n)
			if !scored {
				score = -1
			}
			// Keep successful triage even if the deadline passes afterwards.
			q.mu.Lock()
			if item.cancel != nil && ctx.Err() == nil {
				item.line = FormatNotice(n)
			}
			q.mu.Unlock()
		}
		line = FormatNotice(n)
		if n.permissionPrompt == "" && score < 0 && q.decision != nil && ctx.Err() == nil {
			attentionTrace = noticeTrace(q, tq, item, n)
			res, err := q.decision.Ask(systemone.WithTrace(ctx, attentionTrace), renderNoticeState(n, line), attentionQuestions())
			if err != nil {
				log.Printf("director: notice attention score failed for session %d (%s), using arrival order: %v", n.SessionID, n.Slug, err)
			} else if ans, ok := res["attention"]; ok && ans.Type == systemone.KindNoul && ans.Noul >= 0 && ans.Noul <= 1 {
				score = ans.Noul
				line = fmt.Sprintf("[attention %.2f] %s", score, line)
				attentionScored = true
			}
		}
	}
	q.mu.Lock()
	if item.cancel != nil {
		// Replacement, timeout and Clear revoke this particular item's result;
		// errors and timeouts still release the notice immediately.
		if ctx.Err() == nil {
			item.line, item.score = line, score
			applied = true
		}
		item.stopScoring()
		tq.signal()
	}
	q.mu.Unlock()
	if applied && attentionScored {
		attentionTrace.Applied("")
	}
	if applied && permissionTagged {
		permissionTrace.Applied("")
	}
}

// noticeTrace identifies a notice-attention call for decision_calls: the
// board (for a director target), the ticket slug, and the target queue's
// depth at scoring time.
func noticeTrace(q *noticeQueue, tq *targetNoticeQueue, item *queuedNotice, n WorkerNotice) *systemone.Trace {
	q.mu.Lock()
	depth := len(tq.items)
	q.mu.Unlock()
	t := &systemone.Trace{Subject: n.Slug, QueueDepth: &depth}
	if item.ptyID < 0 {
		t.BoardID = -item.ptyID
	}
	if t.Subject == "" {
		t.Subject = fmt.Sprintf("session %d", n.SessionID)
	}
	return t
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
	return q.pendingTarget(ptyID(boardID))
}

func (q *noticeQueue) pendingTarget(target int64) int {
	if q == nil {
		return 0
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if tq := q.targets[target]; tq != nil {
		return len(tq.items)
	}
	return 0
}

// pendingKey reports whether any target has a pending notice with key.
func (q *noticeQueue) pendingKey(key string) bool {
	if q == nil {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, tq := range q.targets {
		for _, item := range tq.items {
			if item.key == key {
				return true
			}
		}
	}
	return false
}

// deleteKey removes any pending notice with key from all targets.
func (q *noticeQueue) deleteKey(key string) {
	if q == nil {
		return
	}
	q.mu.Lock()
	q.deleteKeyLocked(key, 0)
	q.mu.Unlock()
}

// dropMatching removes every pending notice across all targets for which match
// returns true, cancelling any in-flight scoring and closing empty target loops.
func (q *noticeQueue) dropMatching(match func(*queuedNotice) bool) {
	if q == nil {
		return
	}
	q.mu.Lock()
	for target, tq := range q.targets {
		kept := tq.items[:0]
		for _, item := range tq.items {
			if match(item) {
				item.stopScoring()
				continue
			}
			kept = append(kept, item)
		}
		if len(kept) == len(tq.items) {
			continue
		}
		clear(tq.items[len(kept):])
		tq.items = kept
		if len(tq.items) == 0 {
			close(tq.cancel)
			delete(q.targets, target)
		}
	}
	q.mu.Unlock()
}

// isRunReplaced reports whether item belongs to an agent run that has been
// replaced by a different running agent on the same session. A session with no
// running agent returns false so a real finish emitted just before an
// unrequested exit is still delivered.
func (q *noticeQueue) isRunReplaced(item *queuedNotice) bool {
	if q == nil || q.runID == nil || item.sessionID == 0 || item.runID == "" {
		return false
	}
	active, running := q.runID(item.sessionID)
	return running && active != item.runID
}

// DropSession removes all pending worker notices for sessionID across all
// targets.
func (q *noticeQueue) DropSession(sessionID int64) {
	if sessionID == 0 {
		return
	}
	q.dropMatching(func(item *queuedNotice) bool {
		return item.sessionID == sessionID
	})
}

// DropStaleSession removes pending worker notices for sessionID whose run ID
// does not match currentRunID. Notices without a run ID are also removed when
// currentRunID is non-empty, since a new agent run has started.
func (q *noticeQueue) DropStaleSession(sessionID int64, currentRunID string) {
	if sessionID == 0 {
		return
	}
	q.dropMatching(func(item *queuedNotice) bool {
		return item.sessionID == sessionID && (currentRunID == "" || item.runID != currentRunID)
	})
}

// IsAutoReviewNoticeState reports whether a notice state is an auto-review
// outcome.
func IsAutoReviewNoticeState(state string) bool {
	return strings.HasPrefix(state, "finished (auto-review")
}

// DropAutoReview removes pending auto-review notices for sessionID across all
// targets.
func (q *noticeQueue) DropAutoReview(sessionID int64) {
	if sessionID == 0 {
		return
	}
	q.dropMatching(func(item *queuedNotice) bool {
		return item.sessionID == sessionID && IsAutoReviewNoticeState(item.state)
	})
}

// DropWorkerNotices cancels and removes all pending worker notices for
// sessionID across all director and staff queues.
func (d *Director) DropWorkerNotices(sessionID int64) {
	if d == nil || d.notices == nil {
		return
	}
	d.notices.DropSession(sessionID)
}

// DropStaleWorkerNotices cancels and removes pending worker notices for
// sessionID that do not belong to currentRunID.
func (d *Director) DropStaleWorkerNotices(sessionID int64, currentRunID string) {
	if d == nil || d.notices == nil {
		return
	}
	d.notices.DropStaleSession(sessionID, currentRunID)
}

// DropAutoReviewNotices cancels and removes pending auto-review notices for
// sessionID across all director and staff queues.
func (d *Director) DropAutoReviewNotices(sessionID int64) {
	if d == nil || d.notices == nil {
		return
	}
	d.notices.DropAutoReview(sessionID)
}

// replaceLine replaces any pending notice with key, removing it from other
// targets if routing changed, and keeping its queued position on pty.
func (q *noticeQueue) replaceLine(pty int64, key, line string) {
	if q == nil || q.io == nil {
		return
	}
	q.mu.Lock()
	q.deleteKeyLocked(key, pty)
	tq := q.insertLocked(pty, &queuedNotice{key: key, line: line, ptyID: pty, score: -1})
	q.startLocked(pty, tq)
	q.mu.Unlock()
}

// deleteKeyLocked removes pending notices with key from every target except
// keepTarget (0 removes from all targets). Caller holds q.mu.
func (q *noticeQueue) deleteKeyLocked(key string, keepTarget int64) {
	for target, tq := range q.targets {
		if keepTarget != 0 && target == keepTarget {
			continue
		}
		i := slices.IndexFunc(tq.items, func(n *queuedNotice) bool { return n.key == key })
		if i < 0 {
			continue
		}
		tq.items[i].stopScoring()
		tq.items = slices.Delete(tq.items, i, i+1)
		if len(tq.items) == 0 {
			close(tq.cancel)
			delete(q.targets, target)
		}
	}
}

// PendingStats reports how many notices wait for the board's director and
// when the oldest of them was first queued (zero when none wait).
func (q *noticeQueue) PendingStats(boardID int64) (int, time.Time) {
	if q == nil {
		return 0, time.Time{}
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	tq := q.targets[ptyID(boardID)]
	if tq == nil {
		return 0, time.Time{}
	}
	return len(tq.items), tq.oldestLocked()
}

// oldestLocked returns the earliest queued time among pending items. Caller
// holds q.mu.
func (b *targetNoticeQueue) oldestLocked() time.Time {
	var oldest time.Time
	for _, item := range b.items {
		if oldest.IsZero() || item.queued.Before(oldest) {
			oldest = item.queued
		}
	}
	return oldest
}

// holdReason says why a notice can't be typed into the agent now, or ""
// when it can.
func (q *noticeQueue) holdReason(act session.AgentActivity, lastSent time.Time) string {
	if !act.Running {
		return "agent not running"
	}
	if !act.HasOutput {
		return "agent has no output yet"
	}
	now := q.now()
	// A typing count goes stale once input has been quiet past the bound:
	// the broker only estimates it, and a missed reset must not hold
	// notices for as long as a client stays attached.
	if act.UserTyping && (act.LastInput.IsZero() || now.Sub(act.LastInput) < q.typingStaleAfter) {
		return "user typing"
	}
	if act.LastOutput.IsZero() || now.Sub(act.LastOutput) < q.quietWindow {
		return "output not quiet"
	}
	if !act.LastInput.IsZero() && now.Sub(act.LastInput) < q.inputQuietWindow {
		return "input not quiet"
	}
	if !lastSent.IsZero() && now.Sub(lastSent) < q.quietWindow {
		return "previous notice just sent"
	}
	return ""
}

// forceDue reports whether a held notice has waited long enough to be typed
// despite a soft hold. A live typing count is never overridden (it already
// goes stale on its own), an agent that hasn't drawn its first screen may not
// be reading input yet, and a notice for an agent that isn't running is
// dropped, not forced.
func (q *noticeQueue) forceDue(act session.AgentActivity, reason string, item *queuedNotice) bool {
	if q.forceAfter <= 0 || reason == "" || !act.Running || !act.HasOutput || reason == "user typing" {
		return false
	}
	return q.now().Sub(item.queued) >= q.forceAfter
}

// logHoldLocked logs once the oldest pending notice has waited past
// holdLogAfter, and again each holdLogAfter after, so a stall shows in the
// journal with its reason. Caller holds q.mu.
func (q *noticeQueue) logHoldLocked(target int64, tq *targetNoticeQueue, reason string) {
	if q.holdLogAfter <= 0 {
		return
	}
	now := q.now()
	oldest := tq.oldestLocked()
	if oldest.IsZero() || now.Sub(oldest) < q.holdLogAfter {
		return
	}
	if !tq.holdLogged.IsZero() && now.Sub(tq.holdLogged) < q.holdLogAfter {
		return
	}
	tq.holdLogged = now
	log.Printf("director notices: %d held for pty %d, oldest %s: %s",
		len(tq.items), target, now.Sub(oldest).Round(time.Second), reason)
}

// next picks the highest-scored ready notice without blocking on other notices
// whose decision-model calls are still in flight, so a slow call never delays
// user answers, permission prompts, or other ready notices. A tiny batchSettle
// window lets notices arriving in the same millisecond burst finish together so
// they still rank by score. Any scoring item past its own deadline is released
// unscored. When no item can be sent yet, next returns nil and the next wakeup
// time.
func (b *targetNoticeQueue) next(now time.Time, batchSettle time.Duration) (*queuedNotice, time.Time) {
	var best, bestUrgent *queuedNotice
	var soonest, youngSibling time.Time
	for _, item := range b.items {
		if item.cancel != nil {
			if !item.deadline.IsZero() && !now.Before(item.deadline) {
				item.expireScoring()
			} else {
				if !item.deadline.IsZero() && (soonest.IsZero() || item.deadline.Before(soonest)) {
					soonest = item.deadline
				}
				if batchSettle > 0 && !item.queued.IsZero() {
					settleAt := item.queued.Add(batchSettle)
					if now.Before(settleAt) && (youngSibling.IsZero() || settleAt.Before(youngSibling)) {
						youngSibling = settleAt
					}
				}
				continue
			}
		}
		if item.urgent && (bestUrgent == nil || item.score > bestUrgent.score) {
			bestUrgent = item
		}
		if best == nil || item.score > best.score {
			best = item
		}
	}
	if bestUrgent != nil {
		return bestUrgent, time.Time{}
	}
	if best != nil {
		if !youngSibling.IsZero() {
			wake := youngSibling
			if !soonest.IsZero() && soonest.Before(wake) {
				wake = soonest
			}
			return nil, wake
		}
		return best, time.Time{}
	}
	return nil, soonest
}

func (q *noticeQueue) batchSettleWindow() time.Duration {
	if q.scoreTimeout > 0 && q.scoreTimeout < scoringBatchSettle {
		return q.scoreTimeout
	}
	return scoringBatchSettle
}

func scoringDelay(soonest time.Time, fallback time.Duration) time.Duration {
	if soonest.IsZero() {
		return fallback
	}
	return max(time.Until(soonest), 0)
}

func (q *noticeQueue) flushLoop(target int64, tq *targetNoticeQueue) {
	for {
		q.mu.Lock()
		if q.targets[target] != tq {
			q.mu.Unlock()
			return
		}
		if len(tq.items) == 0 {
			delete(q.targets, target)
			q.mu.Unlock()
			return
		}
		item, soonest := tq.next(time.Now(), q.batchSettleWindow())
		delay := q.pollInterval
		if item == nil {
			delay = scoringDelay(soonest, q.pollInterval)
			q.logHoldLocked(target, tq, "scoring")
			q.mu.Unlock()
		} else {
			lastSent := tq.lastSent[item.ptyID]
			q.mu.Unlock()
			if q.dropIfReplaced(target, tq, item) {
				continue
			}
			act := q.io.AgentActivity(item.ptyID)
			reason := q.holdReason(act, lastSent)
			if q.forceDue(act, reason, item) {
				log.Printf("director notices: delivering %q to pty %d after %s held (%s)",
					item.key, item.ptyID, q.now().Sub(item.queued).Round(time.Second), reason)
				reason = ""
			}
			if !act.Running || reason == "" {
				if q.dropIfReplaced(target, tq, item) {
					continue
				}
				q.mu.Lock()
				cand, _ := tq.next(time.Now(), q.batchSettleWindow())
				if q.targets[target] != tq || cand != item {
					q.mu.Unlock()
					continue
				}
				i := slices.Index(tq.items, item)
				tq.items = slices.Delete(tq.items, i, i+1)
				if act.Running {
					tq.lastSent[item.ptyID] = q.now()
				}
				q.mu.Unlock()
				if !act.Running {
					log.Printf("director notices: dropped %q for pty %d: agent not running", item.key, item.ptyID)
					if q.onDrop != nil {
						q.onDrop(item.key)
					}
					continue
				}
				err := q.io.SendAgent(item.ptyID, item.line)
				if errors.Is(err, session.ErrPermissionPrompt) {
					q.requeue(target, tq, item, i, lastSent)
					delay = max(q.pollInterval, dialogHoldPoll)
					goto wait
				}
				if err != nil {
					log.Printf("director notices: send %q to pty %d: %v", item.key, item.ptyID, err)
					if q.onDrop != nil {
						q.onDrop(item.key)
					}
				} else if q.onDelivered != nil {
					q.onDelivered(item.key)
				}
				continue
			}
			q.mu.Lock()
			if q.targets[target] == tq {
				q.logHoldLocked(target, tq, reason)
			}
			q.mu.Unlock()
		}
	wait:
		timer := time.NewTimer(delay)
		select {
		case <-tq.cancel:
			timer.Stop()
			return
		case <-tq.wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (q *noticeQueue) dropIfReplaced(target int64, tq *targetNoticeQueue, item *queuedNotice) bool {
	if !q.isRunReplaced(item) {
		return false
	}
	q.mu.Lock()
	if q.targets[target] == tq {
		if i := slices.Index(tq.items, item); i >= 0 {
			tq.items[i].stopScoring()
			tq.items = slices.Delete(tq.items, i, i+1)
		}
	}
	q.mu.Unlock()
	log.Printf("director notices: dropped %q for pty %d: agent run %s was replaced", item.key, item.ptyID, item.runID)
	return true
}

// requeue puts back a notice that a dialog refused, at position i, so it is
// typed once the dialog closes. A newer notice under the same key replaces it
// but keeps its age.
func (q *noticeQueue) requeue(target int64, tq *targetNoticeQueue, item *queuedNotice, i int, lastSent time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.targets[target] != tq {
		return // cleared while the send was in progress
	}
	tq.lastSent[item.ptyID] = lastSent
	if j := slices.IndexFunc(tq.items, func(n *queuedNotice) bool { return n.key == item.key }); j >= 0 {
		tq.items[j].queued = item.queued
	} else {
		tq.items = slices.Insert(tq.items, min(i, len(tq.items)), item)
	}
	q.logHoldLocked(target, tq, "permission prompt or dialog showing")
}

// NotifyAnswer queues a one-line notice for the director that manages boardID
// when the user answers a ticket's question. It honours director.notify and
// routes a project board's answer to the repo-root director like worker
// notices. It reports whether a notice was queued.
func (d *Director) NotifyAnswer(ctx context.Context, boardID int64, slug, answer, question string) bool {
	if d == nil || d.notices == nil {
		return false
	}
	target, why := d.routeNotice(ctx, boardID)
	if target == 0 {
		log.Printf("director notices: board %d: answer on %s not delivered: %s", boardID, slug, why)
		return false
	}
	key := fmt.Sprintf("answer:%s:%d", slug, answerNoticeSeq.Add(1))
	d.notices.enqueueUrgentLine(ptyID(target), key, FormatAnswerNotice(slug, answer, question))
	return true
}

// NotifyDismissed is NotifyAnswer for a question the user closed without
// answering it.
func (d *Director) NotifyDismissed(ctx context.Context, boardID int64, slug, reason, question string) bool {
	if d == nil || d.notices == nil {
		return false
	}
	target, why := d.routeNotice(ctx, boardID)
	if target == 0 {
		log.Printf("director notices: board %d: dismissal on %s not delivered: %s", boardID, slug, why)
		return false
	}
	key := fmt.Sprintf("dismiss:%s:%d", slug, answerNoticeSeq.Add(1))
	d.notices.enqueueUrgentLine(ptyID(target), key, FormatDismissedNotice(slug, reason, question))
	return true
}

// answerNoticeSeq gives each answer notice its own queue key so two answers
// waiting for the same director are both delivered instead of replacing one
// another.
var answerNoticeSeq atomic.Uint64

// NotifyModelMismatch queues a one-line notice for the director that manages
// boardID when a session reports running a different model than configured.
// It honours director.notify and routes a project board's notice to the
// repo-root director like other worker notices.
func (d *Director) NotifyModelMismatch(ctx context.Context, boardID, sessionID int64, slug, requested, observed string) bool {
	if d == nil || d.notices == nil {
		return false
	}
	target, why := d.routeNotice(ctx, boardID)
	if target == 0 {
		log.Printf("director notices: board %d: session %d model mismatch not delivered: %s", boardID, sessionID, why)
		return false
	}
	key := fmt.Sprintf("model-mismatch:%d:%d:%s", boardID, sessionID, observed)
	label := fmt.Sprintf("session %d", sessionID)
	if s := sanitizeInline(slug, 80); s != "" {
		label = fmt.Sprintf("session %d (%s)", sessionID, s)
	}
	line := fmt.Sprintf("[kanban] %s model mismatch: requested %s, running %s",
		label, sanitizeInline(requested, 120), sanitizeInline(observed, 120))
	d.notices.enqueueLine(ptyID(target), key, line)
	return true
}

// NotifyAutoReviewWarning queues a one-line notice for the director that
// manages boardID when automatic review runs the same model or model family as
// the worker. It honours director.notify and routes a project board's notice
// to the repo-root director like other worker notices.
func (d *Director) NotifyAutoReviewWarning(ctx context.Context, boardID, sessionID int64, slug, warning string) bool {
	if d == nil || d.notices == nil {
		return false
	}
	target, why := d.routeNotice(ctx, boardID)
	if target == 0 {
		log.Printf("director notices: board %d: session %d auto-review warning not delivered: %s", boardID, sessionID, why)
		return false
	}
	key := fmt.Sprintf("auto-review-warning:%d:%d:%s", boardID, sessionID, warning)
	label := fmt.Sprintf("session %d", sessionID)
	if s := sanitizeInline(slug, 80); s != "" {
		label = fmt.Sprintf("session %d (%s)", sessionID, s)
	}
	line := fmt.Sprintf("[kanban] %s auto-review warning: %s", label, sanitizeInline(warning, maxNoticeSummaryRunes))
	d.notices.enqueueLine(ptyID(target), key, line)
	return true
}

// NotifyJobMemoryWait queues a one-line notice for the director that manages
// boardID when a queued job has been held for memory past the wait threshold.
// It honours director.notify and routes a project board's notice to the
// repo-root director like other notices.
func (d *Director) NotifyJobMemoryWait(ctx context.Context, boardID, jobID int64, name, resource, waitReason string, waited time.Duration) bool {
	if d == nil || d.notices == nil {
		return false
	}
	target, why := d.routeNotice(ctx, boardID)
	if target == 0 {
		log.Printf("director notices: board %d: job %d memory wait not delivered: %s", boardID, jobID, why)
		return false
	}
	key := fmt.Sprintf("job-memory:%d", jobID)
	label := fmt.Sprintf("job %d", jobID)
	if n := sanitizeInline(name, 80); n != "" {
		label = fmt.Sprintf("job %d (%s)", jobID, n)
	}
	if r := sanitizeInline(resource, 40); r != "" {
		label += " [" + r + "]"
	}
	line := fmt.Sprintf("[kanban] %s held for %s: %s",
		label, formatWaitDuration(waited), sanitizeInline(waitReason, maxNoticeSummaryRunes))
	d.notices.enqueueLine(ptyID(target), key, line)
	return true
}

// NotifyJobOverrun queues one line for the director that manages boardID when a
// running job is far past its expected time while others wait for its
// resource. It honours director.notify and routes like other notices.
func (d *Director) NotifyJobOverrun(ctx context.Context, boardID, jobID int64, line string) bool {
	if d == nil || d.notices == nil {
		return false
	}
	target, why := d.routeNotice(ctx, boardID)
	if target == 0 {
		log.Printf("director notices: board %d: job %d overrun not delivered: %s", boardID, jobID, why)
		return false
	}
	d.notices.enqueueLine(ptyID(target), fmt.Sprintf("job-overrun:%d", jobID), line)
	return true
}

func formatWaitDuration(d time.Duration) string {
	if d >= time.Minute {
		return strings.TrimSuffix(d.Round(time.Minute).String(), "0s")
	}
	return d.Round(time.Second).String()
}

// NotifyWorker queues a one-line notice for the director running boardID (or
// its repo-root director in a monorepo) when director notifications are
// enabled for that board and the director is running. It reports whether a
// notice was queued.
func (d *Director) NotifyWorker(ctx context.Context, boardID int64, n WorkerNotice) bool {
	return d.NotifyWorkerWithTriage(ctx, boardID, n, nil)
}

// NotifyWorkerWithTriage reserves the delivery position before running optional
// finished-work triage under the same deadline as attention scoring. A scored
// triage notice reuses its urgency as the attention score, so no second model
// call is made for it.
func (d *Director) NotifyWorkerWithTriage(ctx context.Context, boardID int64, n WorkerNotice, triage NoticeTriage) bool {
	if d == nil || d.notices == nil {
		return false
	}
	n = d.enrichNotice(ctx, boardID, n)
	if n.Staff != "" {
		pty, ok := d.staffPTY(ctx, boardID, n.Staff)
		if !ok || d.notices.io == nil || !d.notices.io.AgentActivity(pty).Running {
			log.Printf("director notices: board %d: session %d %s not delivered: staff %q not running", boardID, n.SessionID, n.State, n.Staff)
			return false
		}
		d.notices.enqueue(pty, n, triage)
		return true
	}
	target, why := d.routeNotice(ctx, boardID)
	if target == 0 {
		log.Printf("director notices: board %d: session %d %s not delivered: %s", boardID, n.SessionID, n.State, why)
		return false
	}
	if d.notices.permission != nil && d.cfg.Sessions != nil && n.State == "waiting" && triage == nil {
		if raw, cols, rows, err := d.cfg.Sessions.AgentScreenSize(n.SessionID); err == nil {
			n.permissionPrompt = session.PermissionPromptText(raw, int(cols), int(rows))
		}
	}
	d.notices.enqueue(ptyID(target), n, triage)
	if strings.HasPrefix(n.State, "finished") {
		d.notifyIdleCapacity(ctx, boardID, target)
	}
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
	if d.notices.permission != nil && n.State == "waiting" {
		n.permissionScope = ticket.Body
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

// notifyTarget is the board whose director receives boardID's worker
// notices and check-ins, or 0 when none does.
func (d *Director) notifyTarget(ctx context.Context, boardID int64) int64 {
	target, _ := d.routeNotice(ctx, boardID)
	return target
}

// routeNotice picks the director for boardID's notices: the board's own
// running director when it takes notices, else, for a monorepo project
// board, the running repo-root director that also directs it. A project
// board's own director with notify merely unset (interactive mode) doesn't
// swallow its notices; only an explicit notify = false on the project
// board stops them reaching the root. When it returns 0, why says why.
func (d *Director) routeNotice(ctx context.Context, boardID int64) (int64, string) {
	own := d.Limits(ctx, boardID)
	ownRunning := d.agentRunning(boardID)
	if ownRunning && own.NotifyEnabled() {
		return boardID, ""
	}
	why := "no director running"
	if ownRunning {
		why = "director notify is off (set director.notify = true)"
	}
	if d.cfg.Store == nil {
		return 0, why
	}
	b, err := d.cfg.Store.GetBoard(ctx, boardID)
	if err != nil {
		return 0, fmt.Sprintf("%s; load board: %v", why, err)
	}
	if b.ProjectDir == "" {
		return 0, why
	}
	if own.Notify != nil && !*own.Notify {
		return 0, "project board sets director.notify = false"
	}
	all, err := d.cfg.Store.ListBoards(ctx)
	if err != nil {
		return 0, fmt.Sprintf("%s; list boards: %v", why, err)
	}
	for _, o := range all {
		if o.RepoPath != b.RepoPath || o.ProjectDir != "" || o.Kind != "" || !d.agentRunning(o.ID) {
			continue
		}
		if d.Limits(ctx, o.ID).NotifyEnabled() {
			return o.ID, ""
		}
		return 0, fmt.Sprintf("%s, and repo-root board %d's director notify is off", why, o.ID)
	}
	return 0, why + ", and no repo-root director is running"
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
