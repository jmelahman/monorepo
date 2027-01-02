package session

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/git"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/sandbox"
)

type Manager struct {
	// restoreMu lets one caller at a time recreate a removed worktree.
	restoreMu sync.Mutex
	store     *db.Store
	hooks     *hooks.Runner

	brokers *brokerSet
	apiBase string
	// direct runs every session on the host without bwrap (tests).
	direct bool
	// stateDir roots dedicated per-sandbox homes for [sandbox] profile =
	// "restricted".
	stateDir string
	// beforeWorktreeRemoval runs before Destroy removes a session's worktree,
	// to keep ticket attachments made in it. It may be nil.
	beforeWorktreeRemoval func(b *db.Board, dir string)

	// instance tags the sandbox ids this process hands out. Sandboxes end
	// with the server, so a row carrying another instance's id is dead.
	instance  string
	sbMu      sync.Mutex
	sandboxes map[int64]*sandbox.Sandbox

	// repoLocks serializes repo-mutating git operations (Sync, Merge and
	// Land) per repo path, so one operation's reset/abort can't clobber
	// another's in-flight work.
	repoMu    sync.Mutex
	repoLocks map[string]*sync.Mutex

	// containerRunning answers "is this session's sandbox still up?" for
	// Reconcile. Defaults to the manager's own table; tests swap in a stub
	// via SetContainerProbe.
	containerRunning func(ctx context.Context, containerID string) (bool, error)

	// endPTY ends the process behind a closed PTY broker. Defaults to
	// hanging up its terminal and killing it if it lingers; tests swap in a
	// stub.
	endPTY func(ctx context.Context, b *sessionPTY) error

	// onFailure is told when a session fails to start or its container dies
	// underneath it. Nil when nothing is listening.
	onFailure func(sessionID int64)
	// onTurnPersisted is called after worker turn evidence is written so
	// read-side caches (such as the API insights cache) can be invalidated.
	onTurnPersisted func()
	// onUsage is called when a session's worker has used tokens that its
	// harness's log now holds.
	onUsage func(sessionID int64)
	// onStop is told after a session stops, by the user or by Reconcile.
	// Nil when nothing is listening.
	onStop func(sessionID int64)
	// stopNotices counts the onStop calls still running; they use the store.
	stopNotices sync.WaitGroup
	onExit      func(sessionID int64)
	// atLimit tells whether a harness is at its usage limit; see
	// SetLimitReader.
	atLimit func(harnessID, model string) bool

	// workerTurnMu guards the coalescing window for insights cache
	// invalidations from persisted worker turns.
	workerTurnMu       sync.Mutex
	lastTurnNotify     time.Time
	turnNotifyInterval time.Duration

	// userStops counts in-flight user-initiated Stops per session, so a
	// Reconcile that sees the container vanish mid-stop doesn't report it as
	// a crash. reconciling makes concurrent Reconciles of one dead session
	// report it once.
	userStops   sync.Map // session id -> *atomic.Int32
	reconciling sync.Map // session id -> struct{}
}

func NewManager(store *db.Store, h *hooks.Runner) *Manager {
	m := &Manager{
		store:     store,
		hooks:     h,
		brokers:   newBrokerSet(),
		instance:  strings.ToLower(rand.Text()[:8]),
		sandboxes: map[int64]*sandbox.Sandbox{},
	}
	m.containerRunning = func(_ context.Context, id string) (bool, error) {
		return m.sandboxByID(id) != nil, nil
	}
	m.endPTY = endPTYProcess
	m.brokers.turnRecorderFor = m.newWorkerTurnRecorder
	m.brokers.onAgentExit = m.recordAgentExit
	m.brokers.onRunStart = m.attemptStarted
	m.brokers.onRunEnd = m.attemptExited
	return m
}

// recordAgentExit stores how a session's agent ended, so a crash still reads
// as one after a server restart.
func (m *Manager) recordAgentExit(sessionID int64, code *int) {
	if sessionID <= 0 || m.store == nil {
		return
	}
	if err := m.store.UpdateSessionAgentExitCode(context.Background(), sessionID, code); err != nil {
		log.Printf("session %d: record agent exit: %v", sessionID, err)
		return
	}
	if code != nil && m.onExit != nil {
		m.onExit(sessionID)
	}
}

