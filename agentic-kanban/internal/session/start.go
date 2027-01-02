package session

import (
	"context"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/hooks"
	"github.com/jmelahman/kanban/internal/kanbantoml"
	"github.com/jmelahman/kanban/internal/sandbox"
)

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
	if err := m.restoreWorktree(paths, sess); err != nil {
		m.failed(ctx, sess.ID)
		return nil, err
	}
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
		// The shared config rides inside the writable .git bind; keep it
		// read-only so a worker can't set core.worktree for every checkout.
		gitConfigBinds, err := gitConfigReadOnlyBinds(paths.RepoPath)
		if err != nil {
			return sandbox.Spec{}, err
		}
		spec.ROBinds = append(spec.ROBinds, gitConfigBinds...)
	}
	home, _ := os.UserHomeDir()
	if !restricted {
		prepareSharedCaches(ctx, home, sess.ID, paths.HasRepo, paths.RepoPath, sess.WorktreePath, spec.Direct)
		spec.Binds = append(spec.Binds, sandbox.HomeBinds(home)...)
		for _, b := range cfg.Binds {
			spec.Binds = append(spec.Binds, expandPath(b))
		}
		for _, b := range cfg.ROBinds {
			spec.ROBinds = append(spec.ROBinds, expandPath(b))
		}
		if !spec.Direct {
			appendAgentsBinROBind(&spec)
		}
	}

	// Board-level env vars (decrypted from the DB) ride along. A failure here
	// must not block the launch: the session just starts without them.
	env := maps.Clone(cfg.Env)
	if env == nil {
		env = map[string]string{}
	}
	if !restricted && home != "" {
		for k, v := range sandbox.CacheEnv(home) {
			if _, set := env[k]; !set {
				env[k] = v
			}
		}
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
	applySessionPath(spec.Env, home, spec)
	applyAgentsBinPath(spec.Env)
	return spec, nil
}

// prepareSharedCaches creates the host cache directories mounted into an
// unrestricted sandbox, arranges a worktree's ignored node_modules to live on
// the ~/.bun mount so Bun installs hardlink within one mount, and seeds its
// Cargo target directories for a warm first build.
func prepareSharedCaches(ctx context.Context, home string, sessionID int64, hasRepo bool, repoPath, worktreePath string, direct bool) {
	if err := sandbox.EnsureSharedCaches(home); err != nil {
		log.Printf("session %d: prepare shared caches: %v", sessionID, err)
	}
	if !direct && hasRepo && repoPath != "" && worktreePath != "" {
		if err := sandbox.PrepareBunNodeModules(ctx, home, repoPath, worktreePath); err != nil {
			log.Printf("session %d: prepare bun node_modules: %v", sessionID, err)
		}
		if err := sandbox.PrepareCargoTargets(ctx, repoPath, worktreePath); err != nil {
			log.Printf("session %d: prepare cargo target: %v", sessionID, err)
		}
	}
}

// applySessionPath puts the read-only user tool directories (~/.local/bin,
// ~/.cargo/bin) first on PATH, so a worker shell still finds kanban and cargo
// when the server itself runs with a minimal systemd PATH. Inherited PATH
// entries under any session-writable mount (including ~/.bun/bin, ~/go/bin
// and the worktree) are dropped, so a previous session cannot plant a binary
// there and hijack a later one. It also applies the shared CLI environment
// (resolved kanban directory appended without duplication, plus the NixOS
// login-shell guard).
func applySessionPath(env map[string]string, home string, spec sandbox.Spec) {
	basePath, ok := env["PATH"]
	if !ok {
		basePath = os.Getenv("PATH")
	}
	env["PATH"] = sandbox.PrependToolPath(basePath, home, spec.SessionWritableDirs(home), spec.ROBinds)
	sandbox.ApplyCLIEnv(env, home, spec)
}

// appendAgentsBinROBind keeps a configured [agents].bin_dir readable inside
// the default sandbox profile when $HOME is masked by tmpfs (for example
// ~/.local/share/kanban/agents/bin), without exposing sibling server state
// such as kanban.db.
func appendAgentsBinROBind(spec *sandbox.Spec) {
	binDir := harness.AgentsBinDir()
	if binDir == "" {
		return
	}
	binDir = filepath.Clean(binDir)
	for _, existing := range spec.ROBinds {
		if filepath.Clean(existing) == binDir {
			return
		}
	}
	spec.ROBinds = append(spec.ROBinds, binDir)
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

// opencodeReviewerConfigFor is opencodeConfigFor with the read-only reviewer
// agent definition that auto-review runs. When modelOverride is non-empty it
// overrides [harness].opencode_model for the reviewer process.
func opencodeReviewerConfigFor(stateHome, home string, h *kanbantoml.HarnessSection, modelOverride string) string {
	model := strings.TrimSpace(modelOverride)
	if model == "" && h != nil && h.OpencodeModel != nil {
		model = *h.OpencodeModel
	}
	return harness.OpencodeReviewerConfig(model, opencodePluginDirFor(stateHome, home))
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
