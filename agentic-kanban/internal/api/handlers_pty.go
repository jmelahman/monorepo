package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/session"
)

// PTY

func (h *handlers) wsPTY(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	sess, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	if h.refuseAgentRunOnUntriaged(w, r, sess.TicketID) {
		return
	}
	// ?attach=existing joins the agent only if one is already running:
	// attaching otherwise launches it, and a client that only opened the
	// ticket must not start an agent. See REGRESSIONS.md: "Opening a ticket
	// starts its agent".
	running := h.sessions.AgentRunning(sess.ID)
	if r.URL.Query().Get("attach") == "existing" && !running {
		h.httpError(w, errors.New("no agent is running for this session"), http.StatusConflict)
		return
	}
	if h.paused() && !running {
		h.httpError(w, director.ErrPaused, http.StatusConflict)
		return
	}
	harnessID, cmd, err := h.agentCommand(r.Context(), sess)
	if err != nil {
		h.httpError(w, err, http.StatusInternalServerError)
		return
	}
	if running {
		// Reconnecting to a live agent re-derives its state before the
		// attachment goes live: it may have gone idle, stopped at a prompt,
		// or resumed working while no client or server was delivering
		// notices. Do it before AttachAgent, which only returns on disconnect
		// (when r.Context() may already be canceled), and with a context not
		// tied to the socket. See REGRESSIONS.md: "Server restart reconciles
		// worker activity and idle prompts".
		reconcileCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
		h.reconcileSessionActivity(reconcileCtx, sess.ID)
		cancel()
	}
	if !running {
		if code, err := h.startCappedAgent(r.Context(), sess, harnessID, cmd); err != nil {
			h.httpError(w, err, code)
			if code != http.StatusTooManyRequests {
				h.reconcileAfterAttach(r.Context(), sess)
			}
			return
		}
	}
	if err := h.sessions.AttachAgent(r.Context(), sess, w, r, harnessID, cmd, sess.WorkspaceDir()); err != nil {
		h.reconcileAfterAttach(r.Context(), sess)
		return
	}
}

// startCappedAgent checks Antigravity quota and starts the session's agent when a global worker cap is set
// and has room, so that AttachAgent then joins it. AttachAgent would start it
// too, but only returns on disconnect, and the budget lock has to be held from
// the check until the agent counts. With no global cap it does nothing and
// AttachAgent starts the agent.
func (h *handlers) startCappedAgent(ctx context.Context, sess *db.Session, harnessID string, cmd []string) (int, error) {
	h.budget.Lock()
	defer h.budget.Unlock()
	if harnessID == "agy" {
		if code, err := h.checkAgyQuota(ctx, harness.AgyCommandModel(cmd)); err != nil {
			return code, err
		}
	}
	caps, err := h.store.WorkerCaps(ctx)
	if err != nil {
		return http.StatusInternalServerError, err
	}
	if caps.Empty() {
		return 0, nil
	}
	if err := h.checkWorkerCaps(ctx, []db.Session{*sess}, harnessID); err != nil {
		return workerCapsStatus(err), err
	}
	if _, err := h.sessions.StartAgent(ctx, sess, harnessID, cmd, sess.WorkspaceDir()); err != nil {
		return http.StatusInternalServerError, err
	}
	return 0, nil
}

// checkAgyQuota is shared by the terminal start and its HTTP preflight.
func (h *handlers) checkAgyQuota(ctx context.Context, model string) (int, error) {
	quotas, err := h.usageLimits(ctx, true)
	if err != nil {
		return http.StatusInternalServerError, err
	}
	if l := quotas["agy"].ForModel(model); !l.Until.IsZero() {
		return http.StatusTooManyRequests, fmt.Errorf("agy %s", l.Status())
	}
	return 0, nil
}

// boardProjectPath returns the monorepo subproject directory for b, or "".
func boardProjectPath(b *db.Board) string {
	if b == nil || b.RepoPath == "" {
		return ""
	}
	dir, err := session.NormalizeProjectDir(b.ProjectDir)
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(b.RepoPath, filepath.FromSlash(dir))
}

