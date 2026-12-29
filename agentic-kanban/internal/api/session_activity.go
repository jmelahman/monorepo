package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/activity"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/push"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/usage"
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
	// Structured Stop hook fields forwarded by Claude Code and Antigravity.
	// BackgroundTasks is nil when omitted and non-nil (even when empty) when
	// Claude explicitly reported it; FullyIdle is nil when omitted by agy.
	SessionID            string            `json:"session_id,omitempty"`
	ConversationID       string            `json:"conversationId,omitempty"`
	LastAssistantMessage string            `json:"last_assistant_message,omitempty"`
	BackgroundTasks      []json.RawMessage `json:"background_tasks,omitempty"`
	FullyIdle            *bool             `json:"fullyIdle,omitempty"`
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
	q := r.URL.Query()
	qState := strings.TrimSpace(q.Get("state"))
	qPTYID := strings.TrimSpace(q.Get("pty_id"))
	var (
		req sessionActivityReq
		err error
	)
	if qState != "" {
		// Stop hooks pass state/pty_id in the query string and forward their
		// raw stdin JSON as the body (which may be empty).
		req, err = decodeOptionalBody[sessionActivityReq](r)
	} else {
		req, err = decodeBody[sessionActivityReq](r)
	}
	if err != nil {
		h.httpError(w, err, http.StatusBadRequest)
		return
	}
	if qState != "" {
		req.State = qState
	}
	if req.PTYID == "" && qPTYID != "" {
		req.PTYID = qPTYID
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
	if h.ignoresActivity(sess, req) {
		return 0, http.StatusOK, nil
	}
	runID, ok := h.resolveActivityRunID(id, req.PTYID)
	if !ok {
		return 0, http.StatusOK, nil
	}
	var deferWait *backgroundWait
	if req.State == "finished" {
		if harnessID, busyRunID, reason, nextTurn, busy := h.workerBackgroundBusy(id, req); busy {
			deferWait = &backgroundWait{
				harness:         harnessID,
				runID:           busyRunID,
				reason:          reason,
				waitForNextTurn: nextTurn,
				req:             req,
			}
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
	// Track when the current turn started before recordWorkerTurnLocked runs.
	// Keep the marker across a deferred background wait so a closing note
	// written in either turn still counts for the real finish notice.
	turn := h.trackTurnMarkerLocked(ctx, id, sess.TicketID, req.State, deferWait != nil)
	h.recordWorkerTurnLocked(ctx, sess, runID, req)
	h.replaceDeferredWaitLocked(id, req.State, deferWait)

	// An eligible finished turn starts automatic peer review before the
	// director is notified: the intermediate finished event and notice are
	// suppressed until the reviewer (or max_rounds) settles the outcome.
	// A worker that stopped on a usage limit is neither finished work nor
	// eligible for auto-review or auto-move to Review.
	ticket, _ := h.store.GetTicket(ctx, sess.TicketID)
	var limitStop *usage.Limit
	if req.State == "finished" {
		limitStop = h.workerUsageLimitStop(ctx, sess, req)
	}
	var autoRun *autoReviewRun
	suppressFinished := false
	if req.State == "finished" && limitStop == nil {
		autoRun, suppressFinished = h.beginAutoReviewLocked(ctx, sess)
	}

	// Push notifications key off the transition from the row read before the
	// update so repeated hooks and Claude's idle Notification reminder stay
	// quiet.
	switch {
	case req.State == "waiting" && sess.Status == db.SessionStatusWorking:
		h.push.NotifySession(sess.ID, push.EventAwaitingPerm)
	case req.State == "finished" && limitStop == nil && !suppressFinished &&
		(sess.Status == db.SessionStatusWorking || sess.Status == db.SessionStatusAwaitingPerm):
		h.push.NotifySession(sess.ID, push.EventFinished)
	}

	// Tickets follow their workers between columns; see auto_columns.go.
	switch {
	case req.State == "working" && sess.Status != db.SessionStatusWorking:
		h.autoMoveToDoing(ctx, sess.TicketID, doingFromEarlier)
	case req.State == "finished" && limitStop == nil && !suppressFinished && wasWorking(sess.Status):
		h.autoMoveToReview(ctx, sess)
	}

	var ticketID int64
	if ticket != nil {
		ticketID = ticket.ID
	}
	h.publishAndNotifyActivityLocked(ctx, sess, ticket, req, turn, runID, eventKind, hookEvent, limitStop, suppressFinished)
	if req.State == "waiting" && h.sessions != nil && h.sessions.AgentRunning(id) {
		h.deferWaitingCheckLocked(id, runID, req.Summary)
	}
	if autoRun != nil {
		h.background.Go(func() { h.runAutoReview(autoRun) })
	}
	return ticketID, http.StatusOK, nil
}

// ignoresActivity reports whether req changes nothing for sess.
func (h *handlers) ignoresActivity(sess *db.Session, req sessionActivityReq) bool {
	// A late hook must not resurrect a session whose sandbox is gone, nor emit
	// finished/waiting events or notifications for it.
	return sess.Status == db.SessionStatusStopped || sess.Status == db.SessionStatusError ||
		h.isClaudeIdleReminder(sess, req)
}

// isClaudeIdleReminder reports whether req is the "waiting" Claude Code sends
// a minute after a finished turn: its agent sits quiet at the input box with no
// dialog. Stored as awaiting_perm, the quiet-composer check would then finish
// the same turn a second time.
func (h *handlers) isClaudeIdleReminder(sess *db.Session, req sessionActivityReq) bool {
	if req.State != "waiting" || req.Question || sess.Status != db.SessionStatusIdle || h.sessions == nil {
		return false
	}
	info := h.sessions.SessionActivity(sess.ID, db.SessionStatusAwaitingPerm)
	return info.Harness == "claude" && info.State == session.ActivityWaitingForInput
}

// publishAndNotifyActivityLocked emits the activity event (when any),
// session_updated, hooks, and director notice for an applied activity report.
func (h *handlers) publishAndNotifyActivityLocked(ctx context.Context, sess *db.Session, ticket *db.Ticket, req sessionActivityReq, turn turnMarker, runID, eventKind, hookEvent string, limitStop *usage.Limit, suppressFinished bool) {
	if limitStop != nil {
		h.publishSessionUpdated(ctx, sess.ID)
		if ticket != nil && h.director != nil {
			h.notifyWorker(ctx, ticket.BoardID, director.WorkerNotice{
				SessionID: sess.ID,
				RunID:     runID,
				Slug:      ticket.Slug,
				State:     "hit a usage limit",
				Summary:   formatUsageLimitNotice(*limitStop),
			})
		}
		return
	}
	var summary string
	if eventKind != "" && ticket != nil && !suppressFinished {
		summary = h.sessionSummaryLine(ctx, sess, ticket, req, turn)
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
	h.fireSessionActivity(ctx, sess, ticket, req, runID, eventKind, hookEvent, summary, suppressFinished)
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
// defaultBackgroundWaitLimit caps how long a worker may wait silently on
// background shells or tasks before the director gets one waiting notice.
const (
	deferredFinishPoll         = 200 * time.Millisecond
	deferredFinishSettleChecks = 3
	defaultBackgroundWaitLimit = 15 * time.Minute
	noClosingNoteLabel         = "no closing note"
)

type deferredFinish struct {
	harness         string
	runID           string
	reason          string
	waitForNextTurn bool
	cancel          context.CancelFunc
	req             sessionActivityReq
	startedAt       time.Time
	deadline        time.Time
	notified        bool
}

func (h *handlers) deferredPollInterval() time.Duration {
	if h != nil && h.deferredFinishPoll > 0 {
		return h.deferredFinishPoll
	}
	return deferredFinishPoll
}

func (h *handlers) backgroundWaitLimitOrDefault() time.Duration {
	if h != nil && h.backgroundWaitLimit > 0 {
		return h.backgroundWaitLimit
	}
	return defaultBackgroundWaitLimit
}

// turnMarker captures when a turn began and how many worker notes existed on
// the ticket then. board.Store.stamp truncates note timestamps to whole
// seconds, so comparing note counts avoids dropping notes written later in the
// same second or reusing a note from an earlier turn in the same second.
type turnMarker struct {
	startedAt        time.Time
	hasNoteCount     bool
	priorWorkerNotes int
}

// trackTurnMarkerLocked updates the current turn marker for working reports
// and returns and clears it for finished reports. Caller holds activityMu.
func (h *handlers) trackTurnMarkerLocked(ctx context.Context, sessionID, ticketID int64, state string, keepWaitState bool) turnMarker {
	switch state {
	case "working":
		if h.turnStarts == nil {
			h.turnStarts = map[int64]turnMarker{}
		}
		existing := h.turnStarts[sessionID]
		var submitted time.Time
		if h.sessions != nil {
			submitted = h.sessions.AgentSubmittedAt(sessionID)
		}
		if existing.startedAt.IsZero() || (!keepWaitState && !submitted.IsZero() && submitted.After(existing.startedAt)) {
			count, ok := h.ticketWorkerNoteCount(ctx, ticketID)
			h.turnStarts[sessionID] = turnMarker{
				startedAt:        time.Now().UTC(),
				hasNoteCount:     ok,
				priorWorkerNotes: count,
			}
		}
	case "finished":
		return h.takeTurnStartLocked(sessionID)
	}
	return turnMarker{}
}

type backgroundWait struct {
	harness         string
	runID           string
	reason          string
	waitForNextTurn bool
	req             sessionActivityReq
}

func (h *handlers) replaceDeferredWaitLocked(sessionID int64, state string, wait *backgroundWait) {
	var prevStartedAt time.Time
	var prevNotified bool
	if wait != nil {
		prevStartedAt, prevNotified = h.previousDeferredWait(sessionID, true)
	}
	h.cancelForActivityReport(sessionID, state)
	if wait != nil {
		h.deferSessionFinishLocked(sessionID, wait.harness, wait.runID, wait.reason, wait.waitForNextTurn, wait.req, prevStartedAt, prevNotified)
	}
}

func (h *handlers) previousDeferredWait(sessionID int64, keepWaitState bool) (time.Time, bool) {
	if !keepWaitState {
		return time.Time{}, false
	}
	h.deferredMu.Lock()
	defer h.deferredMu.Unlock()
	if old := h.deferredFinishes[sessionID]; old != nil {
		return old.startedAt, old.notified
	}
	return time.Time{}, false
}

// takeTurnStartLocked returns and clears the recorded marker for sessionID's
// current turn, falling back to when input was last submitted to its agent.
// Caller holds activityMu.
func (h *handlers) takeTurnStartLocked(sessionID int64) turnMarker {
	m := h.turnStarts[sessionID]
	delete(h.turnStarts, sessionID)
	if m.startedAt.IsZero() && h.sessions != nil {
		m.startedAt = h.sessions.AgentSubmittedAt(sessionID)
	}
	return m
}

func (h *handlers) openTicketFile(ctx context.Context, ticketID int64) (board.Ticket, bool) {
	t, err := h.store.GetTicket(ctx, ticketID)
	if err != nil || t == nil {
		return board.Ticket{}, false
	}
	return h.openBoardTicketFile(ctx, t)
}

func (h *handlers) openBoardTicketFile(ctx context.Context, ticket *db.Ticket) (board.Ticket, bool) {
	if ticket == nil {
		return board.Ticket{}, false
	}
	b, err := h.store.GetBoard(ctx, ticket.BoardID)
	if err != nil || b == nil {
		return board.Ticket{}, false
	}
	root := filesync.Root(b)
	if root == "" {
		return board.Ticket{}, false
	}
	fs, err := board.Open(root)
	if err != nil {
		return board.Ticket{}, false
	}
	ft, err := fs.Get(ticket.Slug)
	if err != nil {
		return board.Ticket{}, false
	}
	return ft, true
}

func (h *handlers) ticketWorkerNoteCount(ctx context.Context, ticketID int64) (int, bool) {
	ft, ok := h.openTicketFile(ctx, ticketID)
	if !ok {
		return 0, false
	}
	n := 0
	for _, note := range ft.Notes {
		if strings.EqualFold(strings.TrimSpace(note.Author), "worker") {
			n++
		}
	}
	return n, true
}

// deferSessionFinishLocked records a deferred finished report and starts the
// watcher that either notifies once after backgroundWaitLimit or (for legacy
// screen-only deferrals) applies the finish once the screen settles. Caller
// holds activityMu.
func (h *handlers) deferSessionFinishLocked(sessionID int64, harnessID, runID, reason string, waitForNextTurn bool, req sessionActivityReq, startedAt time.Time, notified bool) {
	ctx, cancel := context.WithCancel(context.Background())
	now := time.Now().UTC()
	if startedAt.IsZero() {
		startedAt = now
	}
	d := &deferredFinish{
		cancel:          cancel,
		harness:         harnessID,
		runID:           runID,
		reason:          reason,
		waitForNextTurn: waitForNextTurn,
		req:             req,
		startedAt:       startedAt,
		deadline:        startedAt.Add(h.backgroundWaitLimitOrDefault()),
		notified:        notified,
	}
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
func (h *handlers) cancelDeferredFinishForStop(sessionID int64) {
	h.activityMu.Lock()
	defer h.activityMu.Unlock()
	delete(h.turnStarts, sessionID)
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
	delete(h.turnStarts, sessionID)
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
// and moves the ticket. A rendered dialog ("Permission required", "Allow
// once") keeps the worker waiting. Caller holds activityMu.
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
	ticker := time.NewTicker(h.deferredPollInterval())
	defer ticker.Stop()
	defer w.cancel()
	settled := 0
	var prevOut *time.Time
	hasPrevOut := false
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
			if info.Harness == "codex" {
				if h.sessions.CodexRolloutTurnActive(sessionID) {
					settled = 0
					prevOut = info.LastOutputAt
					hasPrevOut = true
					h.activityMu.Unlock()
					continue
				}
				if hasPrevOut && !sameTimePtr(prevOut, info.LastOutputAt) {
					settled = 0
					prevOut = info.LastOutputAt
					h.activityMu.Unlock()
					continue
				}
				prevOut = info.LastOutputAt
				hasPrevOut = true
			}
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
			prevOut = info.LastOutputAt
			hasPrevOut = true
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

// watchDeferredFinish monitors a worker whose turn ended while background
// shells or tasks were still running.
//
// When d.waitForNextTurn is true (structured background_tasks / fullyIdle:false
// or a Claude background-shell footer), it never finishes on screen clear alone:
// it waits for the next turn's Stop hook. For legacy screen-only deferrals
// (agy without fullyIdle, opencode spinner), it polls until the screen settles
// and re-applies the finish. In both cases, passing d.deadline sends one
// "waiting on background work" notice to the director without moving the ticket
// or marking the session idle.
func (h *handlers) watchDeferredFinish(ctx context.Context, sessionID int64, d *deferredFinish) {
	ticker := time.NewTicker(h.deferredPollInterval())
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
		if d.waitForNextTurn {
			if h.sessions != nil && d.runID != "" {
				activeRun, running := h.sessions.AgentMarker(sessionID)
				if !running || activeRun != d.runID {
					h.clearDeferredFinish(sessionID, d)
					h.activityMu.Unlock()
					return
				}
			}
			h.maybeNotifyBackgroundWaitLocked(ctx, sess, d)
			h.activityMu.Unlock()
			continue
		}
		harnessID, runID, _, _, busy := h.workerBackgroundBusy(sessionID, sessionActivityReq{})
		if harnessID != d.harness || (d.runID != "" && runID != d.runID) {
			// The agent exited, crashed, or was replaced: don't treat a
			// missing or replacement screen as settled and emit a false finished.
			h.clearDeferredFinish(sessionID, d)
			h.activityMu.Unlock()
			return
		}
		if busy {
			settled = 0
			h.maybeNotifyBackgroundWaitLocked(ctx, sess, d)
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
		req := d.req
		req.State = "finished"
		req.PTYID = d.runID
		var ticketID int64
		ticketID, _, err = h.applySessionActivityLocked(context.Background(), sessionID, req)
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

// maybeNotifyBackgroundWaitLocked sends one director notice once a deferred
// worker has been waiting on background work past d.deadline. Caller holds
// activityMu.
func (h *handlers) maybeNotifyBackgroundWaitLocked(ctx context.Context, sess *db.Session, d *deferredFinish) {
	if d.notified || d.deadline.IsZero() {
		return
	}
	now := time.Now().UTC()
	if now.Before(d.deadline) {
		return
	}
	d.notified = true
	if h.director == nil {
		return
	}
	ticket, err := h.store.GetTicket(ctx, sess.TicketID)
	if err != nil || ticket == nil {
		return
	}
	reason := d.reason
	if reason == "" {
		reason = "background work still running"
	}
	h.notifyWorker(ctx, ticket.BoardID, director.WorkerNotice{
		SessionID: sess.ID,
		RunID:     d.runID,
		Slug:      ticket.Slug,
		State:     "waiting on background work",
		Summary:   fmt.Sprintf("%s after %s", reason, formatBackgroundWait(now.Sub(d.startedAt))),
	})
}

func formatBackgroundWait(d time.Duration) string {
	if d >= time.Minute {
		return strings.TrimSuffix(d.Round(time.Minute).String(), "0s")
	}
	return d.Round(time.Second).String()
}

// workerBackgroundBusy reports whether a worker's turn ended with background
// shells or tasks still running, preferring structured Stop hook fields
// (Claude's background_tasks, agy's fullyIdle) and using the live screen only
// as a fallback. waitForNextTurn is true when the server must wait for the next
// turn's Stop hook rather than finishing as soon as the screen clears.
func (h *handlers) workerBackgroundBusy(sessionID int64, req sessionActivityReq) (harnessID, runID, reason string, waitForNextTurn, busy bool) {
	if h.sessions != nil {
		var running bool
		harnessID, running = h.sessions.AgentHarness(sessionID)
		if running {
			runID, _ = h.sessions.AgentMarker(sessionID)
		} else {
			harnessID = ""
		}
	}
	if req.BackgroundTasks != nil {
		if len(req.BackgroundTasks) > 0 {
			if harnessID == "" {
				harnessID = "claude"
			}
			return harnessID, runID, fmt.Sprintf("%d background task(s) still running", len(req.BackgroundTasks)), true, true
		}
		return harnessID, runID, "", false, false
	}
	if req.FullyIdle != nil {
		if !*req.FullyIdle {
			if harnessID == "" {
				harnessID = "agy"
			}
			return harnessID, runID, "background task(s) still running", true, true
		}
		// Do not trust fullyIdle:true while agy's rendered footer still shows
		// running tasks; fall through to the rendered screen check with
		// screen-settled deferral so the finish lands once they clear.
		if harnessID != "agy" || h.sessions == nil {
			return harnessID, runID, "", false, false
		}
	}
	if h.sessions == nil || (harnessID != "claude" && harnessID != "agy" && harnessID != "opencode" && harnessID != "codex") {
		return harnessID, runID, "", false, false
	}
	raw, cols, rows, err := h.sessions.AgentScreenSize(sessionID)
	if err != nil {
		return "", "", "", false, false
	}
	switch harnessID {
	case "claude":
		if session.ClaudeBackgroundTasksRunning(raw, int(cols), int(rows)) {
			return harnessID, runID, "background shell still running", true, true
		}
	case "agy":
		if session.AgyBackgroundTasksRunning(raw, int(cols), int(rows)) {
			return harnessID, runID, "background task(s) still running", false, true
		}
	case "opencode":
		if session.OpenCodeScreenBusy(raw, int(cols), int(rows)) {
			return harnessID, runID, "background work still running", false, true
		}
	case "codex":
		if session.CodexScreenBusy(raw, int(cols), int(rows)) {
			return harnessID, runID, "background work still running", false, true
		}
	}
	return harnessID, runID, "", false, false
}

// sessionSummaryLine returns a single-line summary for a worker notice.
// For finished notices it prefers the worker's newest closing note written
// during this turn (first meaningful line, avoiding "Friction: none"), else
// falls back to explicit summary / hook last message / transcript (and only
// then the drawn screen, skipping prompt and box-drawing lines), marking when
// no closing note was written.
func (h *handlers) quotaNow() time.Time {
	if h != nil && h.quotas.now != nil {
		return h.quotas.now()
	}
	return time.Now().UTC()
}

// currentAgyTurnMessage returns the current turn's own final assistant message
// from the activity report or, when omitted, from the Antigravity conversation
// DB. When reading the DB it stops at the newest user message and never looks
// past the newest assistant message, so an older turn's banner cannot bleed in.
func (h *handlers) currentAgyTurnMessage(ctx context.Context, sess *db.Session, req sessionActivityReq) string {
	if strings.TrimSpace(req.Summary) != "" {
		return req.Summary
	}
	if strings.TrimSpace(req.LastAssistantMessage) != "" {
		return req.LastAssistantMessage
	}
	if req.ConversationID == "" {
		return ""
	}
	var state session.SandboxState
	if h.sessions != nil {
		state = h.sessions.SessionSandboxState(ctx, sess)
	}
	path := harness.AgyConversationFor(state.Home, req.ConversationID)
	if path == "" {
		return ""
	}
	turns, err := harness.AgyTail(path, 4)
	if err != nil {
		return ""
	}
	for _, t := range slices.Backward(turns) {
		switch t.Role {
		case "user":
			return ""
		case "assistant":
			return t.Text
		}
	}
	return ""
}

// agyBannerEndsText reports whether text ends with an Antigravity quota-limit
// banner (and optional Error ID line). On a live rendered screen, trailing
// prompt, box-drawing, and footer status lines are ignored; in a message,
// nothing meaningful or non-blank may follow.
func agyBannerEndsText(text string, allowStatusTail bool) bool {
	if text == "" {
		return false
	}
	_, tail, ok := usage.ParseAgyTrailingLimit(text)
	if !ok {
		return false
	}
	if !allowStatusTail {
		return strings.TrimSpace(tail) == ""
	}
	for line := range strings.SplitSeq(tail, "\n") {
		if strings.TrimSpace(line) != "" && !session.IsSpinnerOrStatusLine(line) {
			return false
		}
	}
	return true
}

// workerUsageLimitStop reports the active usage limit when an Antigravity
// worker's turn stopped on a quota banner instead of finishing normally.
// Only a banner that actually ends the current turn's own last assistant
// message or the live rendered screen counts, and an expired or previously
// seen banner never synthesizes a new limit. It persists any newly observed
// banner immediately so queue slots and dispatch limits reflect the real reset
// time right away.
func (h *handlers) workerUsageLimitStop(ctx context.Context, sess *db.Session, req sessionActivityReq) *usage.Limit {
	harnessID := sess.Harness
	if h.sessions != nil {
		if id, running := h.sessions.AgentHarness(sess.ID); running && id != "" {
			harnessID = id
		}
	}
	if harnessID == "" && req.ConversationID != "" {
		harnessID = "agy"
	}
	if harnessID != "agy" {
		return nil
	}

	msgText := h.currentAgyTurnMessage(ctx, sess, req)
	msgEndedOnBanner := agyBannerEndsText(msgText, false)

	var screenRaw []byte
	model := sess.Model
	screenEndedOnBanner := false
	if h.sessions != nil {
		if raw, cols, rows, launched, err := h.sessions.AgentScreenModel(sess.ID); err == nil {
			model = launched
			rendered := vtscreen.Render(raw, int(cols), int(rows))
			if agyBannerEndsText(rendered, true) {
				screenRaw = raw
				screenEndedOnBanner = true
			}
		}
	}
	if !msgEndedOnBanner && !screenEndedOnBanner {
		return nil
	}

	now := h.quotaNow()
	raw := screenRaw
	// Prefer the live screen so MergeAgyScreenTracked sees the banner's Error ID
	// instead of first recording a hash-only entry for a substring message.
	if !screenEndedOnBanner {
		raw = []byte(msgText)
	}
	plan := h.agyScreenPlan([]agyScreen{{raw: raw, model: model}}, nil, now)
	// Force the next usageLimits call to re-read the updated screen cache
	// without blocking under activityMu.
	h.quotas.mu.Lock()
	h.quotas.sampled = time.Time{}
	h.quotas.mu.Unlock()

	lim := plan.LimitAt(now).ForModel(model)
	if lim.Until.IsZero() {
		// Never synthesize a new limit from an expired or stale banner.
		return nil
	}
	return &lim
}

func formatUsageLimitNotice(l usage.Limit) string {
	var parts []string
	if l.Group != "" {
		parts = append(parts, l.Group.Label()+" models")
	}
	switch l.Window {
	case "weekly", "monthly":
		parts = append(parts, l.Window+" limit")
	case "session":
		parts = append(parts, "5-hour limit")
	}
	resetText := strings.TrimPrefix(strings.TrimSpace(l.ResetText), "in ")
	switch {
	case !l.Until.IsZero() && resetText != "":
		parts = append(parts, fmt.Sprintf("resets %s (in %s)", l.Until.UTC().Format("2006-01-02 15:04:05Z"), resetText))
	case !l.Until.IsZero():
		parts = append(parts, "resets "+l.Until.UTC().Format("2006-01-02 15:04:05Z"))
	case resetText != "":
		parts = append(parts, "resets in "+resetText)
	}
	return strings.Join(parts, ", ")
}

func (h *handlers) sessionSummaryLine(ctx context.Context, sess *db.Session, ticket *db.Ticket, req sessionActivityReq, turn turnMarker) string {
	if req.State == "finished" {
		if noteLine := h.turnClosingNoteLine(ctx, ticket, turn); noteLine != "" {
			return noteLine
		}
		return withNoClosingNote(h.lastMessageLine(ctx, sess, req))
	}
	return h.lastMessageLine(ctx, sess, req)
}

func (h *handlers) turnClosingNoteLine(ctx context.Context, ticket *db.Ticket, turn turnMarker) string {
	if ticket == nil || (turn.startedAt.IsZero() && !turn.hasNoteCount) {
		return ""
	}
	ft, ok := h.openBoardTicketFile(ctx, ticket)
	if !ok {
		return ""
	}
	if turn.hasNoteCount {
		total := 0
		for _, n := range ft.Notes {
			if strings.EqualFold(strings.TrimSpace(n.Author), "worker") {
				total++
			}
		}
		if total <= turn.priorWorkerNotes {
			return ""
		}
		remaining := total - turn.priorWorkerNotes
		for _, n := range slices.Backward(ft.Notes) {
			if !strings.EqualFold(strings.TrimSpace(n.Author), "worker") {
				continue
			}
			if line := firstSummaryLine(n.Text); line != "" {
				return line
			}
			remaining--
			if remaining <= 0 {
				return ""
			}
		}
		return ""
	}
	// Fallback when no watermark was recorded (e.g. server restart mid-turn).
	cutoff := turn.startedAt.Truncate(time.Second)
	for _, n := range slices.Backward(ft.Notes) {
		if !strings.EqualFold(strings.TrimSpace(n.Author), "worker") {
			continue
		}
		if n.At.Before(cutoff) {
			continue
		}
		if line := firstSummaryLine(n.Text); line != "" {
			return line
		}
	}
	return ""
}

func (h *handlers) lastMessageLine(ctx context.Context, sess *db.Session, req sessionActivityReq) string {
	if line := lastSummaryLine(req.Summary); line != "" {
		return line
	}
	structuredSeen := req.LastAssistantMessage != ""
	if line := lastSummaryLine(req.LastAssistantMessage); line != "" {
		return line
	}
	var state session.SandboxState
	if h.sessions != nil {
		state = h.sessions.SessionSandboxState(ctx, sess)
	}
	if sess.ClaudeSessionID != "" {
		if path := harness.ClaudeTranscriptFor(state.Home, state.Env, sess.ClaudeSessionID); path != "" {
			structuredSeen = true
			if turns, err := harness.ClaudeTail(path, 4); err == nil {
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
	if req.ConversationID != "" {
		if path := harness.AgyConversationFor(state.Home, req.ConversationID); path != "" {
			structuredSeen = true
			if turns, err := harness.AgyTail(path, 4); err == nil {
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
	if !structuredSeen && h.sessions != nil {
		if raw, cols, rows, err := h.sessions.AgentScreenSize(sess.ID); err == nil {
			if line := lastSummaryLine(vtscreen.Render(raw, int(cols), int(rows))); line != "" {
				return line
			}
		}
	}
	return ""
}

func withNoClosingNote(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return noClosingNoteLabel
	}
	suffix := " (" + noClosingNoteLabel + ")"
	limit := director.MaxNoticeSummaryRunes - len([]rune(suffix))
	if runes := []rune(text); len(runes) > limit {
		text = strings.TrimSpace(string(runes[:limit-1])) + "…"
	}
	return text + suffix
}

func firstSummaryLine(s string) string {
	for line := range strings.SplitSeq(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || session.IsSpinnerOrStatusLine(trimmed) {
			continue
		}
		return trimmed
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
