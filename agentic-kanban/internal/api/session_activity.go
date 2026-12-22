package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/activity"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/push"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/vtscreen"
)

type sessionActivityReq struct {
	State   string `json:"state"`
	Summary string `json:"summary,omitempty"`
	// PTYID identifies the agent PTY ($KANBAN_PTY_ID) that sent the report so
	// late hooks from a stopped or replaced agent run are ignored.
	PTYID string `json:"pty_id,omitempty"`
	// Question marks a waiting report sent as the harness puts a question to
	// the user, not by a notification that can come long after.
	Question bool `json:"question,omitempty"`
}

type sessionActivityEvent struct {
	SessionID int64  `json:"session_id"`
	TicketID  int64  `json:"ticket_id"`
	Slug      string `json:"slug,omitempty"`
	State     string `json:"state"`
	Summary   string `json:"summary,omitempty"`
}

// reportSessionActivity is called by worker hooks (Claude Code Stop /
// Notification / UserPromptSubmit / PostToolUse, and Antigravity Stop /
// PreInvocation / PreToolUse) to report when a worker starts working,
// finishes a turn, or waits for input.
//
// It updates the session's status, emits session.finished or session.waiting
// events on the board's event bus and activity feed, sends transition-based
// Web Push notifications, fires board hooks, and queues a one-line notice for
// the running director when director.notify is enabled.
func (h *handlers) reportSessionActivity(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	req, err := decodeBody[sessionActivityReq](r)
	if err != nil {
		h.httpError(w, err, http.StatusBadRequest)
		return
	}
	if code, err := h.applySessionActivity(r.Context(), id, req); err != nil {
		h.httpError(w, err, code)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// errSessionActivityState rejects an activity report with an unknown state.
var errSessionActivityState = errors.New("state must be working, finished, or waiting")

// applySessionActivity does the work of reportSessionActivity. On failure it
// returns the HTTP status code that fits the error.
func (h *handlers) applySessionActivity(ctx context.Context, id int64, req sessionActivityReq) (int, error) {
	h.activityMu.Lock()
	ticketID, code, err := h.applySessionActivityLocked(ctx, id, req)
	h.activityMu.Unlock()
	if code == http.StatusOK && err == nil && ticketID > 0 {
		h.publishTicketProgress(ctx, ticketID)
	}
	return code, err
}

// resolveActivityRunID checks req.PTYID against the running agent's marker and
// returns (runID, false) when the report came from a stopped or replaced run.
// See REGRESSIONS.md: "Old agent runs must not report finished after stop or switch"
func (h *handlers) resolveActivityRunID(id int64, ptyID string) (string, bool) {
	if h.sessions == nil {
		return ptyID, true
	}
	active, running := h.sessions.AgentMarker(id)
	if ptyID != "" && (!running || active != ptyID) {
		return "", false
	}
	if ptyID != "" {
		return ptyID, true
	}
	return active, true
}

func (h *handlers) cancelForActivityReport(id int64, state string) {
	// Any explicit activity report supersedes a pending deferred finish or
	// waiting verification; a deferred report installs a fresh one below.
	h.cancelDeferredFinish(id)
	h.cancelWaitingCheck(id)
	if state != "working" {
		return
	}
	h.cancelAutoReviewForWorking(id)
	if h.director != nil {
		h.director.DropAutoReviewNotices(id)
	}
}

// applySessionActivityLocked applies an activity report. Caller holds
// activityMu. It returns the ticket whose progress must be republished once
// the lock is released, plus the HTTP status and error.
func (h *handlers) applySessionActivityLocked(ctx context.Context, id int64, req sessionActivityReq) (int64, int, error) {
	switch req.State {
	case "working", "finished", "waiting":
	default:
		return 0, http.StatusBadRequest, errSessionActivityState
	}

	sess, err := h.store.GetSession(ctx, id)
	if err != nil {
		return 0, http.StatusNotFound, err
	}
	if sess.Status == db.SessionStatusStopped || sess.Status == db.SessionStatusError {
		// A late hook must not resurrect a session whose sandbox is gone,
		// nor emit finished/waiting events or notifications for it.
		return 0, http.StatusOK, nil
	}
	runID, ok := h.resolveActivityRunID(id, req.PTYID)
	if !ok {
		return 0, http.StatusOK, nil
	}
	// See REGRESSIONS.md: "agy's Stop hook fires while background tasks still run"
	// See REGRESSIONS.md: "OpenCode can report finished during a spinner redraw"
	var deferredHarness, deferredRunID string
	if req.State == "finished" {
		if harnessID, busyRunID, busy := h.workerScreenBusy(id); busy {
			deferredHarness = harnessID
			deferredRunID = busyRunID
			req.State = "working"
		}
	}

	var (
		dbStatus  string
		eventKind string
		hookEvent string
	)
	switch req.State {
	case "working":
		dbStatus = db.SessionStatusWorking
		hookEvent = hooks.EventSessionWorking
	case "finished":
		dbStatus = db.SessionStatusIdle
		eventKind = activity.KindSessionFinished
		hookEvent = hooks.EventSessionFinished
	case "waiting":
		dbStatus = db.SessionStatusAwaitingPerm
		eventKind = activity.KindSessionWaiting
		hookEvent = hooks.EventSessionWaiting
	}

	if err := h.store.UpdateSessionStatus(ctx, id, dbStatus); err != nil {
		if errors.Is(err, db.ErrSessionInactive) {
			return 0, http.StatusOK, nil
		}
		return 0, http.StatusInternalServerError, err
	}
	h.recordWorkerTurnLocked(ctx, sess, runID, req)
	h.cancelForActivityReport(id, req.State)
	if deferredHarness != "" {
		h.deferSessionFinishLocked(id, deferredHarness, deferredRunID, req.Summary)
	}

	// An eligible finished turn starts automatic peer review before the
	// director is notified: the intermediate finished event and notice are
	// suppressed until the reviewer (or max_rounds) settles the outcome.
	var autoRun *autoReviewRun
	suppressFinished := false
	if req.State == "finished" {
		autoRun, suppressFinished = h.beginAutoReviewLocked(ctx, sess)
	}

	// Push notifications key off the transition from the row read before the
	// update so repeated hooks and Claude's idle Notification reminder stay
	// quiet.
	// See REGRESSIONS.md: "Status hooks repeat, so push notifications key off the transition".
	switch {
	case req.State == "waiting" && sess.Status == db.SessionStatusWorking:
		h.push.NotifySession(sess.ID, push.EventAwaitingPerm)
	case req.State == "finished" && !suppressFinished &&
		(sess.Status == db.SessionStatusWorking || sess.Status == db.SessionStatusAwaitingPerm):
		h.push.NotifySession(sess.ID, push.EventFinished)
	}

	// Tickets follow their workers between columns; see auto_columns.go.
	switch {
	case req.State == "working" && sess.Status != db.SessionStatusWorking:
		h.autoMoveToDoing(ctx, sess.TicketID, doingFromEarlier)
	case req.State == "finished" && !suppressFinished && wasWorking(sess.Status):
		h.autoMoveToReview(ctx, sess)
	}

	ticket, _ := h.store.GetTicket(ctx, sess.TicketID)
	var summary string
	if eventKind != "" && ticket != nil && !suppressFinished {
		summary = h.sessionSummaryLine(ctx, sess, req.Summary)
		// Publish session.finished / session.waiting before session_updated so
		// activity.Feed records awaiting_perm first and does not emit a
		// duplicate session.waiting entry on the accompanying session_updated.
		h.bus.Publish(ticket.BoardID, eventKind, sessionActivityEvent{
			SessionID: sess.ID,
			TicketID:  sess.TicketID,
			Slug:      ticket.Slug,
			State:     req.State,
			Summary:   summary,
		})
	}
	h.publishSessionUpdated(ctx, sess.ID)
	var ticketID int64
	if ticket != nil {
		ticketID = ticket.ID
	}

	h.fireSessionActivity(ctx, sess, ticket, req, runID, eventKind, hookEvent, summary, suppressFinished)
	if req.State == "waiting" && h.sessions != nil && h.sessions.AgentRunning(id) {
		h.deferWaitingCheckLocked(id, runID, req.Summary)
	}
	if autoRun != nil {
		go h.runAutoReview(autoRun)
	}
	return ticketID, http.StatusOK, nil
}

// fireSessionActivity fires the board hook and queues the director notice for
// a worker activity report, unless an automatic review suppressed the
// intermediate finish.
func (h *handlers) fireSessionActivity(ctx context.Context, sess *db.Session, ticket *db.Ticket, req sessionActivityReq, runID, eventKind, hookEvent, summary string, suppress bool) {
	if ticket == nil || suppress {
		return
	}
	boardID := ticket.BoardID
	h.hooks.Fire(&boardID, hookEvent, map[string]string{
		"session_id": strconv.FormatInt(sess.ID, 10),
		"ticket_id":  strconv.FormatInt(sess.TicketID, 10),
	})
	if h.director == nil || eventKind == "" {
		return
	}
	// For "finished", notify even if DB status was already idle (e.g. an agy
	// worker whose Stop hook fired without a prior working hook). For
	// "waiting", ignore repeated notifications and Claude's idle reminder
	// (idle -> waiting).
	notify := req.State == "finished" ||
		(sess.Status != db.SessionStatusAwaitingPerm && sess.Status != db.SessionStatusIdle)
	if !notify {
		return
	}
	h.notifyWorker(ctx, boardID, director.WorkerNotice{
		SessionID: sess.ID,
		RunID:     runID,
		Slug:      ticket.Slug,
		State:     req.State,
		Summary:   summary,
	})
}

// deferredFinishPoll and deferredFinishSettleChecks make the settle watcher
// wait for the live screen to stay clear of background tasks across a few
// polls, so a gap between spinner redraws doesn't finish the worker early.
const (
	deferredFinishPoll         = 200 * time.Millisecond
	deferredFinishSettleChecks = 3
)

type deferredFinish struct {
	harness string
	runID   string
	cancel  context.CancelFunc
	summary string
}

// deferSessionFinishLocked records a deferred finished report and starts the
// watcher that applies it once the session's screen settles. Caller holds
// activityMu.
func (h *handlers) deferSessionFinishLocked(sessionID int64, harnessID, runID, summary string) {
	ctx, cancel := context.WithCancel(context.Background())
	d := &deferredFinish{cancel: cancel, harness: harnessID, runID: runID, summary: summary}
	h.deferredMu.Lock()
	if h.deferredFinishes == nil {
		h.deferredFinishes = map[int64]*deferredFinish{}
	}
	if old := h.deferredFinishes[sessionID]; old != nil {
		old.cancel()
	}
	h.deferredFinishes[sessionID] = d
	h.deferredMu.Unlock()
	go h.watchDeferredFinish(ctx, sessionID, d)
}

func (h *handlers) cancelDeferredFinish(sessionID int64) {
	h.deferredMu.Lock()
	d := h.deferredFinishes[sessionID]
	if d != nil {
		delete(h.deferredFinishes, sessionID)
	}
	h.deferredMu.Unlock()
	if d != nil {
		d.cancel()
	}
}

// cancelDeferredFinishForStop cancels a pending finish, any auto-review, and
// any queued director notices under activityMu, so none can land alongside the
// session being stopped, restarted, switched or deleted.
// See REGRESSIONS.md: "Old agent runs must not report finished after stop or switch"
func (h *handlers) cancelDeferredFinishForStop(sessionID int64) {
	h.activityMu.Lock()
	defer h.activityMu.Unlock()
	h.cancelDeferredFinish(sessionID)
	h.cancelWaitingCheck(sessionID)
	h.cancelAutoReview(sessionID, true)
	if h.director != nil {
		h.director.DropWorkerNotices(sessionID)
	}
}

// cancelDeferredFinishForNewRun drops deferred finishes, waiting checks,
// auto-reviews, and queued notices that do not belong to the newly started
// agent run.
func (h *handlers) cancelDeferredFinishForNewRun(sessionID int64, newRunID string) {
	h.activityMu.Lock()
	defer h.activityMu.Unlock()
	h.cancelDeferredFinish(sessionID)
	h.cancelWaitingCheck(sessionID)
	h.cancelAutoReview(sessionID, true)
	if h.director != nil {
		h.director.DropStaleWorkerNotices(sessionID, newRunID)
	}
}

// cancelReviewForNewTurn cancels any in-flight or settled auto-review and drops
// queued auto-review notices when a new turn (such as review feedback) is sent
// to an already-running worker.
func (h *handlers) cancelReviewForNewTurn(sessionID int64) {
	h.activityMu.Lock()
	defer h.activityMu.Unlock()
	h.cancelAutoReview(sessionID, true)
	if h.director != nil {
		h.director.DropAutoReviewNotices(sessionID)
	}
}

// waitingSettleChecks is how many consecutive polls an OpenCode worker
// reported waiting must stay at its input prompt before the report is treated
// as a finished turn. Debouncing lets a permission dialog finish rendering
// first so a real prompt stays waiting.
const waitingSettleChecks = 3

type waitingCheck struct {
	runID   string
	cancel  context.CancelFunc
	summary string
}

// deferWaitingCheckLocked starts verifying a waiting report against the live
// screen. A worker that finished its turn but was reported waiting (a stale
// OpenCode permission counter, for example) sits at its idle prompt with no
// dialog; once that settles, the missed finished transition runs auto-review
// and moves the ticket. Caller holds activityMu.
// See REGRESSIONS.md: "OpenCode completion footer misread as a permission wait"
func (h *handlers) deferWaitingCheckLocked(sessionID int64, runID, summary string) {
	ctx, cancel := context.WithCancel(context.Background())
	w := &waitingCheck{runID: runID, cancel: cancel, summary: summary}
	h.waitingMu.Lock()
	if h.waitingChecks == nil {
		h.waitingChecks = map[int64]*waitingCheck{}
	}
	if old := h.waitingChecks[sessionID]; old != nil {
		old.cancel()
	}
	h.waitingChecks[sessionID] = w
	h.waitingMu.Unlock()
	go h.watchWaitingIdle(ctx, sessionID, w)
}

func (h *handlers) cancelWaitingCheck(sessionID int64) {
	h.waitingMu.Lock()
	w := h.waitingChecks[sessionID]
	if w != nil {
		delete(h.waitingChecks, sessionID)
	}
	h.waitingMu.Unlock()
	if w != nil {
		w.cancel()
	}
}

func (h *handlers) isWaitingCheck(sessionID int64, w *waitingCheck) bool {
	h.waitingMu.Lock()
	defer h.waitingMu.Unlock()
	return h.waitingChecks[sessionID] == w
}

func (h *handlers) clearWaitingCheck(sessionID int64, w *waitingCheck) bool {
	h.waitingMu.Lock()
	defer h.waitingMu.Unlock()
	if h.waitingChecks[sessionID] != w {
		return false
	}
	delete(h.waitingChecks, sessionID)
	return true
}

func (h *handlers) watchWaitingIdle(ctx context.Context, sessionID int64, w *waitingCheck) {
	ticker := time.NewTicker(deferredFinishPoll)
	defer ticker.Stop()
	defer w.cancel()
	settled := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if !h.isWaitingCheck(sessionID, w) {
			return
		}
		h.activityMu.Lock()
		if !h.isWaitingCheck(sessionID, w) {
			h.activityMu.Unlock()
			return
		}
		sess, err := h.store.GetSession(ctx, sessionID)
		activeRunID, running := h.sessions.AgentMarker(sessionID)
		if err != nil || sess.Status != db.SessionStatusAwaitingPerm || !running || (w.runID != "" && activeRunID != w.runID) {
			h.clearWaitingCheck(sessionID, w)
			h.activityMu.Unlock()
			return
		}
		info := h.sessions.SessionActivity(sessionID, db.SessionStatusAwaitingPerm)
		switch info.State {
		case session.ActivityWaitingForInput:
			settled++
			if settled < waitingSettleChecks {
				h.activityMu.Unlock()
				continue
			}
			if !h.clearWaitingCheck(sessionID, w) {
				h.activityMu.Unlock()
				return
			}
			var ticketID int64
			ticketID, _, err = h.applySessionActivityLocked(context.Background(), sessionID, sessionActivityReq{
				State:   "finished",
				Summary: w.summary,
				PTYID:   w.runID,
			})
			h.activityMu.Unlock()
			if err != nil {
				log.Printf("session %d: apply waiting-to-finished transition: %v", sessionID, err)
				return
			}
			if ticketID > 0 {
				h.publishTicketProgress(context.Background(), ticketID)
			}
			return
		case session.ActivityPromptBlocked:
			// A real permission dialog is on the screen: stay waiting.
			h.clearWaitingCheck(sessionID, w)
			h.activityMu.Unlock()
			return
		default:
			settled = 0
		}
		h.activityMu.Unlock()
	}
}

func (h *handlers) isDeferredFinish(sessionID int64, d *deferredFinish) bool {
	h.deferredMu.Lock()
	defer h.deferredMu.Unlock()
	return h.deferredFinishes[sessionID] == d
}

func (h *handlers) clearDeferredFinish(sessionID int64, d *deferredFinish) bool {
	h.deferredMu.Lock()
	defer h.deferredMu.Unlock()
	if h.deferredFinishes[sessionID] != d {
		return false
	}
	delete(h.deferredFinishes, sessionID)
	return true
}

// watchDeferredFinish polls until the worker's screen is no longer busy, then
// re-applies the finished report. It exits without finishing when superseded
// or when the session is no longer working.
func (h *handlers) watchDeferredFinish(ctx context.Context, sessionID int64, d *deferredFinish) {
	ticker := time.NewTicker(deferredFinishPoll)
	defer ticker.Stop()
	defer d.cancel()
	settled := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if !h.isDeferredFinish(sessionID, d) {
			return
		}
		h.activityMu.Lock()
		if !h.isDeferredFinish(sessionID, d) {
			h.activityMu.Unlock()
			return
		}
		sess, err := h.store.GetSession(ctx, sessionID)
		if err != nil || sess.Status != db.SessionStatusWorking {
			h.clearDeferredFinish(sessionID, d)
			h.activityMu.Unlock()
			return
		}
		harnessID, runID, busy := h.workerScreenBusy(sessionID)
		if harnessID != d.harness || (d.runID != "" && runID != d.runID) {
			// The agent exited, crashed, or was replaced: don't treat a
			// missing or replacement screen as settled and emit a false finished.
			h.clearDeferredFinish(sessionID, d)
			h.activityMu.Unlock()
			return
		}
		if busy {
			settled = 0
			h.activityMu.Unlock()
			continue
		}
		settled++
		if settled < deferredFinishSettleChecks {
			h.activityMu.Unlock()
			continue
		}
		if !h.clearDeferredFinish(sessionID, d) {
			h.activityMu.Unlock()
			return
		}
		var ticketID int64
		ticketID, _, err = h.applySessionActivityLocked(context.Background(), sessionID, sessionActivityReq{
			State:   "finished",
			Summary: d.summary,
			PTYID:   d.runID,
		})
		h.activityMu.Unlock()
		if err != nil {
			log.Printf("session %d: apply deferred finish: %v", sessionID, err)
		}
		if ticketID > 0 {
			h.publishTicketProgress(context.Background(), ticketID)
		}
		return
	}
}

