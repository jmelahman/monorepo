package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/jmelahman/kanban/internal/activity"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/git"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/push"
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
	sessionID int64
	ticketID  int64
	boardID   int64
	slug      string
	round     int
	maxRounds int
	reviewer  string
	timeout   time.Duration
	head      string
	ctx       context.Context
	cancel    context.CancelFunc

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
		sessionID: sess.ID,
		ticketID:  ticket.ID,
		boardID:   b.ID,
		slug:      ticket.Slug,
		round:     round,
		maxRounds: settings.MaxRounds,
		reviewer:  settings.Reviewer,
		timeout:   settings.Timeout,
		head:      head,
		ctx:       runCtx,
		cancel:    cancel,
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
	spec, err := h.sessions.ReviewerSpec(b, workDir, fmt.Sprintf("auto-review-%d", run.sessionID))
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
		output, err = runAutoReviewer(attemptCtx, run.reviewer, prompt, sb, workDir)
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
		run.sessionID, run.round, run.reviewer, run.duration.Round(time.Millisecond), run.attempts, timeout, run.promptBytes, run.diffLines, err)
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
	defer h.activityMu.Unlock()
	if !h.autoReviewActive(run) {
		if run.cancel != nil {
			run.cancel()
		}
		return
	}
	text := autoReviewSendBackText(run.round, output)
	if err := h.sessions.SendAgent(run.sessionID, text); err != nil {
		h.finishAutoReviewLocked(run, autoReviewErrorOutcome(run, fmt.Sprintf("could not send findings back to worker: %v", err)))
		return
	}
	h.reviewMu.Lock()
	if st := h.autoReviews[run.sessionID]; st != nil && st.active == run {
		st.active = nil
		st.awaitingFix = true
		st.awaitingHead = run.head
	}
	h.reviewMu.Unlock()
	if run.cancel != nil {
		run.cancel()
	}
	ctx := context.Background()
	// See REGRESSIONS.md: "Auto-review send-backs count as rounds"
	h.addAutoReviewNote(ctx, run, autoReviewChangesOutcome(run, output).noteText)
	h.publishSessionUpdated(ctx, run.sessionID)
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

// autoReviewStats describes the reviewer run for the ticket note, so slow or
// timed-out reviews can be traced to prompt size, or "" before a prompt.
func autoReviewStats(run *autoReviewRun) string {
	if run.promptBytes == 0 {
		return ""
	}
	d := run.duration
	if d >= time.Second {
		d = d.Round(time.Second)
	} else {
		d = d.Round(time.Millisecond)
	}
	attempts := ""
	if run.attempts > 1 {
		attempts = fmt.Sprintf(", %d attempts", run.attempts)
	}
	return fmt.Sprintf("[reviewer %s%s, prompt %d bytes, diff %d lines]", d, attempts, run.promptBytes, run.diffLines)
}

func autoReviewLGTMOutcome(run *autoReviewRun, detail string) autoReviewOutcome {
	detail = compactOneLine(detail, 0)
	note := fmt.Sprintf("Auto-review (round %d): LGTM", run.round)
	feed := note
	summary := "LGTM"
	if detail != "" {
		note += " — " + truncateRunes(detail, 400)
		feed += " — " + truncateRunes(detail, 160)
		summary = truncateRunes(detail, 160)
	}
	return autoReviewOutcome{
		noteText:      note,
		feedSummary:   feed,
		noticeState:   "finished (auto-review LGTM)",
		noticeSummary: summary,
	}
}

func autoReviewChangesOutcome(run *autoReviewRun, detail string) autoReviewOutcome {
	// The note supplies its own verdict. Keep inline findings and all following lines.
	first, following, _ := strings.Cut(detail, "\n")
	if inline, ok := matchVerdictPrefix(cleanVerdictLine(first), "changes needed"); ok {
		detail = inline + " " + following
	}
	detail = compactOneLine(detail, 0)
	note := fmt.Sprintf("Auto-review (round %d): CHANGES NEEDED", run.round)
	if detail != "" {
		note += " — " + truncateRunes(detail, 1000)
	}
	plain := truncateRunes(detail, 160)
	if plain == "" {
		plain = "changes needed"
	}
	state := fmt.Sprintf("finished (auto-review needs attention after %d rounds)", run.round)
	return autoReviewOutcome{
		noteText:      note,
		feedSummary:   fmt.Sprintf("Auto-review needs attention after %d rounds: %s", run.round, plain),
		noticeState:   state,
		noticeSummary: plain,
	}
}

