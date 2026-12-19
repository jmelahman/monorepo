package session

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/git"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/kanbantoml"
	"github.com/jmelahman/kanban/internal/ptyhold"
	"github.com/jmelahman/kanban/internal/sandbox"
)

type Manager struct {
	store *db.Store
	hooks *hooks.Runner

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
	return m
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

func (m *Manager) stateRoot() string {
	if m.stateDir != "" {
		return m.stateDir
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".local", "state", "kanban", "sandbox-state")
	}
	return ""
}

func (m *Manager) stateHomePath(key string) string {
	root := m.stateRoot()
	if root == "" {
		return ""
	}
	home, err := sandbox.RestrictedStateHomePath(root, key)
	if err != nil {
		return ""
	}
	return home
}

func (m *Manager) restrictedStateHome(key string) (string, error) {
	root := m.stateRoot()
	if root == "" {
		return "", errors.New("sandbox state root is not configured")
	}
	return sandbox.RestrictedStateHome(root, key)
}

// roleStateHome returns the dedicated state home for a restricted-profile
// role described by file, or "" for the default profile or host/direct mode.
func (m *Manager) roleStateHome(file kanbantoml.File, key string) string {
	cfg := file.Sandbox
	if m.direct || cfg == nil || (cfg.Enabled != nil && !*cfg.Enabled) || !sandbox.RestrictedProfile(cfg) {
		return ""
	}
	return m.stateHomePath(key)
}

// SandboxState is the host-side view of a role's sandbox state: the dedicated
// state home when the restricted profile is active, and the config/board env
// overrides that decide in-sandbox state paths such as XDG_DATA_HOME.
type SandboxState struct {
	Home string
	Env  map[string]string
}

func (m *Manager) roleState(ctx context.Context, file kanbantoml.File, boardID int64, key string) SandboxState {
	home := m.roleStateHome(file, key)
	if home == "" {
		return SandboxState{}
	}
	env := map[string]string{}
	if cfg := file.Sandbox; cfg != nil {
		maps.Copy(env, cfg.Env)
	}
	if m.store != nil && boardID > 0 {
		if vars, err := m.store.GetBoardEnvVars(ctx, boardID); err == nil {
			maps.Copy(env, vars)
		}
	}
	return SandboxState{Home: home, Env: env}
}

// SessionSandboxState returns the restricted-profile state home and env
// overrides for a worker session, or the zero value for the default profile.
func (m *Manager) SessionSandboxState(ctx context.Context, sess *db.Session) SandboxState {
	if m == nil || m.direct || sess == nil {
		return SandboxState{}
	}
	board, _ := m.boardForSession(ctx, sess)
	paths := ResolvePaths(board, sess)
	projectRoot := paths.ProjectRoot(sess.WorktreePath)
	file := boardConfig(paths, sess.WorktreePath, projectRoot)
	var boardID int64
	if board != nil {
		boardID = board.ID
	}
	return m.roleState(ctx, file, boardID, fmt.Sprintf("session-%d", sess.ID))
}

// SessionStateHome returns the dedicated state home a restricted-profile
// worker session reads/writes, or "" for the default profile.
func (m *Manager) SessionStateHome(ctx context.Context, sess *db.Session) string {
	return m.SessionSandboxState(ctx, sess).Home
}

// StandaloneSandboxState returns the restricted-profile state home and env
// overrides for a standalone role (director, staff, lab) on board b.
func (m *Manager) StandaloneSandboxState(ctx context.Context, b *db.Board, dir, key string) SandboxState {
	if m == nil || m.direct {
		return SandboxState{}
	}
	paths := ResolvePaths(b, &db.Session{})
	root := dir
	if paths.HasRepo {
		root = paths.RepoPath
	}
	var boardID int64
	if b != nil {
		boardID = b.ID
	}
	return m.roleState(ctx, kanbantoml.LoadFrom(root, dir), boardID, key)
}

// StandaloneStateHome returns the dedicated state home for a restricted
// standalone role (director, staff, lab) on board b, or "" for the default
// profile.
func (m *Manager) StandaloneStateHome(b *db.Board, dir, key string) string {
	return m.StandaloneSandboxState(context.Background(), b, dir, key).Home
}

// SetPTYDir enables persistent out-of-process PTY holders stored under dir so
// worker sessions survive server restarts. Leave unset for --in-memory servers
// and unit tests that run PTYs in-process.
func (m *Manager) SetPTYDir(dir string) {
	m.brokers.mu.Lock()
	m.brokers.ptyDir = dir
	m.brokers.mu.Unlock()
}

// SetHolderCmd overrides the command invoked to launch PTY holder processes
// (default: [os.Executable(), "_pty-hold"]). Intended for tests.
func (m *Manager) SetHolderCmd(cmd []string) {
	m.brokers.mu.Lock()
	m.brokers.holderCmd = append([]string(nil), cmd...)
	m.brokers.mu.Unlock()
}

