package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/session"
)

// autoReviewState is the per-session auto-review bookkeeping: how many review
// rounds the current work cycle has used, the review running now (if any), and
// whether a final outcome was already delivered for this work cycle.
type autoReviewState struct {
	round        int
	active       *autoReviewRun
	awaitingFix  bool
	awaitingHead string
	settled      bool
	settledHead  string
}

// autoReviewRun is one round of automatic peer review.
type autoReviewRun struct {
	sessionID      int64
	runID          string
	ticketID       int64
	boardID        int64
	slug           string
	round          int
	maxRounds      int
	reviewer       string
	model          string
	usedFallback   bool
	fallbackReason string
	warning        string
	timeout        time.Duration
	head           string
	ctx            context.Context
	cancel         context.CancelFunc

	// Per-run measurements, written and read only by the runAutoReview
	// goroutine, and recorded in the ticket note.
	promptBytes int
	diffLines   int
	attempts    int
	duration    time.Duration
}

const (
	// autoReviewSendBackCap bounds the findings typed back into the worker
	// session, so a reviewer transcript cannot flood the worker's context.
	autoReviewSendBackCap = 4096
	// autoReviewTimeoutAttempts is how many times one round runs the reviewer
	// when it times out. A retry stays in the same round, so a hung reviewer
	// does not use up max_rounds.
	autoReviewTimeoutAttempts = 2
	// autoReviewTimeoutDiffLines is the diff size the configured timeout
	// covers; larger diffs scale it proportionally, up to
	// autoReviewMaxTimeoutScale times (and never past MaxAutoReviewTimeout).
	autoReviewTimeoutDiffLines = 1000
	autoReviewMaxTimeoutScale  = 3
)

type autoReviewOutcome struct {
	verdict       string // db.VerdictApproved and so on
	reason        string // why changes are needed, when the reviewer said
	noteText      string
	feedSummary   string
	noticeState   string
	noticeSummary string
}

// isSessionReviewing reports whether an automatic review is running for the
// session right now.
func (h *handlers) isSessionReviewing(sessionID int64) bool {
	h.reviewMu.Lock()
	defer h.reviewMu.Unlock()
	st := h.autoReviews[sessionID]
	return st != nil && st.active != nil
}

// sessionViewStatus returns the status API clients should see. The database
// keeps the worker's status idle while auto-review runs; reviewing is an API
// overlay that ends with the review.
func (h *handlers) sessionViewStatus(sess *db.Session) string {
	if sess != nil && h.isSessionReviewing(sess.ID) {
		return db.SessionStatusReviewing
	}
	if sess == nil {
		return ""
	}
	return sess.Status
}

// sessionActivityInfo returns live activity with the reviewing overlay.
func (h *handlers) sessionActivityInfo(sess *db.Session) session.ActivityInfo {
	status := h.sessionViewStatus(sess)
	if h.sessions == nil {
		return session.ClassifyActivity(time.Now().UTC(), false, status, "", time.Time{}, time.Time{}, nil)
	}
	return h.sessions.SessionActivity(sess.ID, status)
}

