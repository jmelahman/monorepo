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
	switch req.State {
	case "working", "finished", "waiting":
	default:
		return http.StatusBadRequest, errSessionActivityState
	}

	sess, err := h.store.GetSession(ctx, id)
	if err != nil {
		return http.StatusNotFound, err
	}
	// agy's Stop hook fires when the agent's turn ends even while a background
	// task is still running. Keep the worker working (and the ticket in Doing)
	// until the task settles and a later Stop hook reports finished.
	// See REGRESSIONS.md: "agy's Stop hook fires while background tasks still run"
	if req.State == "finished" && h.agyBackgroundTasksRunning(sess) {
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
		return http.StatusInternalServerError, err
	}

	// Push notifications key off the transition from the row read before the
	// update so repeated hooks and Claude's idle Notification reminder stay
	// quiet.
	// See REGRESSIONS.md: "Status hooks repeat, so push notifications key off the transition".
	switch {
	case req.State == "waiting" && sess.Status == db.SessionStatusWorking:
		h.push.NotifySession(sess.ID, push.EventAwaitingPerm)
	case req.State == "finished" &&
		(sess.Status == db.SessionStatusWorking || sess.Status == db.SessionStatusAwaitingPerm):
		h.push.NotifySession(sess.ID, push.EventFinished)
	}

	// Tickets follow their workers between columns; see auto_columns.go.
	switch {
	case req.State == "working" && sess.Status != db.SessionStatusWorking:
		h.autoMoveToDoing(ctx, sess.TicketID, doingFromEarlier)
	case req.State == "finished" && wasWorking(sess.Status):
		h.autoMoveToReview(ctx, sess)
	}

	ticket, _ := h.store.GetTicket(ctx, sess.TicketID)
	var summary string
	if eventKind != "" && ticket != nil {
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

	if ticket != nil {
		boardID := ticket.BoardID
		h.hooks.Fire(&boardID, hookEvent, map[string]string{
			"session_id": strconv.FormatInt(sess.ID, 10),
			"ticket_id":  strconv.FormatInt(sess.TicketID, 10),
		})
		if h.director != nil && eventKind != "" {
			// For "finished", notify even if DB status was already idle
			// (e.g. an agy worker whose Stop hook fired without a prior
			// working hook). For "waiting", ignore repeated notifications
			// and Claude's idle reminder (idle -> waiting).
			notify := req.State == "finished" ||
				(sess.Status != db.SessionStatusAwaitingPerm && sess.Status != db.SessionStatusIdle)
			if notify {
				h.director.NotifyWorker(ctx, boardID, director.WorkerNotice{
					SessionID: sess.ID,
					Slug:      ticket.Slug,
					State:     req.State,
					Summary:   summary,
				})
			}
		}
	}
	return http.StatusOK, nil
}

// agyBackgroundTasksRunning reports whether the session's running agy agent
// still shows a background task on its screen.
func (h *handlers) agyBackgroundTasksRunning(sess *db.Session) bool {
	if h.sessions == nil {
		return false
	}
	harnessID, running := h.sessions.AgentHarness(sess.ID)
	if !running || harnessID != "agy" {
		return false
	}
	raw, err := h.sessions.AgentScreen(sess.ID)
	if err != nil {
		return false
	}
	return session.AgyBackgroundTasksRunning(raw)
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
		if raw, err := h.sessions.AgentScreen(sess.ID); err == nil {
			if line := lastNonEmptyLine(plainText(raw)); line != "" {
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