// Recover discovers live PTY holders from a previous server instance under the
// configured ptyDir, reattaches their brokers, and restores their sessions'
// sandboxes in memory so Reconcile treats them as running and clients can
// reattach seamlessly. Stale holder files are removed. Returns the number of
// recovered PTYs.
func (m *Manager) Recover(ctx context.Context) int {
	m.brokers.mu.Lock()
	ptyDir := m.brokers.ptyDir
	m.brokers.mu.Unlock()
	if ptyDir == "" {
		return 0
	}
	metas := ptyhold.Discover(ptyDir)
	recovered := 0
	for _, meta := range metas {
		if meta.SessionID <= 0 {
			continue
		}
		sockPath := ptyhold.SocketPath(ptyDir, meta.SessionID, meta.Kind)
		metaPath := ptyhold.MetaPath(ptyDir, meta.SessionID, meta.Kind)
		client, replay, err := ptyhold.Dial(ctx, sockPath, metaPath, meta)
		if err != nil {
			ptyhold.CleanupStale(ptyDir, meta)
			continue
		}
		sess, err := m.store.GetSession(ctx, meta.SessionID)
		if err != nil || sess.Status == db.SessionStatusStopped || sess.Status == db.SessionStatusError ||
			sess.ContainerID == nil || *sess.ContainerID != meta.SandboxID {
			// Holder belongs to a session that was stopped, deleted, or
			// replaced; end it so it doesn't linger orphaned.
			_ = client.End(ctx, 2*time.Second)
			continue
		}
		m.sbMu.Lock()
		sb := m.sandboxes[sess.ID]
		if sb == nil {
			board, _ := m.boardForSession(ctx, sess)
			paths := ResolvePaths(board, sess)
			// See REGRESSIONS.md: "Process sites recompute the session's workspace folder".
			projectRoot := sess.WorkspaceDir()
			spec, specErr := m.sandboxSpec(ctx, board, sess, paths, projectRoot)
			if specErr != nil {
				m.sbMu.Unlock()
				log.Printf("session %d: recover %s pty: %v", sess.ID, meta.Kind, specErr)
				_ = client.End(ctx, 2*time.Second)
				continue
			}
			sb = &sandbox.Sandbox{ID: meta.SandboxID, Spec: spec}
			m.sandboxes[sess.ID] = sb
		}
		m.sbMu.Unlock()

		cols, rows := client.Size()
		m.brokers.attachExisting(
			brokerKey{sessionID: meta.SessionID, kind: meta.Kind},
			client,
			meta.Harness,
			meta.Marker,
			replay,
			cols,
			rows,
			sb.Spec,
			sess.WorkspaceDir(),
		)
		log.Printf("session %d: recovered %s pty (pid %d)", meta.SessionID, meta.Kind, client.Pid())
		recovered++
	}
	return recovered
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

// Start brings up the sandbox for a session. Nothing runs in it until an
// agent, shell or task attaches.
func (m *Manager) Start(ctx context.Context, sessionID int64) (*db.Session, error) {
	sess, err := m.store.GetSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if sess.WorktreeCleanedAt != nil {
		return nil, fmt.Errorf("session %d was cleaned up after its ticket landed: worktree %s was removed; create a new session to run it again", sess.ID, sess.WorktreePath)
	}
	// A session whose container died underneath it still reads as running;
	// square the row with the daemon first so the switch below restarts it
	// instead of returning the stale row as a no-op.
	if sess, err = m.Reconcile(ctx, sess); err != nil {
		return nil, err
	}
	// Snapshot the ticket's category on every start path (run, restarts, web
	// UI attach, CLI attach), not just the director's run endpoint.
	if ticket, err := m.store.GetTicket(ctx, sess.TicketID); err == nil {
		if err := m.snapshotTaskCategory(ctx, sess, ticket); err != nil {
			return nil, err
		}
	}
	switch sess.Status {
	case db.SessionStatusStopped, db.SessionStatusError:
		// proceed
	default:
		return sess, nil
	}

	// Stale sandbox id from a prior run: clear it.
	if sess.ContainerID != nil && *sess.ContainerID != "" {
		cleared := ""
		sess.ContainerID = &cleared
	}

	board, _ := m.boardForSession(ctx, sess)
	paths := ResolvePaths(board, sess)
	// Re-checked on every start, not just at Ensure: the board's project_dir
	// can be edited (or the subproject deleted on a branch) between the
	// session row being created and the sandbox starting.
	if err := checkProjectRoot(board, paths, sess.WorktreePath); err != nil {
		m.failed(ctx, sess.ID)
		return nil, err
	}
	// Every process in the sandbox starts in the worktree, so a session
	// whose worktree is gone can't run anything.
	if !isDir(sess.WorktreePath) {
		m.failed(ctx, sess.ID)
		return nil, fmt.Errorf("worktree %s is missing", sess.WorktreePath)
	}
	projectRoot := paths.ProjectRoot(sess.WorktreePath)

	spec, err := m.sandboxSpec(ctx, board, sess, paths, projectRoot)
	if err != nil {
		m.failed(ctx, sess.ID)
		return nil, err
	}
	if !spec.Direct {
		if err := sandbox.Available(); err != nil {
			m.failed(ctx, sess.ID)
			return nil, err
		}
	}
	sb := &sandbox.Sandbox{ID: fmt.Sprintf("sbx-%s-%d", m.instance, sess.ID), Spec: spec}
	m.sbMu.Lock()
	m.sandboxes[sess.ID] = sb
	m.sbMu.Unlock()

	now := time.Now().Unix()
	sess.ContainerID = &sb.ID
	sess.Status = db.SessionStatusIdle
	sess.StartedAt = &now
	sess.StoppedAt = nil
	sess.WorkspaceFolder = projectRoot
	if err := m.store.UpdateSessionLifecycle(ctx, sess.ID, sess.Status, sess.ContainerID, sess.StartedAt, sess.StoppedAt, &projectRoot); err != nil {
		return nil, err
	}
	// Refresh from DB so any columns written concurrently (e.g. the github
	// poller's pr_* fields) are reflected in the returned value and in any
	// session_updated event published from it.
	if fresh, err := m.store.GetSession(ctx, sess.ID); err == nil {
		sess = fresh
	}

	var boardID *int64
	if board != nil {
		boardID = &board.ID
	}
	m.hooks.Fire(boardID, hooks.EventSessionStarted, map[string]string{
		"session_id": strconv.FormatInt(sess.ID, 10),
		"ticket_id":  strconv.FormatInt(sess.TicketID, 10),
	})

	return sess, nil
}

// resolveBranchPrefix picks the literal branch prefix for new sessions on a
// board. Precedence: board.BranchPrefix, then [branches].prefix from the
// merged kanban.toml (project file at repoPath plus user file), then the
// hardcoded "kanban/<slug>" default. The returned value is concatenated with
// "/" + ticket.Slug to form the full branch name.
func resolveBranchPrefix(board *db.Board, repoPath string) string {
	if p := strings.TrimSpace(board.BranchPrefix); p != "" {
		return p
	}
	cfg := kanbantoml.Load(repoPath)
	if cfg.Branches != nil && cfg.Branches.Prefix != nil {
		if p := strings.TrimSpace(*cfg.Branches.Prefix); p != "" {
			return p
		}
	}
	return "kanban/" + board.Slug
}

// mergeEnv combines base with protect; protect entries win on collision.
// The precedence is: [sandbox] env < board env vars < KANBAN_* system vars.
func mergeEnv(base, protect map[string]string) map[string]string {
	out := make(map[string]string, len(base)+len(protect))
	maps.Copy(out, base)
	maps.Copy(out, protect)
	return out
}

// sandboxSpec builds a session's sandbox from its paths, the merged
// [sandbox] section of .kanban.toml and the board's env vars.
//
// The session may write its worktree (or the board's mount path), the
// repo's git directory (a worktree's commits and refs live there), the agent
// CLIs' state under $HOME and whatever [sandbox].binds adds. Everything else
// is read-only.
func (m *Manager) sandboxSpec(ctx context.Context, board *db.Board, sess *db.Session, paths ResolvedPaths, projectRoot string) (sandbox.Spec, error) {
	file := boardConfig(paths, sess.WorktreePath, projectRoot)
	cfg := file.Sandbox
	if cfg == nil {
		cfg = &kanbantoml.SandboxSection{}
	}
	if err := sandbox.ValidateProfile(cfg); err != nil {
		return sandbox.Spec{}, err
	}
	spec := sandbox.Spec{Dir: projectRoot, Direct: m.direct || (cfg.Enabled != nil && !*cfg.Enabled)}
	if cfg.NixDevelop != nil {
		spec.NixDevelop = expandPath(*cfg.NixDevelop)
	}
	restricted := !spec.Direct && sandbox.RestrictedProfile(cfg)
	if restricted {
		home, err := m.restrictedStateHome(fmt.Sprintf("session-%d", sess.ID))
		if err != nil {
			return sandbox.Spec{}, fmt.Errorf("create restricted sandbox state home: %w", err)
		}
		spec.StateHome = home
	}

	spec.Binds = append(spec.Binds, sess.WorktreePath)
	if paths.MountPath != "" && paths.MountPath != sess.WorktreePath {
		spec.Binds = append(spec.Binds, paths.MountPath)
	}
	if paths.HasRepo {
		if gitDir := filepath.Join(paths.RepoPath, ".git"); isDir(gitDir) {
			spec.Binds = append(spec.Binds, gitDir)
		}
	}
	home, _ := os.UserHomeDir()
	if !restricted {
		spec.Binds = append(spec.Binds, sandbox.HomeBinds(home)...)
		for _, b := range cfg.Binds {
			spec.Binds = append(spec.Binds, expandPath(b))
		}
		for _, b := range cfg.ROBinds {
			spec.ROBinds = append(spec.ROBinds, expandPath(b))
		}
	}

	// Board-level env vars (decrypted from the DB) ride along. A failure here
	// must not block the launch: the session just starts without them.
	env := maps.Clone(cfg.Env)
	if env == nil {
		env = map[string]string{}
	}
	if _, set := env["CLAUDE_CONFIG_DIR"]; !set && !spec.Direct && home != "" {
		if restricted {
			env["CLAUDE_CONFIG_DIR"] = filepath.Join(home, ".claude")
		} else if dir, err := sandbox.ClaudeConfigDir(home); err != nil {
			log.Printf("session %d: claude config dir: %v", sess.ID, err)
		} else {
			env["CLAUDE_CONFIG_DIR"] = dir
		}
	}
	if _, set := env[harness.OpencodeConfigEnv]; !set && home != "" {
		env[harness.OpencodeConfigEnv] = opencodeConfigFor(spec.StateHome, home, file.Harness)
	}
	if board != nil {
		if vars, err := m.store.GetBoardEnvVars(ctx, board.ID); err != nil {
			log.Printf("session %d: load board %d env vars: %v", sess.ID, board.ID, err)
		} else {
			maps.Copy(env, vars)
		}
	}
	// mergeEnv keeps the KANBAN_* system vars authoritative even if a board
	// var collides (patchBoardEnv rejects the prefix, but rows may predate
	// that check or come from other writers).
	system := map[string]string{
		"KANBAN_SESSION_ID": strconv.FormatInt(sess.ID, 10),
		"KANBAN_API_URL":    m.apiBase,
	}
	if board != nil {
		// Lets `kanban files` write through the server when the sandbox
		// can't write the board's directory.
		system["KANBAN_BOARD_ID"] = strconv.FormatInt(board.ID, 10)
	}
	if err := spec.Validate(); err != nil {
		return sandbox.Spec{}, err
	}
	spec.Env = mergeEnv(env, system)
	applyAgentsBinPath(spec.Env)
	return spec, nil
}

// applyAgentsBinPath puts the configured pinned-agents bin directory first on
// PATH when set, so shell commands (like commit-message templates) and nested
// agent invocations resolve the same pinned CLIs as PTYCommand[0].
func applyAgentsBinPath(env map[string]string) {
	binDir := harness.AgentsBinDir()
	if binDir == "" {
		return
	}
	basePath, ok := env["PATH"]
	if !ok {
		basePath = os.Getenv("PATH")
	}
	env["PATH"] = harness.PrependAgentsBin(basePath, binDir)
}

// boardConfig reads the .kanban.toml a session's sandbox is built from. It
// comes from the board's own checkout, not the session's worktree: the
// session can write its worktree, and a [sandbox] it wrote there could turn
// the sandbox off or bind any host path on its next start. Boards without a
// repo have nothing else to read.
func boardConfig(paths ResolvedPaths, worktree, projectRoot string) kanbantoml.File {
	root, project := worktree, projectRoot
	if paths.HasRepo {
		root, project = paths.RepoPath, paths.ProjectRoot(paths.RepoPath)
	}
	return kanbantoml.LoadFrom(root, project)
}

// opencodeConfig is the OPENCODE_CONFIG_CONTENT every session gets, so an
// OpenCode worker runs [harness].opencode_model and reports its activity.
// The plugin lives under ~/.cache, which sessions can read; a write failure
// only costs the activity reports.
func opencodeConfig(home string, h *kanbantoml.HarnessSection) string {
	return opencodeConfigFor("", home, h)
}

// opencodeConfigFor builds the OpenCode config. With the restricted profile
// stateHome is the host directory bound at $HOME, so the plugin is written
// there while the config names its path as seen inside the sandbox.
func opencodeConfigFor(stateHome, home string, h *kanbantoml.HarnessSection) string {
	model := ""
	if h != nil && h.OpencodeModel != nil {
		model = *h.OpencodeModel
	}
	return harness.OpencodeConfig(model, opencodePluginDirFor(stateHome, home))
}

func opencodePluginDirFor(stateHome, home string) string {
	if home == "" {
		return ""
	}
	target := filepath.Join(home, ".cache", "kanban", "opencode-plugin")
	writeDir := target
	if stateHome != "" {
		writeDir = filepath.Join(stateHome, ".cache", "kanban", "opencode-plugin")
	}
	if err := harness.WriteOpencodePlugin(writeDir); err != nil {
		log.Printf("write opencode plugin: %v", err)
		return ""
	}
	return target
}

// expandPath expands a leading ~ and $VARS in a path from .kanban.toml.
func expandPath(p string) string {
	p = os.ExpandEnv(p)
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, p[1:])
		}
	}
	return p
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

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
// See REGRESSIONS.md: "sessions rows don't track sandbox liveness".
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
	// See REGRESSIONS.md: "Status hooks repeat, so push notifications key off the transition".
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
	if err := m.stop(ctx, sess.ID); err != nil {
		return nil, err
	}
	if m.onFailure != nil {
		m.onFailure(sess.ID)
	}
	return m.store.GetSession(ctx, sess.ID)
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
	p, ok := b.proc.(ptyEnder)
	if !ok {
		return nil
	}
	return p.End(ctx, 5*time.Second)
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
	return m.stop(ctx, sessionID)
}

