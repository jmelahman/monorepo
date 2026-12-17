package director

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"sort"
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
	// advisory finished-work triage score. A tag already present suppresses
	// the attention score tag so delivered lines are never double-tagged.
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
	key   string
	line  string
	ptyID int64
	score float64
}

type boardNoticeQueue struct {
	items    []queuedNotice
	running  bool
	lastSent map[int64]time.Time
	wake     chan struct{}
	cancel   chan struct{}
}

type noticeCacheKey struct {
	boardID int64
	key     string
}

type cachedNoticeScore struct {
	value  float64
	scored bool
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

	scoreMu    sync.Mutex
	scoreCache map[noticeCacheKey]cachedNoticeScore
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
		scoreCache:       map[noticeCacheKey]cachedNoticeScore{},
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
	score, scored := q.scoreNotice(boardID, key, n, line)
	if scored {
		line = attentionTaggedLine(line, score)
	}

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
			bq.items[i].score = score
			updated = true
			break
		}
	}
	if !updated {
		bq.items = append(bq.items, queuedNotice{key: key, line: line, ptyID: pty, score: score})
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
	if q.decision != nil {
		q.scoreMu.Lock()
		for k := range q.scoreCache {
			if k.boardID == boardID {
				delete(q.scoreCache, k)
			}
		}
		q.scoreMu.Unlock()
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

func (q *noticeQueue) scoreNotice(boardID int64, key string, n WorkerNotice, line string) (float64, bool) {
	if q == nil || q.decision == nil {
		return 0, false
	}
	ck := noticeCacheKey{boardID: boardID, key: key}
	q.scoreMu.Lock()
	if cached, ok := q.scoreCache[ck]; ok {
		q.scoreMu.Unlock()
		return cached.value, cached.scored
	}
	q.scoreMu.Unlock()

	timeout := q.scoreTimeout
	if timeout <= 0 {
		timeout = systemone.DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	res, err := q.decision.Ask(ctx, renderNoticeState(n, line), attentionQuestions())
	score, scored := 0.0, false
	if err != nil {
		log.Printf("director: notice attention score failed for session %d (%s), using arrival order: %v", n.SessionID, n.Slug, err)
	} else if ans, ok := res["attention"]; ok {
		p := ans.Noul
		if !math.IsNaN(p) && !math.IsInf(p, 0) && p >= 0 && p <= 1 {
			score, scored = p, true
		}
	}

	q.scoreMu.Lock()
	if cached, ok := q.scoreCache[ck]; ok {
		q.scoreMu.Unlock()
		return cached.value, cached.scored
	}
	q.scoreCache[ck] = cachedNoticeScore{value: score, scored: scored}
	q.scoreMu.Unlock()
	return score, scored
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

func hasPriorityTag(line string) bool {
	lower := strings.ToLower(line)
	return strings.Contains(lower, "[triage") || strings.Contains(lower, "[attention")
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

func attentionTaggedLine(line string, score float64) string {
	if hasPriorityTag(line) {
		return line
	}
	return fmt.Sprintf("[attention %.2f] %s", score, line)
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
		// Deliver the highest-attention notice first. Sort stable so ties
		// keep arrival order; unscored notices have score 0 and follow higher
		// scored ones, preserving arrival order among themselves.
		sort.SliceStable(bq.items, func(i, j int) bool {
			return bq.items[i].score > bq.items[j].score
		})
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
	n = d.enrichNotice(ctx, boardID, n)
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