// LockRepo serializes repo-mutating git operations for repoPath across Sync,
// Merge and Land. Call the returned unlock function when the operation is
// done, including its validation and failure cleanup.
func (m *Manager) LockRepo(repoPath string) func() {
	key := filepath.Clean(repoPath)
	if abs, err := filepath.Abs(key); err == nil {
		key = abs
	}
	m.repoMu.Lock()
	if m.repoLocks == nil {
		m.repoLocks = map[string]*sync.Mutex{}
	}
	mu := m.repoLocks[key]
	if mu == nil {
		mu = &sync.Mutex{}
		m.repoLocks[key] = mu
	}
	m.repoMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

// SetDirect makes sessions run on the host without bwrap, whatever
// .kanban.toml says. For tests and hosts without bubblewrap.
func (m *Manager) SetDirect(direct bool) { m.direct = direct }

// SetSandboxStateDir roots the dedicated per-sandbox state homes the
// restricted profile creates. The server puts it under its data directory.
func (m *Manager) SetSandboxStateDir(dir string) { m.stateDir = dir }

// SetBeforeWorktreeRemoval sets the hook Destroy calls before it removes a
// session's worktree. The server passes attachstore.Store.RescueBoard, which
// session can't import: attachstore depends on filesync, whose tests import
// session.
func (m *Manager) SetBeforeWorktreeRemoval(fn func(b *db.Board, dir string)) {
	m.beforeWorktreeRemoval = fn
}

// Sandbox returns the running sandbox for a session, or nil.
func (m *Manager) Sandbox(sessionID int64) *sandbox.Sandbox {
	m.sbMu.Lock()
	defer m.sbMu.Unlock()
	return m.sandboxes[sessionID]
}

// sandboxFor is Sandbox looked up from a session row, checking the row's id
// still names it.
func (m *Manager) sandboxFor(sess *db.Session) *sandbox.Sandbox {
	if sess.ContainerID == nil || *sess.ContainerID == "" {
		return nil
	}
	return m.sandboxByID(*sess.ContainerID)
}

// SandboxRunning reports whether id names a live sandbox.
func (m *Manager) SandboxRunning(id string) bool { return m.sandboxByID(id) != nil }

func (m *Manager) sandboxByID(id string) *sandbox.Sandbox {
	m.sbMu.Lock()
	defer m.sbMu.Unlock()
	for _, sb := range m.sandboxes {
		if sb.ID == id {
			return sb
		}
	}
	return nil
}

// SetContainerProbe overrides how Reconcile checks whether a session's
// container is still running. Pass nil to disable the check.
func (m *Manager) SetContainerProbe(probe func(ctx context.Context, containerID string) (bool, error)) {
	m.containerRunning = probe
}

// SetFailureNotifier registers fn to be called when a session ends up
// unusable without the user asking for it: a failed start, or a container
// Reconcile finds dead. A user-initiated Stop does not call it.
func (m *Manager) SetFailureNotifier(fn func(sessionID int64)) { m.onFailure = fn }

// SetTurnPersistedNotifier registers fn to be called after observed worker
// turn evidence is persisted, so read-side caches can invalidate.
func (m *Manager) SetTurnPersistedNotifier(fn func()) { m.onTurnPersisted = fn }

// SetUsageNotifier registers fn to be called when a session's worker ends, or
// a Codex worker ends a turn. It must not block.
func (m *Manager) SetUsageNotifier(fn func(sessionID int64)) { m.onUsage = fn }

// SetFinalScreenNotifier registers fn to be called with a worker's last
// terminal output when its agent is stopped, replaced or exits. It runs before
// the stop returns, so it must be quick.
func (m *Manager) SetFinalScreenNotifier(fn func(sessionID int64, harnessID, model string, screen []byte)) {
	m.brokers.onFinalScreen = fn
}

// SetStopNotifier registers fn to be called, in its own goroutine, after a
// session's row is marked stopped.
func (m *Manager) SetStopNotifier(fn func(sessionID int64)) { m.onStop = fn }

// WaitStopNotifiers blocks until the stop notifiers of the sessions stopped so
// far have returned. Call it before closing the store.
func (m *Manager) WaitStopNotifiers() { m.stopNotices.Wait() }

// SetExitNotifier registers fn to be called after a session's agent exits on
// its own and its exit code is stored.
func (m *Manager) SetExitNotifier(fn func(sessionID int64)) { m.onExit = fn }

// failed records a start failure on the row and tells the notifier.
func (m *Manager) failed(ctx context.Context, sessionID int64) {
	_ = m.store.MarkSessionError(ctx, sessionID)
	if m.onFailure != nil {
		m.onFailure(sessionID)
	}
}

// StopSessionForTicket stops the session attached to ticketID, if any.
func (m *Manager) StopSessionForTicket(ctx context.Context, ticketID int64) error {
	sess, err := m.store.GetSessionByTicket(ctx, ticketID)
	if errors.Is(err, db.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return m.Stop(ctx, sess.ID)
}

// DestroySessionForTicket tears down the session attached to ticketID, if
// any: stops its processes, removes its worktree and branch, and deletes the
// row.
func (m *Manager) DestroySessionForTicket(ctx context.Context, ticketID int64) error {
	sess, err := m.store.GetSessionByTicket(ctx, ticketID)
	if errors.Is(err, db.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return m.Destroy(ctx, sess.ID)
}

// SetAPIBase configures the URL sessions use to call back into the kanban
// API (e.g. http://127.0.0.1:7474).
func (m *Manager) SetAPIBase(base string) { m.apiBase = base }

// Ensure creates a session row for a ticket if missing, allocating a worktree
// only when the board is associated with a real git repo. For repo-less boards
// the session's "worktree path" is the board's mount path (or repo_path
// fallback) so downstream tools that need a host-side directory still have one.
func (m *Manager) Ensure(ctx context.Context, board *db.Board, ticket *db.Ticket) (*db.Session, error) {
	// Resolve paths against an empty session so we use the board defaults.
	paths := ResolvePaths(board, &db.Session{})

	if sess, err := m.store.GetSessionByTicket(ctx, ticket.ID); err == nil {
		// A folder cleanup removed comes back before anything writes into it.
		if err := m.restoreWorktree(paths, sess); err != nil {
			log.Printf("restore worktree for ticket %d: %v", ticket.ID, err)
			return sess, nil
		}
		// Settings go where the agent will actually launch — for a board
		// scoped to a subproject that is the subproject, not the worktree
		// root, or Claude Code never reads the status hooks.
		//
		// Gate the write on the project directory being real. writeClaudeSettings
		// MkdirAlls its parents, so an edited-to-garbage project_dir would have
		// this path fabricate `<worktree>/<project_dir>/.claude` inside the
		// worktree every time someone merely opens the ticket. Reconcile still
		// runs: the session row exists and its container may well be healthy on
		// the workspace folder it was created with, so squaring the row with the
		// daemon stays useful. Start reports the real error.
		// Worktrees created before kanban locked them at creation time get
		// locked here, so `git worktree prune` inside a session container
		// can't orphan them.
		if paths.HasRepo && isGitRepo(sess.WorktreePath) {
			if err := git.LockWorktree(sess.WorktreePath); err != nil {
				log.Printf("lock worktree %s: %v", sess.WorktreePath, err)
			}
		}
		if err := checkProjectRoot(board, paths, sess.WorktreePath); err != nil {
			log.Printf("skip agent hooks for ticket %d: %v", ticket.ID, err)
		} else {
			if err := writeClaudeSettings(sess.WorktreePath, paths.ProjectDir); err != nil {
				log.Printf("write claude settings for ticket %d: %v", ticket.ID, err)
			}
			if err := writeAgyHooks(sess.WorktreePath, paths.ProjectDir); err != nil {
				log.Printf("write agy hooks for ticket %d: %v", ticket.ID, err)
			}
		}
		sess, err = m.Reconcile(ctx, sess)
		if err != nil {
			return nil, err
		}
		if err := m.snapshotTaskCategory(ctx, sess, ticket); err != nil {
			return nil, err
		}
		return sess, nil
	}

	containerName := fmt.Sprintf("kanban-%s-%s", board.Slug, ticket.Slug)

	var worktreePath, branch string
	if paths.HasRepo {
		branch = resolveBranchPrefix(board, paths.RepoPath) + "/" + ticket.Slug
		worktreeRoot := board.WorktreeRoot
		if worktreeRoot == "" {
			return nil, fmt.Errorf("board %q has a repo but no worktree_root configured", board.Slug)
		}
		worktreePath = filepath.Join(worktreeRoot, ticket.Slug)
		if _, statErr := os.Stat(worktreePath); statErr == nil {
			// Worktree directory already exists. Trust it only when it actually
			// is a git worktree (has a .git entry): an empty leftover directory
			// would give the session nothing to work on.
			if !isGitRepo(worktreePath) {
				return nil, fmt.Errorf("worktree path %q exists but is not a git worktree (likely a stale empty directory from a prior failed start); remove it and try again", worktreePath)
			}
			if err := git.LockWorktree(worktreePath); err != nil {
				log.Printf("lock worktree %s: %v", worktreePath, err)
			}
		} else {
			base := git.ResolveLatestBase(paths.RepoPath, board.BaseBranch)
			if err := git.AddWorktree(paths.RepoPath, branch, worktreePath, base); err != nil {
				// Branch may already exist (orphaned). Try attaching it to a fresh worktree.
				if err2 := git.AddWorktreeFromExisting(paths.RepoPath, branch, worktreePath); err2 != nil {
					return nil, fmt.Errorf("create worktree at %s from %s base %q: %w", worktreePath, paths.RepoPath, base, err)
				}
			}
		}
	} else if board.RepoPath != "" {
		// User configured a repo path but kanban can't see it as a git repo —
		// most often because the host path isn't bind-mounted into the kanban
		// container. Fail loudly rather than silently degrading to a mount-only
		// session with an empty /workspace.
		return nil, fmt.Errorf("repo_path %q is not a git repository visible to kanban (no .git found); make sure the path exists and is bind-mounted into the kanban container", board.RepoPath)
	} else {
		// No repo — use the resolved mount as the session's "worktree" so things
		// like task discovery and claude settings have a host directory to act on.
		worktreePath = paths.MountPath
		if worktreePath == "" {
			return nil, fmt.Errorf("board %q has neither repo_path nor mount_path configured", board.Slug)
		}
	}

	if err := checkProjectRoot(board, paths, worktreePath); err != nil {
		return nil, err
	}

	sess := &db.Session{
		TicketID:      ticket.ID,
		WorktreePath:  worktreePath,
		BranchName:    branch,
		ContainerName: &containerName,
		Status:        db.SessionStatusStopped,
	}
	if err := m.store.UpsertSession(ctx, sess); err != nil {
		return nil, err
	}
	if err := m.snapshotTaskCategory(ctx, sess, ticket); err != nil {
		return nil, err
	}
	if err := writeClaudeSettings(worktreePath, paths.ProjectDir); err != nil {
		log.Printf("write claude settings for ticket %d: %v", ticket.ID, err)
	}
	if err := writeAgyHooks(worktreePath, paths.ProjectDir); err != nil {
		log.Printf("write agy hooks for ticket %d: %v", ticket.ID, err)
	}
	return sess, nil
}

// restoreWorktree recreates a worktree whose folder was removed while its
// branch was kept. It does nothing when the folder is there, the session was
// cleaned up for good, or the branch is gone.
func (m *Manager) restoreWorktree(paths ResolvedPaths, sess *db.Session) error {
	if !paths.HasRepo || sess.WorktreePath == "" || sess.BranchName == "" || sess.WorktreeCleanedAt != nil {
		return nil
	}
	m.restoreMu.Lock()
	defer m.restoreMu.Unlock()
	if _, err := os.Lstat(sess.WorktreePath); !errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if !git.BranchExists(paths.RepoPath, sess.BranchName) {
		return nil
	}
	if err := git.AddWorktreeFromExisting(paths.RepoPath, sess.BranchName, sess.WorktreePath); err != nil {
		return fmt.Errorf("recreate worktree %s from branch %s: %w", sess.WorktreePath, sess.BranchName, err)
	}
	return nil
}

// snapshotTaskCategory records the ticket's current category label on the
// session when it changes at dispatch time, so turn evidence keeps the label
// that was current when the worker was dispatched.
func (m *Manager) snapshotTaskCategory(ctx context.Context, sess *db.Session, ticket *db.Ticket) error {
	category := board.TicketCategory(ticket.Labels)
	if sess.TaskCategory == category {
		return nil
	}
	if err := m.store.UpdateSessionTaskCategory(ctx, sess.ID, category); err != nil {
		return err
	}
	sess.TaskCategory = category
	return nil
}