// workerScreenBusy returns the harness and run marker alongside its busy
// signal so a deferred finish can't land after the agent exits, restarts or
// switches harnesses.
func (h *handlers) workerScreenBusy(sessionID int64) (string, string, bool) {
	if h.sessions == nil {
		return "", "", false
	}
	harnessID, running := h.sessions.AgentHarness(sessionID)
	if !running || (harnessID != "agy" && harnessID != "opencode") {
		return "", "", false
	}
	runID, _ := h.sessions.AgentMarker(sessionID)
	raw, cols, rows, err := h.sessions.AgentScreenSize(sessionID)
	if err != nil {
		return "", "", false
	}
	if harnessID == "agy" {
		return harnessID, runID, session.AgyBackgroundTasksRunning(raw)
	}
	return harnessID, runID, session.OpenCodeScreenBusy(raw, int(cols), int(rows))
}

// sessionSummaryLine returns a single-line summary of the worker's latest
// output: the caller-provided summary if present, else the last assistant
// line from a Claude transcript, else the last visible line on the worker's
// PTY screen that is not a spinner or status-bar line.
func (h *handlers) sessionSummaryLine(ctx context.Context, sess *db.Session, explicit string) string {
	if line := lastSummaryLine(explicit); line != "" {
		return line
	}
	if sess.ClaudeSessionID != "" {
		state := h.sessions.SessionSandboxState(ctx, sess)
		if path := harness.ClaudeTranscriptFor(state.Home, state.Env, sess.ClaudeSessionID); path != "" {
			if turns, err := harness.ClaudeTail(path, 2); err == nil {
				for _, turn := range slices.Backward(turns) {
					if turn.Role == "assistant" {
						if line := lastSummaryLine(turn.Text); line != "" {
							return line
						}
					}
				}
			}
		}
	}
	if h.sessions != nil {
		if raw, cols, rows, err := h.sessions.AgentScreenSize(sess.ID); err == nil {
			if line := lastSummaryLine(vtscreen.Render(raw, int(cols), int(rows))); line != "" {
				return line
			}
		}
	}
	return ""
}