// agentCommand returns the session's harness and the argv that starts its
// agent, resuming its last conversation where it can. cmd[0] is resolved
// against KANBAN_AGENTS_BIN (or [agents].bin_dir) when set, else PATH.
func (h *handlers) agentCommand(ctx context.Context, sess *db.Session) (string, []string, error) {
	repoPath, projectPath := "", ""
	if board, err := h.boardForSession(ctx, sess); err == nil && board != nil {
		repoPath = board.RepoPath
		projectPath = boardProjectPath(board)
	}
	resolved := harness.ForSession(sess.Harness, repoPath)
	cmd, err := harness.ResolveCommand(resolved.PTYCommand)
	if err != nil {
		return "", nil, err
	}
	model := strings.TrimSpace(sess.Model)
	if model == "" {
		model = harness.ModelForFrom(repoPath, projectPath, resolved.ID)
	}
	cmd = resolved.CommandWithModel(cmd, model)
	// Resume the prior Claude Code conversation when we have its UUID. The
	// SessionStart hook in .claude/settings.local.json captures the UUID on
	// every launch, so this preserves the conversation across container
	// restarts. Other harnesses don't have an equivalent flag, so this is
	// gated on the resolved harness ID.
	//
	// SessionStart fires the moment `claude` boots — before any prompt is
	// submitted and before claude flushes a transcript file. If the user
	// restarts the container in that window, the DB holds a UUID that has
	// no matching `~/.claude/projects/*/<uuid>.jsonl`, and `claude --resume`
	// bombs out with "No conversation found with session ID". Verify the
	// transcript exists on disk before resuming; clear the dead UUID so the
	// UI stops advertising it and the next launch starts cleanly.
	if resolved.ID == "claude" && sess.ClaudeSessionID != "" {
		state := h.sessions.SessionSandboxState(ctx, sess)
		if claudeTranscriptExists(state.Home, state.Env, sess.ClaudeSessionID) {
			cmd = append(append([]string(nil), cmd...), "--resume", sess.ClaudeSessionID)
		} else {
			if err := h.store.UpdateClaudeSessionID(ctx, sess.ID, ""); err != nil {
				log.Printf("clear stale claude_session_id for session %d: %v", sess.ID, err)
			} else {
				h.publishSessionUpdated(ctx, sess.ID)
			}
		}
	}
	return resolved.ID, cmd, nil
}

// reconcileAfterAttach runs when attaching to a session's container failed.
// The usual cause is a container that died while the row still claims a live
// session; Reconcile flips such rows to stopped, and the board is told so its
// cards stop advertising a session that isn't there.
func (h *handlers) reconcileAfterAttach(ctx context.Context, sess *db.Session) {
	fresh, err := h.sessions.Reconcile(ctx, sess)
	if err != nil {
		log.Printf("reconcile session %d after attach failure: %v", sess.ID, err)
		return
	}
	if fresh.Status != sess.Status {
		h.publishSessionUpdated(ctx, sess.ID)
	}
}

// claudeTranscriptExists reports whether Claude Code has a persisted JSONL
// transcript for the given session UUID on the host's `~/.claude/projects/`
// tree (bind-mounted into the container by ClaudeConfigMounts). The
// project subdirectory name encodes the cwd Claude saw at launch, which
// from inside the session container is just `/workspace` — but rather
// than couple to that encoding, glob across all project directories
// since the UUID is unique. Returns false on any I/O error so callers
// fall back to launching `claude` fresh.
func claudeTranscriptExists(stateHome string, env map[string]string, uuid string) bool {
	return harness.ClaudeTranscriptFor(stateHome, env, uuid) != ""
}

func (h *handlers) wsShell(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	sess, err := h.store.GetSession(r.Context(), id)
	if err != nil {
		h.httpError(w, err, 404)
		return
	}
	if err := h.sessions.AttachShell(r.Context(), sess, w, r, sess.WorkspaceDir()); err != nil {
		h.reconcileAfterAttach(r.Context(), sess)
	}
}
