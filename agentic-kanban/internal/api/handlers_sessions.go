package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	gh "github.com/jmelahman/kanban/internal/github"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/push"
	"github.com/jmelahman/kanban/internal/session"
)

// Sessions

func (h *handlers) ensureSession(w http.ResponseWriter, r *http.Request) {
	req, err := decodeEnsureReq(r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	t, board, code, err := h.ticketBoard(r.Context(), pathID(r))
	if err != nil {
		h.httpError(w, err, code)
		return
	}
	h.ensureAndReply(w, r, board, t, req.Harness)
}

// ensureBoardSession is ensureSession for a ticket named by slug or id on a
// board: POST /api/boards/{id}/session.
func (h *handlers) ensureBoardSession(w http.ResponseWriter, r *http.Request) {
	req, err := decodeEnsureReq(r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	board, err := h.store.GetBoard(r.Context(), pathID(r))
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			h.httpError(w, fmt.Errorf("board %d is not known yet (no such board in the database)", pathID(r)), 404)
			return
		}
		h.httpError(w, fmt.Errorf("load board %d: %w", pathID(r), err), 500)
		return
	}
	t, err := h.findTicket(r.Context(), board.ID, req.Ticket)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	h.ensureAndReply(w, r, board, t, req.Harness)
}

type ensureSessionReq struct {
	// Ticket is the ticket's slug or id (POST /api/boards/{id}/session only).
	Ticket string `json:"ticket,omitempty"`
	// Harness, when set, is stored as the session's harness before its
	// agent starts.
	Harness string `json:"harness,omitempty"`
}

// decodeEnsureReq reads an ensure request; the body is optional.
func decodeEnsureReq(r *http.Request) (ensureSessionReq, error) {
	req, err := decodeBody[ensureSessionReq](r)
	if err != nil && !errors.Is(err, io.EOF) {
		return req, err
	}
	req.Harness = strings.TrimSpace(req.Harness)
	if req.Harness != "" && !harness.IsKnown(req.Harness) {
		return req, fmt.Errorf("unknown harness %q", req.Harness)
	}
	return req, nil
}

func (h *handlers) ensureAndReply(w http.ResponseWriter, r *http.Request, board *db.Board, t *db.Ticket, harnessID string) {
	sess, err := h.sessions.Ensure(r.Context(), board, t)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	if harnessID != "" {
		if sess, err = h.setSessionHarness(r.Context(), sess, harnessID); err != nil {
			h.httpError(w, err, 500)
			return
		}
	}
	h.publishSessionUpdated(r.Context(), sess.ID)
	writeJSON(w, 201, sess)
}

func (h *handlers) startSession(w http.ResponseWriter, r *http.Request) {
	h.sessionStartOrRestart(w, r, h.sessions.Start, false)
}

func (h *handlers) restartSession(w http.ResponseWriter, r *http.Request) {
	h.sessionStartOrRestart(w, r, h.sessions.Restart, true)
}