// stop is Stop without the user-initiated marker, for Reconcile.
func (m *Manager) stop(ctx context.Context, sessionID int64) error {
	sess, err := m.store.GetSession(ctx, sessionID)
	if err != nil {
		return err
	}
	// Hang up every PTY and give its process a moment to go.
	for _, b := range m.brokers.closeFor(sessionID) {
		if m.endPTY != nil {
			if err := m.endPTY(ctx, b); err != nil {
				log.Printf("session %d: end %s: %v", sessionID, b.key.kind, err)
			}
		}
	}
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
	// The session's task runs end with it. See REGRESSIONS.md:
	// "task_runs rows outlive the process watching them".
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
		// See REGRESSIONS.md: "Ticket attachments must not live in a worktree".
		if m.beforeWorktreeRemoval != nil {
			m.beforeWorktreeRemoval(board, sess.WorktreePath)
		}
		_ = git.RemoveWorktree(paths.RepoPath, sess.WorktreePath)
		_ = os.RemoveAll(sess.WorktreePath)
		if sess.BranchName != "" {
			_ = git.DeleteBranch(paths.RepoPath, sess.BranchName)
		}
	}
	return m.store.DeleteSession(ctx, sess.ID)
}

// Sync brings the session's branch up to date with the board's base branch
// using either "rebase" or "merge". Aborts on conflict and surfaces the error.
func (m *Manager) Sync(ctx context.Context, sessionID int64, strategy string) error {
	sess, err := m.store.GetSession(ctx, sessionID)
	if err != nil {
		return err
	}
	board, err := m.boardForSession(ctx, sess)
	if err != nil {
		return err
	}
	paths := ResolvePaths(board, sess)
	if !paths.HasRepo {
		return errors.New("session has no associated repository")
	}
	if sess.WorktreePath == "" {
		return errors.New("session has no worktree")
	}
	unlock := m.LockRepo(paths.RepoPath)
	defer unlock()
	clean, err := git.IsClean(sess.WorktreePath)
	if err != nil {
		return fmt.Errorf("check worktree clean: %w", err)
	}
	if !clean {
		return errors.New("worktree has uncommitted changes; commit or stash before syncing")
	}
	switch strategy {
	case "rebase":
		if err := git.Rebase(sess.WorktreePath, board.BaseBranch); err != nil {
			git.RebaseAbort(sess.WorktreePath)
			return fmt.Errorf("rebase aborted: %w", err)
		}
	case "merge":
		if err := git.Merge(sess.WorktreePath, board.BaseBranch); err != nil {
			git.MergeAbort(sess.WorktreePath)
			return fmt.Errorf("merge aborted: %w", err)
		}
	default:
		return fmt.Errorf("unknown strategy %q (want rebase or merge)", strategy)
	}
	return nil
}