func lastSummaryLine(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for _, line := range slices.Backward(lines) {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || session.IsSpinnerOrStatusLine(trimmed) {
			continue
		}
		return trimmed
	}
	return ""
}

// reportAgentActivity applies turn activity observed by the server itself
// (Codex's rollout watcher) through the same path as harness hooks and the
// OpenCode plugin: working/finished updates the session, emits events, wakes
// the director, and runs auto-review.
func (h *handlers) reportAgentActivity(id int64, state, summary string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := h.applySessionActivity(ctx, id, sessionActivityReq{State: state, Summary: summary}); err != nil {
		log.Printf("session %d: report agent activity %q: %v", id, state, err)
	}
}

// reportPermissionPrompt is the session manager's PermissionNotifier: it
// reports a worker whose screen shows a permission prompt (and which has no
// hook for it, like agy) as waiting, and as working again once the prompt
// is gone, exactly as the worker's own activity hook would. A status a hook
// already reported is left alone.
func (h *handlers) reportPermissionPrompt(id int64, waiting bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sess, err := h.store.GetSession(ctx, id)
	if err != nil {
		return
	}
	req := sessionActivityReq{State: "working"}
	switch {
	case sess.Status == db.SessionStatusStopped || sess.Status == db.SessionStatusError:
		return
	case waiting && sess.Status != db.SessionStatusAwaitingPerm:
		req = sessionActivityReq{State: "waiting", Summary: "Waiting for permission: a prompt is on its screen"}
	case !waiting && sess.Status == db.SessionStatusAwaitingPerm:
	default:
		return
	}
	if _, err := h.applySessionActivity(ctx, id, req); err != nil {
		log.Printf("session %d: report permission prompt: %v", id, err)
	}
}