func autoReviewErrorOutcome(run *autoReviewRun, msg string) autoReviewOutcome {
	msg = compactOneLine(msg, 0)
	note := fmt.Sprintf("Auto-review (round %d): error", run.round)
	if msg != "" {
		note += " — " + truncateRunes(msg, 1000)
	}
	plain := truncateRunes(msg, 160)
	if plain == "" {
		plain = "reviewer error"
	}
	state := fmt.Sprintf("finished (auto-review needs attention after %d rounds)", run.round)
	return autoReviewOutcome{
		noteText:      note,
		feedSummary:   fmt.Sprintf("Auto-review needs attention after %d rounds: %s", run.round, plain),
		noticeState:   state,
		noticeSummary: plain,
	}
}

// finishAutoReview records the final outcome, emits session.finished and wakes
// the director once. It is a no-op if the run was cancelled meanwhile.
func (h *handlers) finishAutoReview(run *autoReviewRun, out autoReviewOutcome) {
	h.activityMu.Lock()
	defer h.activityMu.Unlock()
	h.finishAutoReviewLocked(run, out)
}

func (h *handlers) finishAutoReviewLocked(run *autoReviewRun, out autoReviewOutcome) {
	h.reviewMu.Lock()
	st := h.autoReviews[run.sessionID]
	if st == nil || st.active != run {
		h.reviewMu.Unlock()
		return
	}
	st.active = nil
	st.awaitingFix = false
	st.awaitingHead = ""
	st.settled = true
	st.settledHead = run.head
	h.reviewMu.Unlock()
	if run.cancel != nil {
		run.cancel()
	}

	ctx := context.Background()
	if out.noteText != "" {
		h.addAutoReviewNote(ctx, run, out.noteText)
	}
	if sess, err := h.store.GetSession(ctx, run.sessionID); err == nil {
		h.autoMoveToReview(ctx, sess)
	}
	h.bus.Publish(run.boardID, activity.KindSessionFinished, sessionActivityEvent{
		SessionID: run.sessionID,
		TicketID:  run.ticketID,
		Slug:      run.slug,
		State:     "finished",
		Summary:   out.feedSummary,
	})
	h.publishSessionUpdated(ctx, run.sessionID)
	boardID := run.boardID
	h.hooks.Fire(&boardID, hooks.EventSessionFinished, map[string]string{
		"session_id": strconv.FormatInt(run.sessionID, 10),
		"ticket_id":  strconv.FormatInt(run.ticketID, 10),
	})
	if h.push != nil {
		h.push.NotifySession(run.sessionID, push.EventFinished)
	}
	h.notifyWorker(ctx, run.boardID, director.WorkerNotice{
		SessionID: run.sessionID,
		Slug:      run.slug,
		State:     out.noticeState,
		Summary:   out.noticeSummary,
	})
}

// addAutoReviewNote records the outcome on the ticket's board file, where
// people and the final director sign-off can see it.
func (h *handlers) addAutoReviewNote(ctx context.Context, run *autoReviewRun, text string) {
	boardID, slug := run.boardID, run.slug
	if stats := autoReviewStats(run); stats != "" && text != "" {
		text += " " + stats
	}
	if run.head != "" {
		text += " (reviewed " + run.head + ")"
	}
	if strings.TrimSpace(text) == "" {
		return
	}
	b, err := h.store.GetBoard(ctx, boardID)
	if err != nil {
		log.Printf("auto-review: note %s: get board %d: %v", slug, boardID, err)
		return
	}
	root := filesync.Root(b)
	if root == "" {
		return
	}
	fs, err := board.Open(root)
	if err != nil {
		log.Printf("auto-review: note %s: open board files: %v", slug, err)
		return
	}
	if _, err := fs.AddNote(slug, board.Note{Author: "auto-review", Text: text}); err != nil {
		log.Printf("auto-review: note %s: %v", slug, err)
		return
	}
	if h.kick != nil {
		h.kick(boardID)
	}
}