// Merge integrates the session's branch into the board's base branch in the
// source repo. The source repo must be clean and have base_branch checked out.
// On any git failure the source repo and worktree are restored to their
// pre-merge state. Strategy is one of "merge-commit", "squash", "rebase".
func (m *Manager) Merge(ctx context.Context, sessionID int64, strategy string) error {
	sess, err := m.store.GetSession(ctx, sessionID)
	if err != nil {
		return err
	}
	board, err := m.boardForSession(ctx, sess)
	if err != nil {
		return err
	}
	paths := ResolvePaths(board, sess)
	if !paths.HasRepo {
		return errors.New("session has no associated repository")
	}
	if sess.WorktreePath == "" || sess.BranchName == "" {
		return errors.New("session has no worktree")
	}
	ticket, err := m.store.GetTicket(ctx, sess.TicketID)
	if err != nil {
		return err
	}

	unlock := m.LockRepo(paths.RepoPath)
	defer unlock()

	switch strategy {
	case "merge-commit", "squash", "rebase":
	default:
		return fmt.Errorf("unknown strategy %q (want merge-commit, squash, or rebase)", strategy)
	}
	// Tracked files only: this gate exists because MergeSquash/ResetHard can
	// discard uncommitted work, and neither touches untracked files. An
	// untracked scratch dir is no reason to refuse the merge — if it would
	// collide with an incoming path, git itself refuses with a clear error.
	if clean, err := git.IsCleanTracked(paths.RepoPath); err != nil {
		return fmt.Errorf("check source repo clean: %w", err)
	} else if !clean {
		return errors.New("source repo has uncommitted changes; commit or stash before merging")
	}
	cur, err := git.CurrentBranch(paths.RepoPath)
	if err != nil {
		return fmt.Errorf("read source repo branch: %w", err)
	}
	if cur != board.BaseBranch {
		return fmt.Errorf("source repo must have %s checked out (currently on %q)", board.BaseBranch, cur)
	}
	baseHead, err := git.CurrentHead(paths.RepoPath, "HEAD")
	if err != nil {
		return fmt.Errorf("read base head: %w", err)
	}

	id := git.Identity{Name: board.GitAuthorName, Email: board.GitAuthorEmail}
	if clean, err := git.IsClean(sess.WorktreePath); err != nil {
		return fmt.Errorf("check worktree clean: %w", err)
	} else if !clean {
		if err := git.AddAll(sess.WorktreePath); err != nil {
			return fmt.Errorf("stage pending changes: %w", err)
		}
		msg := ticket.Title
		if mc := kanbantoml.Load(paths.RepoPath).Merge; mc != nil && mc.AICommitMessage != nil && *mc.AICommitMessage {
			h := harness.ForSession(sess.Harness, paths.RepoPath)
			if generated, err := m.generateCommitMessage(ctx, sess, h, ticket.Title); err == nil {
				msg = generated
			} else {
				log.Printf("merge: ai commit message unavailable, using ticket title: %v", err)
			}
		}
		if err := git.Commit(sess.WorktreePath, msg, id); err != nil {
			return fmt.Errorf("commit pending changes: %w", err)
		}
	}

	switch strategy {
	case "merge-commit":
		if err := git.MergeNoFF(paths.RepoPath, sess.BranchName, id); err != nil {
			git.MergeAbort(paths.RepoPath)
			return fmt.Errorf("merge aborted: %w", err)
		}
	case "squash":
		msg := fmt.Sprintf("%s (#%d)", ticket.Title, ticket.ID)
		if err := git.MergeSquash(paths.RepoPath, sess.BranchName, msg, id); err != nil {
			git.MergeAbort(paths.RepoPath)
			git.ResetHard(paths.RepoPath, baseHead)
			return fmt.Errorf("squash aborted: %w", err)
		}
	case "rebase":
		if err := git.Rebase(sess.WorktreePath, board.BaseBranch); err != nil {
			git.RebaseAbort(sess.WorktreePath)
			return fmt.Errorf("rebase aborted: %w", err)
		}
		if err := git.MergeFFOnly(paths.RepoPath, sess.BranchName); err != nil {
			return fmt.Errorf("fast-forward aborted: %w", err)
		}
	}
	return nil
}

