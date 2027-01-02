package session

import (
	"context"
	"log"
	"os"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/git"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/ptyhold"
	"github.com/jmelahman/kanban/internal/sandbox"
)

// Reconcile squares a session row with the live sandboxes. The row's status
// and container_id (the sandbox id) are only ever written by kanban's own
// lifecycle calls, and sandboxes end with the server, so after a restart
// every row that was running claims a sandbox nothing is behind. Every
// consumer of that row would then act on the lie: `kanban ticket attach`
// would skip the start and the attach would fail.
//
// When the recorded sandbox is gone, the session is stopped through the
// normal Stop path (which clears the id and tears down brokers), and the
// refreshed row is returned so callers see a stopped session they can
// start. Rows that don't claim a live sandbox (stopped, error, no id) and
// in-flight starts are left alone, as is any row whose probe fails.
//
// See REGRESSIONS.md: "`sessions` rows don't track sandbox liveness".
func (m *Manager) Reconcile(ctx context.Context, sess *db.Session) (*db.Session, error) {
	if m.containerRunning == nil || sess.ContainerID == nil || *sess.ContainerID == "" {
		return sess, nil
	}
	switch sess.Status {
	case db.SessionStatusStopped, db.SessionStatusError, db.SessionStatusStarting:
		return sess, nil
	}
	running, err := m.containerRunning(ctx, *sess.ContainerID)
	if err != nil {
		log.Printf("session %d: inspect container %s: %v", sess.ID, *sess.ContainerID, err)
		return sess, nil
	}
	if running {
		return sess, nil
	}
	// The caller's row may be stale. Stop drops the sandbox before it
	// updates the row, so a session the user is stopping (or has just
	// stopped) looks exactly like a crashed one from here. Leave those to
	// the Stop that owns them, and never report them as failures.
	fresh, err := m.store.GetSession(ctx, sess.ID)
	if err != nil {
		return nil, err
	}
	if fresh.ContainerID == nil || *fresh.ContainerID != *sess.ContainerID {
		return fresh, nil
	}
	if _, busy := m.reconciling.LoadOrStore(sess.ID, struct{}{}); busy || m.userStopping(sess.ID) {
		if !busy {
			m.reconciling.Delete(sess.ID)
		}
		return fresh, nil
	}
	defer m.reconciling.Delete(sess.ID)
	log.Printf("session %d: container %s is no longer running; marking the session stopped", sess.ID, *sess.ContainerID)
	if err := m.stop(ctx, sess.ID, db.AttemptCrashed); err != nil {
		return nil, err
	}
	if m.onFailure != nil {
		m.onFailure(sess.ID)
	}
	return m.store.GetSession(ctx, sess.ID)
}

// SandboxGone reports whether sess's row claims a sandbox that is no longer
// there, as after a server restart. Unlike Reconcile it changes nothing.
func (m *Manager) SandboxGone(ctx context.Context, sess *db.Session) bool {
	if m.containerRunning == nil || sess.ContainerID == nil || *sess.ContainerID == "" || sess.Status == db.SessionStatusStarting {
		return false
	}
	running, err := m.containerRunning(ctx, *sess.ContainerID)
	return err == nil && !running
}

func (m *Manager) userStopping(sessionID int64) bool {
	v, ok := m.userStops.Load(sessionID)
	if !ok {
		return false
	}
	n, ok := v.(*atomic.Int32)
	return ok && n.Load() > 0
}

// endPTYTimeout bounds how long a harness switch waits for the old agent to
// go away: endPTYProcess gives it about five seconds after SIGHUP.
const endPTYTimeout = 15 * time.Second

// StopAgentUnless stops the session's running agent (the harness CLI) unless
// it was launched with harnessID, so the next agent attach starts that
// harness instead. The container, worktree and shell are left alone. Reports
// whether an agent was stopped.
//
// Closing the broker hangs up the agent's terminal; its process group is
// then killed if it lingers, so the old agent can't keep running unseen. A working/awaiting_perm status it reported is
// reset to idle, since it will never send the matching idle.
//
// See REGRESSIONS.md: "Closing a PTY broker doesn't end its process".
func (m *Manager) StopAgentUnless(ctx context.Context, sessionID int64, harnessID string) bool {
	b := m.brokers.closeAgentUnless(sessionID, harnessID)
	if b == nil {
		return false
	}
	m.closeAttempt(sessionID, b.marker, db.AttemptHandedOff, time.Now())
	// Finish the job even if the request that asked for it goes away.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), endPTYTimeout)
	defer cancel()
	if m.endPTY != nil {
		if err := m.endPTY(ctx, b); err != nil {
			log.Printf("session %d: stop %s agent: %v", sessionID, b.harness, err)
		}
	}
	if _, err := m.store.ResetSessionActivity(ctx, sessionID); err != nil {
		log.Printf("session %d: reset status after stopping agent: %v", sessionID, err)
	}
	return true
}

type ptyEnder interface {
	End(ctx context.Context, grace time.Duration) error
}

// endPTYProcess is the default endPTY: it hangs up the broker's terminal
// and kills the process group if it is still there five seconds later.
func endPTYProcess(ctx context.Context, b *sessionPTY) error {
	p, ok := b.currentProc().(ptyEnder)
	if !ok {
		return nil
	}
	return p.End(ctx, 5*time.Second)
}

