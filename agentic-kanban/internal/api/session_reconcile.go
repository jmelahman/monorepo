package api

import (
	"context"
	"log"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/session"
)

const (
	permissionPromptSummary = "Waiting for permission: a prompt is on its screen"
	// reconcileSettleChecks is how many consecutive quiet polls a live Codex
	// screen must remain at its idle prompt before reconciliation converts a
	// working/waiting session to finished. Debouncing prevents transient
	// mid-turn redraws (interim review tables, tool-wait refreshes) from
	// emitting false finish notices while preserving offline-finish recovery.
	reconcileSettleChecks = 3
	reconcileSettleMax    = 6
)

func sameTimePtr(a, b *time.Time) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Equal(*b)
}

func (h *handlers) confirmCodexReconcileFinish(ctx context.Context, sess *db.Session, initial session.ActivityInfo) bool {
	if h.sessions.CodexRolloutTurnActive(sess.ID) {
		return false
	}
	initialRunID, running := h.sessions.AgentMarker(sess.ID)
	if !running {
		return false
	}
	poll := h.deferredPollInterval()
	timer := time.NewTimer(poll)
	defer timer.Stop()

	prevOut := initial.LastOutputAt
	settled := 0
	for range reconcileSettleMax {
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
		}
		if h.sessions.CodexRolloutTurnActive(sess.ID) {
			return false
		}
		curRunID, running := h.sessions.AgentMarker(sess.ID)
		if !running || (initialRunID != "" && curRunID != initialRunID) {
			return false
		}
		cur := h.sessions.SessionActivity(sess.ID, sess.Status)
		if cur.State != session.ActivityWaitingForInput {
			return false
		}
		if !sameTimePtr(prevOut, cur.LastOutputAt) {
			prevOut = cur.LastOutputAt
			settled = 0
		} else {
			settled++
			if settled >= reconcileSettleChecks {
				return true
			}
		}
		timer.Reset(poll)
	}
	return false
}

// reconcileSessionActivity re-derives live activity for a running worker from
// its rendered screen and session row. A sessionID of 0 reconciles every
// active session, which runs after startup autostart; a positive id is used
// when a client reconnects to a live PTY.
//
// Any active session can be stale after hooks or notices failed to reach the
// server (an outage, a restart, or a status-line repaint keeping output
// recent). If the rendered screen now shows the ready prompt, apply the missed
// finished report; if it shows a permission prompt, apply waiting; if it is
// busy again (for example after an awaiting_perm prompt was approved while
// disconnected), apply working. The target DB status is the dedupe: a later
// startup or reconnect sees the row already in that state and sends nothing
// again.
// See REGRESSIONS.md: "Server restart reconciles worker activity and idle prompts".
func (h *handlers) reconcileSessionActivity(ctx context.Context, sessionID int64) {
	if h == nil || h.store == nil || h.sessions == nil {
		return
	}
	var sessions []db.Session
	if sessionID > 0 {
		sess, err := h.store.GetSession(ctx, sessionID)
		if err != nil {
			return
		}
		sessions = []db.Session{*sess}
	} else {
		list, err := h.store.ListActiveSessions(ctx)
		if err != nil {
			log.Printf("reconcile session activity: list active sessions: %v", err)
			return
		}
		sessions = list
	}
	for i := range sessions {
		h.reconcileOneSessionActivity(ctx, &sessions[i])
	}
}

func (h *handlers) reconcileOneSessionActivity(ctx context.Context, sess *db.Session) {
	// The startup path lists active sessions, but a positive-ID reconnect
	// loads its row directly. Never resurrect a stopped or errored session
	// from a lingering PTY.
	switch sess.Status {
	case db.SessionStatusStarting, db.SessionStatusIdle, db.SessionStatusWorking, db.SessionStatusAwaitingPerm:
	default:
		return
	}
	if !h.sessions.AgentRunning(sess.ID) {
		return
	}
	info := h.sessions.SessionActivity(sess.ID, sess.Status)
	var (
		req        sessionActivityReq
		wantStatus string
	)
	switch info.State {
	case session.ActivityWaitingForInput:
		req = sessionActivityReq{State: "finished"}
		wantStatus = db.SessionStatusIdle
	case session.ActivityPromptBlocked:
		req = sessionActivityReq{State: "waiting", Summary: permissionPromptSummary}
		wantStatus = db.SessionStatusAwaitingPerm
	case session.ActivityWorking:
		req = sessionActivityReq{State: "working"}
		wantStatus = db.SessionStatusWorking
	default:
		return
	}
	if sess.Status == wantStatus {
		return
	}
	if info.Harness == "codex" && info.State == session.ActivityWaitingForInput {
		if !h.confirmCodexReconcileFinish(ctx, sess, info) {
			return
		}
	}
	h.activityMu.Lock()
	fresh, err := h.store.GetSession(ctx, sess.ID)
	if err != nil || fresh.Status != sess.Status || fresh.Status == wantStatus {
		h.activityMu.Unlock()
		return
	}
	ticketID, _, err := h.applySessionActivityLocked(ctx, sess.ID, req)
	h.activityMu.Unlock()
	if err != nil {
		log.Printf("session %d: reconcile activity: %v", sess.ID, err)
		return
	}
	if ticketID > 0 {
		h.publishTicketProgress(ctx, ticketID)
	}
}