// generateCommitMessage renders the harness's commit-message script, runs it
// inside the session's container with the staged diff piped via stdin, and
// returns the trimmed first line of stdout. Returns an error (so the caller
// can fall back to the ticket title) when the container is not running, the
// harness has no template, or the script fails.
func (m *Manager) generateCommitMessage(ctx context.Context, sess *db.Session, h harness.Harness, ticketTitle string) (string, error) {
	sb := m.sandboxFor(sess)
	if sb == nil {
		return "", errors.New("session not running")
	}
	prompt := fmt.Sprintf(
		"Write a one-line git commit message in imperative mood for the staged diff piped via stdin. The change is for the ticket %q. Output only the commit message text - no preamble, no quotes, no markdown, no code fences.",
		ticketTitle,
	)
	script, err := h.RenderCommitScript(prompt, sess.WorkspaceDir())
	if err != nil {
		return "", err
	}
	if script == "" {
		return "", fmt.Errorf("harness %q has no commit-message template", h.ID)
	}
	cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	out, err := sb.Run(cctx, []string{"sh", "-lc", script}, "")
	if err != nil {
		return "", err
	}
	msg := strings.TrimSpace(out)
	if i := strings.IndexByte(msg, '\n'); i >= 0 {
		msg = msg[:i]
	}
	msg = strings.Trim(msg, "\"' \t")
	if msg == "" {
		return "", errors.New("empty message")
	}
	return msg, nil
}