// endExtraHolders stops any other live PTY holders (and, when systemd scopes
// are in use, transient scopes) belonging to sessionID so orphaned holders
// from prior crashes or stalls are cleaned up on Stop.
func (m *Manager) endExtraHolders(ctx context.Context, sessionID int64) {
	m.brokers.mu.Lock()
	ptyDir := m.brokers.ptyDir
	includeScopes := len(m.brokers.holderCmd) == 0
	m.brokers.mu.Unlock()
	if ptyDir == "" || sessionID <= 0 {
		return
	}
	for _, desc := range ptyhold.EndSessionHolders(ctx, ptyDir, sessionID, 5*time.Second, includeScopes) {
		log.Printf("session %d: ended extra %s", sessionID, desc)
	}
}

// Stop ends the session's processes and drops its sandbox; the worktree is
// preserved.
func (m *Manager) Stop(ctx context.Context, sessionID int64) error {
	v, _ := m.userStops.LoadOrStore(sessionID, new(atomic.Int32))
	n, ok := v.(*atomic.Int32)
	if !ok {
		n = new(atomic.Int32)
	}
	n.Add(1)
	defer n.Add(-1)
	return m.stop(ctx, sessionID, db.AttemptStopped)
}

// stop is Stop without the user-initiated marker, for Reconcile. ending is how
// a running agent's attempt ended.
func (m *Manager) stop(ctx context.Context, sessionID int64, ending string) error {
	sess, err := m.store.GetSession(ctx, sessionID)
	if err != nil {
		return err
	}
	// Hang up every PTY and give its process a moment to go.
	for _, b := range m.brokers.closeFor(sessionID) {
		if b.key.kind == "agent" {
			m.closeAttempt(sessionID, b.marker, ending, time.Now())
		}
		if m.endPTY != nil {
			if err := m.endPTY(ctx, b); err != nil {
				log.Printf("session %d: end %s: %v", sessionID, b.key.kind, err)
			}
		}
	}
	m.endExtraHolders(ctx, sessionID)
	m.sbMu.Lock()
	delete(m.sandboxes, sessionID)
	m.sbMu.Unlock()
	now := time.Now().Unix()
	sess.Status = db.SessionStatusStopped
	sess.StoppedAt = &now
	cleared := ""
	sess.ContainerID = &cleared
	if err := m.store.UpdateSessionLifecycle(ctx, sess.ID, sess.Status, sess.ContainerID, sess.StartedAt, sess.StoppedAt, nil); err != nil {
		return err
	}
	// The session's task runs end with it.
	if err := m.store.StopRunningTaskRuns(ctx, sess.ID); err != nil {
		log.Printf("session %d: mark task runs stopped: %v", sess.ID, err)
	}

	ports, _ := m.store.ListPorts(ctx, sess.ID)
	for _, p := range ports {
		if p.ProxyActive {
			_ = m.store.SetPortActive(ctx, p.ID, false)
		}
	}

	board, _ := m.boardForSession(ctx, sess)
	var boardID *int64
	if board != nil {
		boardID = &board.ID
	}
	m.hooks.Fire(boardID, hooks.EventSessionStopped, map[string]string{
		"session_id": strconv.FormatInt(sess.ID, 10),
	})
	if fn := m.onStop; fn != nil && sess.StartedAt != nil {
		m.stopNotices.Go(func() { fn(sess.ID) })
	}
	return nil
}

// Restart stops the session (if running) and starts it again. The session
// row, worktree, branch and ports are preserved. Returns the refreshed
// session.
func (m *Manager) Restart(ctx context.Context, sessionID int64) (*db.Session, error) {
	if err := m.Stop(ctx, sessionID); err != nil {
		return nil, err
	}
	return m.Start(ctx, sessionID)
}

// Destroy fully tears down a session: stops the container, removes the
// worktree directory, deletes the branch, and removes the session row.
// Errors from filesystem/git cleanup are non-fatal and reported via the
// returned error only when the DB row removal itself fails.
func (m *Manager) Destroy(ctx context.Context, sessionID int64) error {
	sess, err := m.store.GetSession(ctx, sessionID)
	if err != nil {
		return err
	}
	_ = m.Stop(ctx, sessionID)

	board, _ := m.boardForSession(ctx, sess)
	paths := ResolvePaths(board, sess)
	if paths.HasRepo && sess.WorktreePath != "" {
		// See REGRESSIONS.md: "Worktree locking, removal, and attachments".
		if m.beforeWorktreeRemoval != nil {
			m.beforeWorktreeRemoval(board, sess.WorktreePath)
		}
		_ = git.RemoveWorktree(paths.RepoPath, sess.WorktreePath)
		_ = os.RemoveAll(sess.WorktreePath)
		if home, err := os.UserHomeDir(); err == nil {
			_ = sandbox.RemoveBunNodeModules(home, sess.WorktreePath)
		}
		if sess.BranchName != "" {
			_ = git.DeleteBranch(paths.RepoPath, sess.BranchName)
		}
	}
	return m.store.DeleteSession(ctx, sess.ID)
}
