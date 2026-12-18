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
	defer h.activityMu.Unlock()
	return h.applySessionActivityLocked(ctx, id, req)
}

func (h *handlers) applySessionActivityLocked(ctx context.Context, id int64, req sessionActivityReq) (int, error) {
	switch req.State {
	case "working", "finished", "waiting":
	default:
		return http.StatusBadRequest, errSessionActivityState
	}

	sess, err := h.store.GetSession(ctx, id)
	if err != nil {
		return http.StatusNotFound, err
	}
	if sess.Status == db.SessionStatusStopped || sess.Status == db.SessionStatusError {
		// A late hook must not resurrect a session whose sandbox is gone,
		// nor emit finished/waiting events or notifications for it.
		return http.StatusOK, nil
	}
	// agy's Stop hook fires when the agent's turn ends even while a background
	// task is still running. Keep the worker working (and the ticket in Doing)
	// until the task settles and a later Stop hook reports finished, or the
	// watcher below applies the deferred finish once the screen clears.
	// See REGRESSIONS.md: "agy's Stop hook fires while background tasks still run"
	deferredSummary := req.Summary
	deferred := req.State == "finished" && h.agyBackgroundTasksRunning(sess.ID)
	if deferred {
		req.State = "working"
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
			return http.StatusOK, nil
		}
		return http.StatusInternalServerError, err
	}
	// Any explicit activity report supersedes a pending deferred finish; a
	// deferred report installs a fresh one below.
	h.cancelDeferredFinish(id)
	if req.State == "working" {
		h.cancelAutoReviewForWorking(id)
	}
	if deferred {
		h.deferSessionFinishLocked(id, deferredSummary)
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
		summary = h.sessionSummaryLine(sess, req.Summary)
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

	h.fireSessionActivity(ctx, sess, ticket, req, eventKind, hookEvent, summary, suppressFinished)
	if autoRun != nil {
		go h.runAutoReview(autoRun)
	}
	return http.StatusOK, nil
}

// fireSessionActivity fires the board hook and queues the director notice for
// a worker activity report, unless an automatic review suppressed the
// intermediate finish.
func (h *handlers) fireSessionActivity(ctx context.Context, sess *db.Session, ticket *db.Ticket, req sessionActivityReq, eventKind, hookEvent, summary string, suppress bool) {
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
	cancel  context.CancelFunc
	summary string
}

// deferSessionFinishLocked records a deferred finished report and starts the
// watcher that applies it once the session's screen settles. Caller holds
// activityMu.
func (h *handlers) deferSessionFinishLocked(sessionID int64, summary string) {
	ctx, cancel := context.WithCancel(context.Background())
	d := &deferredFinish{cancel: cancel, summary: summary}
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

// cancelDeferredFinishForStop cancels a pending finish and any auto-review
// under activityMu, so neither can land alongside the session being stopped,
// restarted or deleted.
func (h *handlers) cancelDeferredFinishForStop(sessionID int64) {
	h.activityMu.Lock()
	defer h.activityMu.Unlock()
	h.cancelDeferredFinish(sessionID)
	h.cancelAutoReview(sessionID, true)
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

// watchDeferredFinish polls until the agy worker's screen no longer shows a
// background task, then re-applies the finished report. It exits without
// finishing when superseded or when the session is no longer working.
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
		switch h.agyScreenState(sessionID) {
		case agyAgentUnavailable:
			// The agent exited, crashed, or was replaced: don't treat a
			// missing screen as settled and emit a false finished.
			h.clearDeferredFinish(sessionID, d)
			h.activityMu.Unlock()
			return
		case agyScreenBackgroundTasks:
			settled = 0
			h.activityMu.Unlock()
			continue
		case agyScreenSettled:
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
		_, err = h.applySessionActivityLocked(context.Background(), sessionID, sessionActivityReq{
			State:   "finished",
			Summary: d.summary,
		})
		h.activityMu.Unlock()
		if err != nil {
			log.Printf("session %d: apply deferred finish: %v", sessionID, err)
		}
		return
	}
}

type agyScreenState int

const (
	// agyAgentUnavailable means no running agy agent or its screen can't be
	// read (exited, crashed, harness switched, or PTY error).
	agyAgentUnavailable agyScreenState = iota
	agyScreenSettled
	agyScreenBackgroundTasks
)

// agyScreenState classifies the running agy agent's screen. A missing agent
// is distinct from a settled screen so a watcher can't finish a dead worker.
func (h *handlers) agyScreenState(sessionID int64) agyScreenState {
	if h.sessions == nil {
		return agyAgentUnavailable
	}
	harnessID, running := h.sessions.AgentHarness(sessionID)
	if !running || harnessID != "agy" {
		return agyAgentUnavailable
	}
	raw, err := h.sessions.AgentScreen(sessionID)
	if err != nil {
		return agyAgentUnavailable
	}
	if session.AgyBackgroundTasksRunning(raw) {
		return agyScreenBackgroundTasks
	}
	return agyScreenSettled
}

// agyBackgroundTasksRunning reports whether the session's running agy agent
// still shows a background task on its screen.
func (h *handlers) agyBackgroundTasksRunning(sessionID int64) bool {
	return h.agyScreenState(sessionID) == agyScreenBackgroundTasks
}

// sessionSummaryLine returns a single-line summary of the worker's latest
// output: the caller-provided summary if present, else the last assistant
// line from a Claude transcript, else the last non-empty line on the
// worker's PTY screen.
func (h *handlers) sessionSummaryLine(sess *db.Session, explicit string) string {
	if line := lastNonEmptyLine(explicit); line != "" {
		return line
	}
	if sess.ClaudeSessionID != "" {
		if path := harness.ClaudeTranscript(sess.ClaudeSessionID); path != "" {
			if turns, err := harness.ClaudeTail(path, 2); err == nil {
				for _, turn := range slices.Backward(turns) {
					if turn.Role == "assistant" {
						if line := lastNonEmptyLine(turn.Text); line != "" {
							return line
						}
					}
				}
			}
		}
	}
	if h.sessions != nil {
		if raw, cols, rows, err := h.sessions.AgentScreenSize(sess.ID); err == nil {
			if line := lastNonEmptyLine(vtscreen.Render(raw, int(cols), int(rows))); line != "" {
				return line
			}
		}
	}
	return ""
}

func lastNonEmptyLine(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for _, line := range slices.Backward(lines) {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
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