// checkProjectRoot validates a board's project_dir and confirms it names a
// real directory inside the worktree.
//
// The existence check is load-bearing: bwrap fails to --chdir into a
// missing directory, so the failure would otherwise surface at the first
// attach, far from its cause.
//
// The validation re-runs against the raw column rather than the resolved
// paths. ResolvePaths clamps an escaping value to "", but silently working
// from the repo root is not what the board asked for; a row written by an
// older binary or edited by hand should say so.
func checkProjectRoot(board *db.Board, paths ResolvedPaths, worktreePath string) error {
	// Callers reach here with a nil board when boardForSession failed, so
	// every message below goes through slug rather than board.Slug.
	slug := "<unknown>"
	if board != nil {
		slug = board.Slug
		if _, err := ValidateProjectDir(board.ProjectDir, board.RepoPath, board.MountPath); err != nil {
			return fmt.Errorf("board %q: %w", slug, err)
		}
	}
	projectRoot := paths.ProjectRoot(worktreePath)
	if projectRoot == worktreePath {
		return nil
	}
	if info, err := os.Stat(projectRoot); err != nil || !info.IsDir() {
		return fmt.Errorf("board %q has project_dir %q, but %s is not a directory in the worktree; fix the board's project directory or create it in the repo", slug, paths.ProjectDir, projectRoot)
	}
	return nil
}