// beginAutoReviewLocked decides whether a finished worker report starts an
// auto-review, starts its bookkeeping, and returns the run to launch. The
// second result is true when the finished report must be suppressed from the
// director/feed (either because a review just started or one is already
// running). Caller holds activityMu.
func (h *handlers) beginAutoReviewLocked(ctx context.Context, sess *db.Session) (*autoReviewRun, bool) {
	if h.paused() {
		return nil, false
	}
	ticket, err := h.store.GetTicket(ctx, sess.TicketID)
	if err != nil || ticket == nil || ticket.ArchivedAt != nil {
		return nil, false
	}
	b, err := h.store.GetBoard(ctx, ticket.BoardID)
	if err != nil || b == nil {
		return nil, false
	}
	settings := h.directorLimits(ctx, b.ID).AutoReviewSettings()
	if !settings.Enabled {
		return nil, false
	}
	repoPath := session.ResolvePaths(b, nil).RepoPath
	harnessID := sess.Harness
	if id, running := h.sessions.AgentHarness(sess.ID); running && id != "" {
		harnessID = id
	} else if harnessID == "" || !harness.IsKnown(harnessID) {
		harnessID = harness.ForSession(sess.Harness, repoPath).ID
	}
	if !settings.ShouldAutoReview(harnessID) {
		return nil, false
	}
	if !h.branchHasWork(b, sess) {
		return nil, false
	}
	head := sessionBranchHead(ctx, b, sess)
	runID, _ := h.sessions.AgentMarker(sess.ID)
	defaultOpencodeModel, _ := h.requestedOpenCodeModel(ctx, b)
	workerModel := h.autoReviewWorkerModel(ctx, b, sess, harnessID, defaultOpencodeModel)
	choice := selectAutoReviewer(settings, harnessID, workerModel, defaultOpencodeModel)

	h.reviewMu.Lock()
	defer h.reviewMu.Unlock()
	if h.autoReviews == nil {
		h.autoReviews = map[int64]*autoReviewState{}
	}
	st := h.autoReviews[sess.ID]
	if st != nil && st.active != nil {
		// A repeated finished hook while review runs: don't wake the director
		// or start a second reviewer.
		return nil, true
	}
	if st != nil && st.awaitingFix {
		if head != "" && head != st.awaitingHead {
			// The worker committed a new HEAD; the fix round can proceed.
			st.awaitingFix = false
			st.awaitingHead = ""
		} else {
			// Duplicate finished before the worker changed HEAD: suppress it
			// rather than burning the next review round on the same branch.
			return nil, true
		}
	}
	if st != nil && st.settled {
		if head == st.settledHead {
			// Duplicate finished after the settled outcome for this HEAD:
			// suppress it instead of re-notifying the director.
			return nil, true
		}
		// New work at a new HEAD starts a fresh auto-review cycle.
		st.round = 0
		st.settled = false
		st.settledHead = ""
	}
	if st == nil {
		st = &autoReviewState{}
		h.autoReviews[sess.ID] = st
	}
	round := st.round + 1
	if round > settings.MaxRounds {
		return nil, false
	}
	runCtx, cancel := context.WithCancel(context.Background())
	run := &autoReviewRun{
		sessionID:      sess.ID,
		runID:          runID,
		ticketID:       ticket.ID,
		boardID:        b.ID,
		slug:           ticket.Slug,
		round:          round,
		maxRounds:      settings.MaxRounds,
		reviewer:       choice.reviewer,
		model:          choice.model,
		usedFallback:   choice.usedFallback,
		fallbackReason: choice.fallbackReason,
		warning:        choice.warning,
		timeout:        settings.Timeout,
		head:           head,
		ctx:            runCtx,
		cancel:         cancel,
	}
	st.round = round
	st.active = run
	return run, true
}