func sessionBranchHead(ctx context.Context, b *db.Board, sess *db.Session) string {
	paths := session.ResolvePaths(b, nil)
	branch := strings.TrimSpace(sess.BranchName)
	if !paths.HasRepo || branch == "" || strings.HasPrefix(branch, "-") {
		return ""
	}
	out, err := exec.CommandContext(ctx, "git", "-C", paths.RepoPath, "rev-parse", "--verify", branch+"^{commit}").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// buildAutoReviewPrompt gathers the ticket context and branch diff for the
// fresh-context reviewer, and returns the prompt and the diff's line count.
func (h *handlers) buildAutoReviewPrompt(ctx context.Context, b *db.Board, t *db.Ticket, run *autoReviewRun) (string, int, error) {
	paths := session.ResolvePaths(b, nil)
	if !paths.HasRepo {
		return "", 0, errors.New("board has no repository for auto-review diff")
	}
	base := strings.TrimSpace(b.BaseBranch)
	if base == "" {
		base, _ = git.DefaultBranch(paths.RepoPath)
	}
	if base == "" {
		return "", 0, errors.New("board has no base branch for auto-review diff")
	}
	head := run.head
	if head == "" || strings.HasPrefix(head, "-") || strings.HasPrefix(base, "-") {
		return "", 0, fmt.Errorf("invalid review refs %q...%q", base, head)
	}
	cmd := exec.CommandContext(ctx, "git", "-C", paths.RepoPath, "diff", base+"..."+head, "--")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return "", 0, fmt.Errorf("git diff %s...%s: %w: %s", base, head, err, msg)
		}
		return "", 0, fmt.Errorf("git diff %s...%s: %w", base, head, err)
	}
	diff := stdout.String()
	if strings.TrimSpace(diff) == "" {
		return "", 0, fmt.Errorf("empty diff between %s and %s", base, head)
	}
	if len(diff) > 500_000 {
		diff = diff[:500_000] + "\n... (diff truncated)\n"
	}
	diffLines := strings.Count(diff, "\n")

	title, body := t.Title, t.Body
	var notes []string
	if root := filesync.Root(b); root != "" {
		if fs, err := board.Open(root); err == nil {
			if ft, err := fs.Get(t.Slug); err == nil {
				if ft.Title != "" {
					title = ft.Title
				}
				if ft.Body != "" {
					body = ft.Body
				}
				for _, n := range ft.Notes {
					notes = append(notes, fmt.Sprintf("- %s: %s", n.Author, n.Text))
				}
			}
		}
	}
	body = strings.TrimSpace(body)
	if body == "" {
		body = "(no ticket body)"
	}
	notesText := strings.Join(notes, "\n")
	if notesText == "" {
		notesText = "(no notes)"
	}
	var p strings.Builder
	fmt.Fprintf(&p, "You are a fresh-context peer reviewer. Review the worker's branch for ticket %q (%s).\n", title, t.Slug)
	fmt.Fprintf(&p, "Read the ticket body, notes, and git diff below. Do not modify any files.\n\n")
	fmt.Fprintf(&p, "Ticket body:\n%s\n\nTicket notes:\n%s\n\n", body, notesText)
	fmt.Fprintf(&p, "End your response with the verdict block and put nothing after it: a line with exactly `LGTM` if the changes are correct and ready, or a line with exactly `CHANGES NEEDED` followed by concrete, actionable findings. Do not repeat commands you ran or their output in the verdict block.\n\n")
	fmt.Fprintf(&p, "Diff (git diff %s...%s):\n%s\n", base, head, diff)
	return p.String(), diffLines, nil
}

// autoReviewerArgv returns the command for a fresh-context headless reviewer.
func autoReviewerArgv(reviewer string) ([]string, error) {
	switch strings.TrimSpace(reviewer) {
	case "opencode":
		return []string{"opencode", "run", "--archived", "--standalone", "--format", "json"}, nil
	case "claude":
		return []string{"claude", "-p", "--output-format", "json"}, nil
	default:
		return nil, fmt.Errorf("auto-review reviewer harness %q is not supported (use opencode or claude)", reviewer)
	}
}

// runAutoReviewer executes the reviewer with prompt on stdin and returns the
// reviewer's answer: the text of its structured JSON output, or its plain
// stdout. Stderr (logs, progress) only goes into the error. The child gets its
// own process group so cancellation and timeout end any helper processes it
// started too.
func runAutoReviewer(ctx context.Context, reviewer, prompt string, sb *sandbox.Sandbox, workDir string) (string, error) {
	argv, err := autoReviewerArgv(reviewer)
	if err != nil {
		return "", err
	}
	bin, err := harness.ResolveBinary(argv[0])
	if err != nil {
		return "", err
	}
	argv = append([]string{bin}, argv[1:]...)
	cmd, err := sb.Command(ctx, argv, workDir, nil)
	if err != nil {
		return "", err
	}
	cmd.Stdin = strings.NewReader(prompt)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return sandbox.SignalGroup(cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); err != nil {
		cleaned := cleanReviewerOutput(stderr.String() + "\n" + reviewerAnswer(stdout.String()))
		trimmed := compactOneLine(cleaned, 300)
		if trimmed != "" {
			return cleaned, fmt.Errorf("%s: %w: %s", strings.Join(argv, " "), err, trimmed)
		}
		return cleaned, fmt.Errorf("%s: %w", strings.Join(argv, " "), err)
	}
	return reviewerAnswer(stdout.String()), nil
}