func (m *Manager) boardForSession(ctx context.Context, sess *db.Session) (*db.Board, error) {
	t, err := m.store.GetTicket(ctx, sess.TicketID)
	if err != nil {
		return nil, err
	}
	return m.store.GetBoard(ctx, t.BoardID)
}

const workerTurnNotifyInterval = 30 * time.Second

type workerTurnAttribution struct {
	boardID          int64
	boardUID         string
	ticketID         int64
	ticketUID        string
	ticketSlug       string
	repoPath         string
	modelProjectPath string
	requestedModel   string
	taskCategory     string
}

// workerTurnRecorderState is owned by one rollout watcher: the board/ticket
// identity snapshot is resolved once for the running session and per-turn
// statuses are remembered so cache invalidation fires when a turn reaches a
// terminal status, not on every later completed-row update. Mutable session
// attribution (requested model, task category) is refreshed on every persist
// so a re-dispatch of an already-running worker does not keep stale values.
// The state dies with the watcher.
type workerTurnRecorderState struct {
	attr       *workerTurnAttribution
	lastStatus map[string]string
}

// newWorkerTurnRecorder returns the per-watcher turn recorder used in
// production. Tests that replace the notifier via SetTurnNotifier bypass it.
func (m *Manager) newWorkerTurnRecorder(sessionID int64) TurnNotifier {
	state := &workerTurnRecorderState{}
	return func(_ int64, turns []harness.CodexTurn) {
		m.persistWorkerTurnsWithState(sessionID, turns, state)
	}
}

// workerTurnAttributionFor returns the session/ticket/board snapshot used to
// attribute observed turns. The stable board/ticket identity is cached for
// this watcher, while the session's mutable model override and task category
// are read fresh on every persist so re-dispatching an already-running worker
// picks up its new category/model.
func (m *Manager) workerTurnAttributionFor(ctx context.Context, sessionID int64, state *workerTurnRecorderState) (workerTurnAttribution, error) {
	sess, err := m.store.GetSession(ctx, sessionID)
	if err != nil {
		return workerTurnAttribution{}, err
	}
	if state.attr == nil {
		ticket, err := m.store.GetTicket(ctx, sess.TicketID)
		if err != nil {
			return workerTurnAttribution{}, err
		}
		board, err := m.store.GetBoard(ctx, ticket.BoardID)
		if err != nil {
			return workerTurnAttribution{}, err
		}
		boardUID, err := m.store.GetBoardUID(ctx, board.ID)
		if err != nil {
			return workerTurnAttribution{}, err
		}
		ticketUID, err := m.store.GetTicketUID(ctx, ticket.ID)
		if err != nil {
			return workerTurnAttribution{}, err
		}
		projectPath := ""
		if board.RepoPath != "" {
			projectPath = filepath.Join(board.RepoPath, filepath.FromSlash(board.ProjectDir))
		}
		attr := workerTurnAttribution{
			boardID:          board.ID,
			boardUID:         boardUID,
			ticketID:         ticket.ID,
			ticketUID:        ticketUID,
			ticketSlug:       ticket.Slug,
			repoPath:         board.RepoPath,
			modelProjectPath: projectPath,
		}
		state.attr = &attr
	}
	attr := *state.attr
	requested := strings.TrimSpace(sess.Model)
	if requested == "" {
		requested = strings.TrimSpace(harness.ModelForFrom(attr.repoPath, attr.modelProjectPath, "codex"))
	}
	attr.requestedModel = requested
	attr.taskCategory = sess.TaskCategory
	return attr, nil
}