func (h *handlers) sessionStartOrRestart(
	w http.ResponseWriter, r *http.Request,
	action func(context.Context, int64) (*db.Session, error),
	cancelDeferred bool,
) {
	id := pathID(r)
	if h.paused() {
		h.httpError(w, director.ErrPaused, http.StatusConflict)
		return
	}
	if err := h.directorMaySession(r, board.ActWorkers); err != nil {
		h.httpError(w, err, http.StatusForbidden)
		return
	}
	if before, err := h.store.GetSession(r.Context(), id); err == nil {
		if h.refuseAgentRunOnUntriaged(w, r, before.TicketID) {
			return
		}
	}
	if cancelDeferred {
		h.cancelDeferredFinishForStop(id)
	}
	sess, err := action(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	h.publishSessionUpdated(r.Context(), sess.ID)
	h.autoMoveToDoing(r.Context(), sess.TicketID, doingFromEarlier)
	h.publishTicketProgress(r.Context(), sess.TicketID)
	writeJSON(w, 200, sess)
}

func (h *handlers) stopSession(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	if err := h.directorMaySession(r, board.ActWorkers); err != nil {
		h.httpError(w, err, http.StatusForbidden)
		return
	}
	if actor := r.Header.Get(ActorHeader); actor != "" {
		h.feed.Attribute(id, actor)
	}
	before, _ := h.store.GetSession(r.Context(), id)
	h.cancelDeferredFinishForStop(id)
	if err := h.sessions.Stop(r.Context(), id); err != nil {
		h.httpError(w, err, 500)
		return
	}
	h.publishSessionUpdated(r.Context(), id)
	if before != nil && wasWorking(before.Status) {
		h.autoMoveToReview(r.Context(), before)
	}
	if before != nil {
		h.publishTicketProgress(r.Context(), before.TicketID)
	}
	w.WriteHeader(http.StatusNoContent)
}

// stopSessionForTicket best-effort stops any session attached to ticketID.
// No-op when no session exists; lookup or stop errors are swallowed since
// callers use it as fire-and-forget before archiving.
func (h *handlers) stopSessionForTicket(ctx context.Context, ticketID int64) {
	if err := h.stopSessionForTicketErr(ctx, ticketID); err != nil {
		log.Printf("stop session for ticket %d: %v", ticketID, err)
	}
}

func (h *handlers) stopSessionForTicketErr(ctx context.Context, ticketID int64) error {
	sess, err := h.store.GetSessionByTicket(ctx, ticketID)
	if errors.Is(err, db.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	h.cancelDeferredFinishForStop(sess.ID)
	if h.sessions == nil {
		return nil
	}
	return h.sessions.Stop(ctx, sess.ID)
}

// destroySessionForTicket is the delete-time counterpart of
// stopSessionForTicket: it tears down container + worktree rather than
// just stopping the agent.
func (h *handlers) destroySessionForTicket(ctx context.Context, ticketID int64) {
	if err := h.destroySessionForTicketErr(ctx, ticketID); err != nil {
		log.Printf("destroy session for ticket %d: %v", ticketID, err)
	}
}

func (h *handlers) destroySessionForTicketErr(ctx context.Context, ticketID int64) error {
	sess, err := h.store.GetSessionByTicket(ctx, ticketID)
	if errors.Is(err, db.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	h.cancelDeferredFinishForStop(sess.ID)
	if h.sessions == nil {
		return nil
	}
	return h.sessions.Destroy(ctx, sess.ID)
}

// sessionLifecycle adapts the handlers' teardown (including deferred finish
// and auto-review cancellation) to filesync's session hook.
type sessionLifecycle struct{ h *handlers }

func (l sessionLifecycle) StopSessionForTicket(ctx context.Context, ticketID int64) error {
	return l.h.stopSessionForTicketErr(ctx, ticketID)
}

// CleanupArchivedSessionForTicket removes the archived ticket's worktree if
// safe, after filesync has stopped its session and written the archive.
func (l sessionLifecycle) CleanupArchivedSessionForTicket(ctx context.Context, ticketID int64) error {
	l.h.cleanupArchivedSessionForTicket(ctx, ticketID)
	return nil
}

func (l sessionLifecycle) DestroySessionForTicket(ctx context.Context, ticketID int64) error {
	return l.h.destroySessionForTicketErr(ctx, ticketID)
}

// publishSessionUpdated emits a "session_updated" event on the board's
// channel. Always refetches the session from the DB before publishing
// so concurrent writes (e.g. the GitHub PR poller writing pr_number /
// pr_url while a handler is mid-mutation) are reflected on the wire.
// Publishing a stale in-memory snapshot is what caused PR fields to
// disappear from the live UI until the page was refreshed.
// Best-effort: silently no-ops if the session or its ticket can't be
// resolved so callers can use it as fire-and-forget.
func (h *handlers) publishSessionUpdated(ctx context.Context, sessionID int64) {
	sess, err := h.store.GetSession(ctx, sessionID)
	if err != nil || sess == nil {
		return
	}
	t, err := h.store.GetTicket(ctx, sess.TicketID)
	if err != nil || t == nil {
		return
	}
	if h.isSessionReviewing(sess.ID) {
		sess.Status = db.SessionStatusReviewing
		sess.Activity = session.ActivityReviewing
	}
	h.bus.Publish(t.BoardID, "session_updated", sess)
}

// publishAgentExit tells open boards an agent ended, so a crash shows without a
// refresh. The broker may still be registered, so it states the activity.
func (h *handlers) publishAgentExit(sessionID int64) {
	ctx := context.Background()
	sess, err := h.store.GetSession(ctx, sessionID)
	if err != nil {
		return
	}
	t, err := h.store.GetTicket(ctx, sess.TicketID)
	if err != nil {
		return
	}
	sess.Activity = session.ActivityExited
	h.bus.Publish(t.BoardID, "session_updated", sess)
}

// sessionSummaryResp is an instance-wide count of running sessions, broken
// down by status. Running is the sum of the four active states; stopped and
// error sessions are excluded.
type sessionSummaryResp struct {
	Running      int `json:"running"`
	Working      int `json:"working"`
	AwaitingPerm int `json:"awaiting_perm"`
	Idle         int `json:"idle"`
	Starting     int `json:"starting"`
}

// sessionSummary returns the count of currently-running containers across all
// boards, grouped by status. The frontend header polls this for an at-a-glance
// indicator, so it stays a single cheap GROUP BY rather than a per-board scan.
func (h *handlers) sessionSummary(w http.ResponseWriter, r *http.Request) {
	counts, err := h.store.CountSessionsByStatus(r.Context())
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	resp := sessionSummaryResp{
		Working:      counts[db.SessionStatusWorking],
		AwaitingPerm: counts[db.SessionStatusAwaitingPerm],
		Idle:         counts[db.SessionStatusIdle],
		Starting:     counts[db.SessionStatusStarting],
	}
	resp.Running = resp.Working + resp.AwaitingPerm + resp.Idle + resp.Starting
	writeJSON(w, 200, resp)
}

type updateSessionStatusReq struct {
	Status string `json:"status"`
}

// updateSessionStatus is called by Claude Code hooks running inside the session
// container to report the active state of the agent (working/idle/awaiting_perm).
// Other statuses (stopped/starting/error) are owned by the session manager and
// rejected here.
func (h *handlers) updateSessionStatus(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	req, err := decodeBody[updateSessionStatusReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	var hookEvent string
	switch req.Status {
	case db.SessionStatusWorking:
		hookEvent = hooks.EventSessionWorking
	case db.SessionStatusIdle:
		hookEvent = hooks.EventSessionIdle
	case db.SessionStatusAwaitingPerm:
		hookEvent = hooks.EventSessionAwaitingPerm
	default:
		h.httpError(w, errors.New("status must be working, idle, or awaiting_perm"), 400)
		return
	}
	sess, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	if sess.Status == db.SessionStatusStopped || sess.Status == db.SessionStatusError {
		// A late hook must not resurrect a session whose sandbox is gone.
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err := h.store.UpdateSessionStatus(r.Context(), id, req.Status); err != nil {
		if errors.Is(err, db.ErrSessionInactive) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		h.httpError(w, err, 500)
		return
	}
	h.publishSessionUpdated(r.Context(), sess.ID)
	h.publishTicketProgress(r.Context(), sess.TicketID)
	// sess is the row from before the update, so these fire on a
	// transition: hooks re-report the same status freely and must not
	// re-notify. Claude's Notification hook also reports awaiting_perm when
	// a finished agent has sat idle for a minute, which would follow every
	// "finished" with a bogus permission alert, so idle → awaiting_perm
	// stays quiet. A turn that paused for a permission prompt can still be
	// awaiting_perm when it ends (worktrees without the PostToolUse hook
	// never go back to working), so that counts as finishing too.
	switch {
	case req.Status == db.SessionStatusAwaitingPerm && sess.Status == db.SessionStatusWorking:
		h.push.NotifySession(sess.ID, push.EventAwaitingPerm)
	case req.Status == db.SessionStatusIdle &&
		(sess.Status == db.SessionStatusWorking || sess.Status == db.SessionStatusAwaitingPerm):
		h.push.NotifySession(sess.ID, push.EventFinished)
	}
	if t, _ := h.store.GetTicket(r.Context(), sess.TicketID); t != nil {
		boardID := t.BoardID
		h.hooks.Fire(&boardID, hookEvent, map[string]string{
			"session_id": strconv.FormatInt(sess.ID, 10),
			"ticket_id":  strconv.FormatInt(sess.TicketID, 10),
		})
		if h.director != nil {
			runID, _ := h.sessions.AgentMarker(sess.ID)
			switch {
			case req.Status == db.SessionStatusAwaitingPerm && sess.Status == db.SessionStatusWorking:
				h.activityMu.Lock()
				h.notifyWorker(r.Context(), boardID, director.WorkerNotice{
					SessionID: sess.ID,
					RunID:     runID,
					Slug:      t.Slug,
					State:     "waiting",
					Summary:   h.sessionSummaryLine(r.Context(), sess, t, sessionActivityReq{State: "waiting"}, turnMarker{}),
				})
				h.activityMu.Unlock()
			case req.Status == db.SessionStatusIdle &&
				(sess.Status == db.SessionStatusWorking || sess.Status == db.SessionStatusAwaitingPerm):
				h.activityMu.Lock()
				turn := h.takeTurnStartLocked(sess.ID)
				h.notifyWorker(r.Context(), boardID, director.WorkerNotice{
					SessionID: sess.ID,
					RunID:     runID,
					Slug:      t.Slug,
					State:     "finished",
					Summary:   h.sessionSummaryLine(r.Context(), sess, t, sessionActivityReq{State: "finished"}, turn),
				})
				h.activityMu.Unlock()
			}
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

type updateClaudeSessionIDReq struct {
	ClaudeSessionID string `json:"claude_session_id"`
}

// claudeSessionIDPattern matches the UUID format Claude Code writes for its
// per-conversation transcript filenames (`~/.claude/projects/.../<uuid>.jsonl`).
// Strict-ish: hyphenated 8-4-4-4-12 hex, case-insensitive. Anything else is a
// hook misconfiguration and we reject it so we never persist a value we can't
// later pass to `claude --resume`.
var claudeSessionIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// updateClaudeSessionID is called by the Claude Code SessionStart hook running
// inside the session container to report the UUID of the active conversation.
// Stored so subsequent `claude` launches resume the same transcript across
// container/Kanban restarts. Same trust model as updateSessionStatus — the
// session is identified by URL path, no auth.
func (h *handlers) updateClaudeSessionID(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	req, err := decodeBody[updateClaudeSessionIDReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	uuid := strings.TrimSpace(req.ClaudeSessionID)
	if !claudeSessionIDPattern.MatchString(uuid) {
		h.httpError(w, errors.New("claude_session_id must be a UUID"), 400)
		return
	}
	if err := h.store.UpdateClaudeSessionID(r.Context(), id, uuid); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			h.httpError(w, err, 404)
			return
		}
		h.httpError(w, err, 500)
		return
	}
	// Push the updated session out over SSE so the InfoPanel's "Claude
	// session" row reflects the UUID without a page reload. Without this,
	// stores seeded from a stale boardState fetch keep displaying the
	// pre-UUID session and the "resume" plumbing looks broken to users.
	h.publishSessionUpdated(r.Context(), id)
	w.WriteHeader(http.StatusNoContent)
}

type updateSessionBranchReq struct {
	BranchName string `json:"branch_name"`
}

// updateSessionBranch re-points a session at a different git branch. The use
// case is a session that pivots onto a new branch (the agent pushes a new
// branch and opens a PR from it) — re-pointing makes kanban surface that PR's
// GitHub events on the ticket. This is a metadata-only re-point of
// branch_name, not a git rename; kanban never touches GitHub. Because the
// GitHub poller associates sessions to PRs purely by branch name, the DB layer
// clears the cached pr_* fields so the stale old-branch PR disappears and the
// poller repopulates fresh data for the new branch on its next tick.
func (h *handlers) updateSessionBranch(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	req, err := decodeBody[updateSessionBranchReq](r)
	if err != nil {
		h.httpError(w, err, 400)
		return
	}
	branch := strings.TrimSpace(req.BranchName)
	if branch == "" {
		h.httpError(w, errors.New("branch_name cannot be empty"), 400)
		return
	}
	// Lightweight format guard. We don't require the branch to exist locally or
	// remotely (the agent may not have pushed yet), but reject values git would
	// never accept as a ref name so a typo can't wedge the poller's matching.
	if strings.ContainsAny(branch, " \t") || strings.HasPrefix(branch, "-") || strings.Contains(branch, "..") {
		h.httpError(w, errors.New("branch_name is not a valid branch name"), 400)
		return
	}
	sess, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	// No-op when unchanged: re-saving the same value shouldn't needlessly clear
	// the cached pr_* fields and trigger a poll round-trip to repopulate them.
	if branch == sess.BranchName {
		writeJSON(w, 200, sess)
		return
	}
	if err := h.store.RepointSessionBranch(r.Context(), id, branch); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			h.httpError(w, err, 404)
			return
		}
		h.httpError(w, err, 500)
		return
	}
	// Push the re-pointed session out over SSE so other clients' InfoPanels
	// reflect the new branch (and the now-cleared PR section) without a reload.
	h.publishSessionUpdated(r.Context(), id)
	fresh, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	writeJSON(w, 200, fresh)
}

func (h *handlers) prDetail(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	sess, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	if sess.PRNumber == nil || *sess.PRNumber == 0 {
		h.httpError(w, errors.New("session has no pull request"), 404)
		return
	}
	board, err := h.boardForSession(r.Context(), sess)
	if err != nil {
		h.httpError(w, err, 500)
		return
	}
	repoPath := board.RepoPath
	if repoPath == "" {
		h.httpError(w, errors.New("no repo path for session"), 400)
		return
	}
	detail, err := gh.FetchPRDetail(r.Context(), repoPath, *sess.PRNumber)
	if err != nil {
		h.httpError(w, err, 502)
		return
	}
	writeJSON(w, 200, detail)
}