// reviewerAnswer extracts the reviewer's final text from its stdout: the
// "result" of claude's --output-format json object, or the text parts of
// opencode's --format json event lines (tool calls and their output dropped).
// Anything else is returned unchanged, as plain text output.
func reviewerAnswer(stdout string) string {
	trimmed := strings.TrimSpace(stdout)
	if !strings.HasPrefix(trimmed, "{") {
		return stdout
	}
	var result struct {
		Result *string `json:"result"`
	}
	if json.Unmarshal([]byte(trimmed), &result) == nil && result.Result != nil {
		return *result.Result
	}
	var texts []string
	for line := range strings.SplitSeq(trimmed, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var ev struct {
			Type string `json:"type"`
			Part struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"part"`
		}
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		if ev.Type == "text" && ev.Part.Text != "" {
			texts = append(texts, ev.Part.Text)
		}
	}
	if len(texts) == 0 {
		return stdout
	}
	return strings.Join(texts, "\n")
}

// cleanReviewerOutput removes terminal escapes and opencode's leading
// "> <agent> · <model>" header line so the verdict and details are clean text
// before parsing, notes, feeds, notices, or worker feedback.
func cleanReviewerOutput(output string) string {
	s := ansiSeq.ReplaceAllString(output, "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	start := 0
	for start < len(lines) {
		trimmed := strings.TrimSpace(lines[start])
		if trimmed == "" || isOpencodeHeaderLine(trimmed) {
			start++
			continue
		}
		break
	}
	return strings.TrimSpace(strings.Join(lines[start:], "\n"))
}

func isOpencodeHeaderLine(line string) bool {
	if !strings.HasPrefix(line, ">") {
		return false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(line, ">"))
	return strings.Contains(rest, "·")
}

// parseAutoReviewVerdict extracts LGTM or CHANGES NEEDED from the last
// verdict line, plus a compact detail text. The reviewer is asked to end with
// its verdict block, so a verdict mentioned earlier in its progress loses to
// the final one. Leading markdown and labels such as "Verdict:" are ignored;
// only exact verdict prefixes match, so "LGTM — no changes needed" is LGTM and
// "not LGTM" is not a verdict. Command transcript lines ("$ cmd") are dropped
// from the detail.
func parseAutoReviewVerdict(output string) (verdict, detail string, ok bool) {
	lines := dropTranscriptLines(strings.Split(output, "\n"))
	for i, line := range slices.Backward(lines) {
		line := cleanVerdictLine(line)
		if line == "" {
			continue
		}
		if _, matched := matchVerdictPrefix(line, "changes needed"); matched {
			return "changes", strings.TrimSpace(strings.Join(lines[i:], "\n")), true
		}
		if rest, matched := matchVerdictPrefix(line, "lgtm"); matched {
			rest = strings.TrimSpace(rest)
			parts := []string{}
			if rest != "" {
				parts = append(parts, rest)
			}
			for _, after := range lines[i+1:] {
				if s := strings.TrimSpace(after); s != "" {
					parts = append(parts, s)
					break
				}
			}
			return "lgtm", strings.Join(parts, " "), true
		}
	}
	return "", "", false
}

// dropTranscriptLines removes the "$ cmd" lines a plain-text reviewer prints
// for the shell commands it ran. See REGRESSIONS.md: "Auto-review parses the
// reviewer's final verdict".
func dropTranscriptLines(lines []string) []string {
	kept := lines[:0:0]
	for _, l := range lines {
		if t := strings.TrimSpace(l); t == "$" || strings.HasPrefix(t, "$ ") {
			continue
		}
		kept = append(kept, l)
	}
	return kept
}

const verdictTrim = " \t\r\n*#`_>\"'“”‘’[]():;,.!-–—"

func cleanVerdictLine(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, verdictTrim)
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "verdict") {
		rest := s[len("verdict"):]
		rest = strings.TrimLeft(rest, verdictTrim)
		s = strings.Trim(rest, verdictTrim)
	}
	return strings.TrimSpace(s)
}

func matchVerdictPrefix(line, phrase string) (rest string, ok bool) {
	if len(line) < len(phrase) || !strings.EqualFold(line[:len(phrase)], phrase) {
		return "", false
	}
	if len(line) > len(phrase) {
		next := line[len(phrase)]
		if (next >= 'a' && next <= 'z') || (next >= 'A' && next <= 'Z') || (next >= '0' && next <= '9') || next == '_' {
			return "", false
		}
	}
	return strings.TrimLeft(line[len(phrase):], verdictTrim), true
}

func compactOneLine(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	return truncateRunes(s, maxRunes)
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	return strings.TrimSpace(string(r[:maxRunes-1])) + "…"
}