func terminalCodexTurnStatus(status string) bool {
	return status == string(harness.CodexTurnCompleted) || status == string(harness.CodexTurnAborted)
}

// shouldNotifyTurnPersisted reports whether a persisted turn batch should
// invalidate read-side caches. Non-terminal progress updates are coalesced to
// one invalidation per workerTurnNotifyInterval so polling Codex output cannot
// defeat the insights cache; a turn newly reaching a terminal status notifies
// immediately.
func (m *Manager) shouldNotifyTurnPersisted(reachedTerminal bool) bool {
	m.workerTurnMu.Lock()
	defer m.workerTurnMu.Unlock()
	interval := m.turnNotifyInterval
	if interval <= 0 {
		interval = workerTurnNotifyInterval
	}
	now := time.Now()
	if reachedTerminal {
		m.lastTurnNotify = now
		return true
	}
	if !m.lastTurnNotify.IsZero() && now.Sub(m.lastTurnNotify) < interval {
		return false
	}
	m.lastTurnNotify = now
	return true
}

// persistWorkerTurnsWithState attributes observed Codex turns to the session,
// ticket and board they belong to and upserts them into the durable turn
// table. The attribution fields are snapshotted on first insert so the
// evidence remains queryable after the session is deleted or its worktree
// cleaned up.
func (m *Manager) persistWorkerTurnsWithState(sessionID int64, turns []harness.CodexTurn, state *workerTurnRecorderState) {
	if sessionID <= 0 || len(turns) == 0 || m.store == nil {
		return
	}
	if state == nil {
		state = &workerTurnRecorderState{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	attr, err := m.workerTurnAttributionFor(ctx, sessionID, state)
	if err != nil {
		return
	}
	rows := make([]db.WorkerTurn, 0, len(turns))
	for _, t := range turns {
		turnID := strings.TrimSpace(t.TurnID)
		if turnID == "" {
			continue
		}
		if t.TurnIDIsFallback {
			// Fallback IDs are rollout-local ("turn-1", "turn-2", ...).
			// Namespace them by rollout identity so a later rollout for the
			// same kanban session cannot overwrite earlier evidence; explicit
			// turn IDs stay unnamespaced so cross-file replays still dedupe.
			rolloutID := strings.TrimSpace(t.RolloutID)
			if rolloutID == "" {
				rolloutID = strings.TrimSpace(t.SessionID)
			}
			if rolloutID == "" {
				rolloutID = "rollout"
			}
			turnID = rolloutID + ":" + turnID
		}
		row := db.WorkerTurn{
			SessionID:         sessionID,
			BoardID:           attr.boardID,
			BoardUID:          attr.boardUID,
			TicketID:          &attr.ticketID,
			TicketUID:         attr.ticketUID,
			TicketSlug:        attr.ticketSlug,
			RolloutSessionID:  t.SessionID,
			TurnID:            turnID,
			RequestedModel:    attr.requestedModel,
			ObservedModel:     t.Model,
			ObservedModels:    append([]string(nil), t.Models...),
			TaskCategory:      attr.taskCategory,
			Status:            string(t.Status),
			StartedAt:         unixSecondsPtr(t.StartedAt),
			EndedAt:           unixSecondsPtr(t.EndedAt),
			InputTokens:       t.Usage.Input,
			CachedInputTokens: t.Usage.CachedInput,
			CacheWriteTokens:  t.Usage.CacheWriteInput,
			OutputTokens:      t.Usage.Output,
			ReasoningTokens:   t.Usage.Reasoning,
			TotalTokens:       t.Usage.Total,
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return
	}
	reachedTerminal := false
	for _, row := range rows {
		if terminalCodexTurnStatus(row.Status) && !terminalCodexTurnStatus(state.lastStatus[row.TurnID]) {
			reachedTerminal = true
			break
		}
	}
	if err := m.store.UpsertWorkerTurns(ctx, rows); err != nil {
		log.Printf("session %d: persist codex turns: %v", sessionID, err)
		return
	}
	if state.lastStatus == nil {
		state.lastStatus = map[string]string{}
	}
	for _, row := range rows {
		state.lastStatus[row.TurnID] = row.Status
	}
	if m.onTurnPersisted != nil && m.shouldNotifyTurnPersisted(reachedTerminal) {
		m.onTurnPersisted()
	}
}

func unixSecondsPtr(t *time.Time) *int64 {
	if t == nil || t.IsZero() {
		return nil
	}
	v := t.Unix()
	return &v
}