// cancelAutoReview cancels any active run for sessionID. reset also clears the
// round counter and settled state (stop, restart, delete, or a new working
// cycle), while a plain cancellation keeps the round for a feedback loop.
func (h *handlers) cancelAutoReview(sessionID int64, reset bool) {
	h.reviewMu.Lock()
	st := h.autoReviews[sessionID]
	var cancel context.CancelFunc
	if st != nil {
		if st.active != nil {
			cancel = st.active.cancel
			st.active = nil
		}
		if reset {
			delete(h.autoReviews, sessionID)
		}
	}
	h.reviewMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// cancelAutoReviewForWorking cancels an in-flight review when a new working
// report arrives, resetting the loop. A working report after CHANGES NEEDED
// feedback (no active review) keeps the round counter so round 2 follows.
func (h *handlers) cancelAutoReviewForWorking(sessionID int64) {
	h.reviewMu.Lock()
	st := h.autoReviews[sessionID]
	var cancel context.CancelFunc
	if st != nil {
		if st.active != nil {
			cancel = st.active.cancel
			st.active = nil
			delete(h.autoReviews, sessionID)
		} else if st.settled {
			delete(h.autoReviews, sessionID)
		} else if st.awaitingFix {
			st.awaitingFix = false
			st.awaitingHead = ""
		}
	}
	h.reviewMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (h *handlers) autoReviewActive(run *autoReviewRun) bool {
	h.reviewMu.Lock()
	defer h.reviewMu.Unlock()
	st := h.autoReviews[run.sessionID]
	return st != nil && st.active == run
}

// runAutoReview runs the fresh-context reviewer and applies its verdict.
func (h *handlers) runAutoReview(run *autoReviewRun) {
	if run.cancel != nil {
		defer run.cancel()
	}
	ctx := run.ctx

	ticket, err := h.store.GetTicket(ctx, run.ticketID)
	if err != nil {
		if run.ctx.Err() == nil {
			h.finishAutoReview(run, autoReviewErrorOutcome(run, fmt.Sprintf("ticket unavailable: %v", err)))
		}
		return
	}
	b, err := h.store.GetBoard(ctx, run.boardID)
	if err != nil {
		if run.ctx.Err() == nil {
			h.finishAutoReview(run, autoReviewErrorOutcome(run, fmt.Sprintf("board unavailable: %v", err)))
		}
		return
	}
	sess, err := h.store.GetSession(ctx, run.sessionID)
	if err != nil {
		if run.ctx.Err() == nil {
			h.finishAutoReview(run, autoReviewErrorOutcome(run, fmt.Sprintf("session unavailable: %v", err)))
		}
		return
	}
	promptCtx, cancelPrompt := context.WithTimeout(ctx, autoReviewTimeout(run.timeout, 0))
	prompt, diffLines, err := h.buildAutoReviewPrompt(promptCtx, b, ticket, run)
	cancelPrompt()
	if err != nil {
		if run.ctx.Err() != nil {
			return
		}
		h.finishAutoReview(run, autoReviewErrorOutcome(run, err.Error()))
		return
	}
	run.promptBytes = len(prompt)
	run.diffLines = diffLines
	timeout := autoReviewTimeout(run.timeout, diffLines)
	workDir := h.sessionProjectRoot(ctx, sess)
	if workDir == "" {
		workDir = sess.WorktreePath
	}
	if workDir == "" {
		workDir = b.RepoPath
	}
	if info, statErr := os.Stat(workDir); statErr != nil || !info.IsDir() {
		workDir = b.RepoPath
	}
	if run.usedFallback {
		log.Printf("auto-review: session %d round %d: %s; falling back to %s",
			run.sessionID, run.round, run.fallbackReason, formatReviewerLabel(run.reviewer, run.model))
	}
	if run.warning != "" {
		log.Printf("auto-review: session %d round %d: WARNING: %s", run.sessionID, run.round, run.warning)
		if h.director != nil {
			h.director.NotifyAutoReviewWarning(ctx, run.boardID, run.sessionID, run.slug, run.warning)
		}
	}
	specModel := ""
	if run.reviewer == "opencode" {
		specModel = run.model
	}
	spec, err := h.sessions.ReviewerSpecForModel(b, workDir, specModel, fmt.Sprintf("auto-review-%d", run.sessionID))
	if err != nil {
		h.finishAutoReview(run, autoReviewErrorOutcome(run, err.Error()))
		return
	}
	if !spec.Direct {
		if err := sandbox.Available(); err != nil {
			h.finishAutoReview(run, autoReviewErrorOutcome(run, err.Error()))
			return
		}
	}
	sb := &sandbox.Sandbox{ID: fmt.Sprintf("auto-review-%d", run.sessionID), Spec: spec}
	var output string
	timedOut := false
	start := time.Now()
	for attempt := 1; attempt <= autoReviewTimeoutAttempts; attempt++ {
		run.attempts = attempt
		attemptCtx, cancelAttempt := context.WithTimeout(run.ctx, timeout)
		output, err = runAutoReviewer(attemptCtx, run.reviewer, run.model, prompt, sb, workDir)
		timedOut = err != nil && errors.Is(attemptCtx.Err(), context.DeadlineExceeded)
		cancelAttempt()
		if run.ctx.Err() != nil || !timedOut {
			break
		}
		log.Printf("auto-review: session %d round %d: reviewer timed out after %s (attempt %d/%d, prompt %d bytes, diff %d lines)",
			run.sessionID, run.round, timeout, attempt, autoReviewTimeoutAttempts, run.promptBytes, run.diffLines)
	}
	run.duration = time.Since(start)
	if run.ctx.Err() != nil {
		return // cancelled by stop/restart/delete/new working event
	}
	log.Printf("auto-review: session %d round %d: reviewer %s finished in %s after %d attempt(s), timeout %s, prompt %d bytes, diff %d lines, err=%v",
		run.sessionID, run.round, formatReviewerLabel(run.reviewer, run.model), run.duration.Round(time.Millisecond), run.attempts, timeout, run.promptBytes, run.diffLines, err)
	if err != nil {
		msg := err.Error()
		if timedOut {
			msg = fmt.Sprintf("reviewer timed out after %s (%d attempts)", timeout, run.attempts)
		}
		h.finishAutoReview(run, autoReviewErrorOutcome(run, msg))
		return
	}
	output = cleanReviewerOutput(output)
	verdict, detail, ok := parseAutoReviewVerdict(output)
	if !ok {
		msg := "reviewer returned no verdict"
		if compact := compactOneLine(output, 160); compact != "" {
			msg += ": " + compact
		}
		h.finishAutoReview(run, autoReviewErrorOutcome(run, msg))
		return
	}
	if verdict == "lgtm" {
		h.finishAutoReview(run, autoReviewLGTMOutcome(run, detail))
		return
	}
	if run.round < run.maxRounds {
		h.autoReviewSendBack(run, detail)
		return
	}
	h.finishAutoReview(run, autoReviewChangesOutcome(run, detail))
}

// autoReviewSendBack feeds CHANGES NEEDED findings back into the worker
// session without waking the director and keeps the round counter for the next
// finish.
func (h *handlers) autoReviewSendBack(run *autoReviewRun, output string) {
	h.activityMu.Lock()
	pub := h.autoReviewSendBackLocked(run, output)
	h.activityMu.Unlock()
	h.publishTicketProgressUpdate(context.Background(), pub)
}

// autoReviewSendBackLocked feeds findings back and returns the progress
// publication to emit after activityMu is released. Caller holds activityMu.
func (h *handlers) autoReviewSendBackLocked(run *autoReviewRun, output string) ticketProgressUpdate {
	if !h.autoReviewActive(run) {
		if run.cancel != nil {
			run.cancel()
		}
		return ticketProgressUpdate{}
	}
	text := autoReviewSendBackText(run.round, output)
	err := h.sessions.SendAgent(run.sessionID, text)
	if errors.Is(err, session.ErrPermissionPrompt) {
		// The round counts as sent back; the findings are typed once the
		// dialog closes.
		go func() {
			if err := h.sessions.SendAgentWhenClear(run.sessionID, text); err != nil {
				log.Printf("auto-review: session %d round %d: findings not typed (they are on the ticket): %v", run.sessionID, run.round, err)
			}
		}()
	} else if err != nil {
		return h.finishAutoReviewLocked(run, autoReviewErrorOutcome(run, fmt.Sprintf("could not send findings back to worker: %v", err)))
	}
	h.reviewMu.Lock()
	if st := h.autoReviews[run.sessionID]; st != nil && st.active == run {
		st.active = nil
		st.awaitingFix = true
		st.awaitingHead = run.head
	}
	liveRounds := h.liveAutoReviewSnapshotsLocked()
	h.reviewMu.Unlock()
	if run.cancel != nil {
		run.cancel()
	}
	ctx := context.Background()
	// See REGRESSIONS.md: "Auto-review send-backs count as rounds"
	h.addAutoReviewNote(ctx, run, autoReviewChangesOutcome(run, output))
	h.publishSessionUpdated(ctx, run.sessionID)
	return ticketProgressUpdate{ticketID: run.ticketID, liveReviews: liveRounds, hasSnapshot: true}
}

// autoReviewSendBackText is the message typed into the worker session for
// CHANGES NEEDED findings, at most autoReviewSendBackCap bytes. When findings
// are too long it keeps their tail, where the reviewer's verdict block ends.
func autoReviewSendBackText(round int, findings string) string {
	header := fmt.Sprintf("Auto-review (round %d) found changes needed. Address these findings and commit your fix:\n\n", round)
	body := strings.TrimSpace(findings)
	if len(header)+len(body) <= autoReviewSendBackCap {
		return header + body
	}
	const marker = "… (earlier findings truncated)\n"
	keep := autoReviewSendBackCap - len(header) - len(marker)
	if keep <= 0 {
		return truncateBytes(header, autoReviewSendBackCap)
	}
	tail := body[len(body)-keep:]
	for tail != "" && !utf8.RuneStart(tail[0]) {
		tail = tail[1:]
	}
	return header + marker + tail
}

func truncateBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for s != "" && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// autoReviewTimeout is the per-attempt reviewer timeout: the configured value
// for ordinary diffs, scaled with diff size beyond autoReviewTimeoutDiffLines
// and bounded by autoReviewMaxTimeoutScale and MaxAutoReviewTimeout.
func autoReviewTimeout(base time.Duration, diffLines int) time.Duration {
	if base <= 0 {
		base = board.DefaultAutoReviewTimeout
	}
	if diffLines <= autoReviewTimeoutDiffLines {
		return base
	}
	limit := min(base*autoReviewMaxTimeoutScale, board.MaxAutoReviewTimeout)
	if limit < base {
		return base
	}
	scaled := time.Duration(int64(base) * int64(diffLines) / autoReviewTimeoutDiffLines)
	scaled = min(scaled, limit)
	if scaled >= time.Second {
		scaled = scaled.Truncate(time.Second)
	}
	return max(scaled, base)
}
