package session

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/kanbantoml"
	"github.com/jmelahman/kanban/internal/sandbox"
)

// ErrAgentNotRunning is returned when a session has no agent to talk to.
var ErrAgentNotRunning = errors.New("agent not running")

// pasteSettle is how long the agent gets to take in pasted text before Enter
// submits it. A TUI reading a paste and the Enter in one read would take the
// Enter as part of the paste.
const pasteSettle = 150 * time.Millisecond

// StartAgent starts the session's agent without a terminal attached, so an
// agent such as the director can hand a worker its task. It reports whether
// it started one: false means the agent was already running, and command was
// not used.
func (m *Manager) StartAgent(ctx context.Context, sess *db.Session, harnessID string, command []string, workDir string) (bool, error) {
	if m.AgentRunning(sess.ID) {
		return false, nil
	}
	if sb := m.sandboxFor(sess); sb != nil {
		b, rejoined, err := m.brokers.rejoin(sb, sess.ID, "agent", harnessID, workDir)
		if err != nil {
			return false, err
		}
		if rejoined && b != nil {
			return false, nil
		}
	}
	sb, command, err := m.workerAgentContext(ctx, sess, harnessID, command, workDir)
	if err != nil {
		return false, err
	}
	return m.startPTY(sb, sess.ID, harnessID, command, workDir)
}

func (m *Manager) startPTY(sb *sandbox.Sandbox, id int64, harnessID string, command []string, workDir string) (bool, error) {
	if m.AgentRunning(id) {
		return false, nil
	}
	if sb == nil {
		return false, errors.New("session not running")
	}
	if len(command) == 0 {
		return false, errors.New("no command configured")
	}
	prepareHarness("agent", harnessID, sb, workDir)
	_, started, err := m.brokers.attach(sb, id, "agent", harnessID, command, workDir)
	if err != nil {
		return false, err
	}
	return started, nil
}

// prepareHarness answers the prompts a fresh agent would otherwise wait at
// before it reads its first message, for both headless starts and interactive
// WebSocket attaches.
func prepareHarness(kind, harnessID string, sb *sandbox.Sandbox, workDir string) {
	if kind != "agent" {
		return
	}
	switch harnessID {
	case "claude":
		prepareClaude(sb, workDir)
	case "agy":
		prepareAgy(sb, workDir)
	}
}

// AgentRunning reports whether the session's agent is running.
func (m *Manager) AgentRunning(id int64) bool { return m.brokers.get(id, "agent") != nil }

// AgentHarness returns the harness id the session's running agent was
// started with, and whether an agent is running. An agent that has exited
// is not running.
func (m *Manager) AgentHarness(id int64) (string, bool) {
	b := m.brokers.get(id, "agent")
	if b == nil {
		return "", false
	}
	return b.harness, true
}

// AgentModel returns the launch model of a running Antigravity agent.
func (m *Manager) AgentModel(id int64) (string, bool) {
	if b := m.brokers.get(id, "agent"); b != nil && b.harness == "agy" {
		return b.model, true
	}
	return "", false
}

// WorkersElsewhere returns the harness of every running worker agent except
// those of the given sessions, for counting against the global worker caps.
// Directors and staff agents have negative ids and aren't workers.
func (m *Manager) WorkersElsewhere(except []db.Session) []string {
	if m == nil {
		return nil
	}
	skip := make(map[int64]bool, len(except))
	for i := range except {
		skip[except[i].ID] = true
	}
	m.brokers.mu.Lock()
	defer m.brokers.mu.Unlock()
	var out []string
	for key, b := range m.brokers.perSess {
		if key.kind == "agent" && key.sessionID > 0 && !skip[key.sessionID] {
			out = append(out, b.harness)
		}
	}
	return out
}

// AgentMarker returns the unique $KANBAN_PTY_ID marker for the session's
// running agent, and whether an agent is running. An agent that has exited
// is not running.
func (m *Manager) AgentMarker(id int64) (string, bool) {
	if m == nil {
		return "", false
	}
	b := m.brokers.get(id, "agent")
	if b == nil {
		return "", false
	}
	return b.marker, true
}

// AgentSubmittedAt is when input last entered or cancelled the running agent's
// prompt, zero if it hasn't or none is running.
func (m *Manager) AgentSubmittedAt(id int64) time.Time {
	if m == nil {
		return time.Time{}
	}
	b := m.brokers.get(id, "agent")
	if b == nil {
		return time.Time{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.submittedAt
}

// AgentActivity reports recent PTY output and user typing state for the
// session's running agent.
func (m *Manager) AgentActivity(id int64) AgentActivity {
	b := m.brokers.get(id, "agent")
	if b == nil {
		return AgentActivity{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return AgentActivity{}
	}
	return AgentActivity{
		Running:    true,
		HasOutput:  b.hasOutput,
		LastOutput: b.lastOutput,
		LastInput:  b.lastInput,
		UserTyping: b.typingLen > 0,
	}
}

// SendAgent types text into the session's agent and presses Enter, as a user
// at its terminal would. The text goes in as a bracketed paste, so newlines
// in it don't submit early. Sent to an agent that is still starting, it
// waits for the harness's ReadyMarker first: typed too early it is lost.
// While a permission prompt or dialog shows it types nothing and returns
// ErrPermissionPrompt, so the caller must hold the text and try again.
// See REGRESSIONS.md: "Typed text must not answer a dialog".
func (m *Manager) SendAgent(id int64, text string) error {
	b := m.brokers.get(id, "agent")
	if b == nil {
		return ErrAgentNotRunning
	}
	b.waitReady()
	b.sendMu.Lock()
	defer b.sendMu.Unlock()
	if classifyTurn(time.Now(), b.harness, m.hookStatus(id), b.view()) == turnDialog {
		return ErrPermissionPrompt
	}
	return b.sendPrompt(text)
}

// SendAgentIfIdle makes a best-effort send without waiting for a prompt to
// become idle. The caller supplies the current session status. An agent that
// isn't idle is skipped, except that a dialog returns ErrPermissionPrompt.
func (m *Manager) SendAgentIfIdle(id int64, status, text string) error {
	b := m.brokers.get(id, "agent")
	if b == nil || !b.sendMu.TryLock() {
		return nil
	}
	defer b.sendMu.Unlock()
	if classifyTurn(time.Now(), b.harness, status, b.view()) == turnDialog {
		return ErrPermissionPrompt
	}
	if !b.idleAtPrompt(status) {
		return nil
	}
	return b.sendPrompt(text)
}

// sendPrompt pastes and submits text. The caller holds sendMu.
func (b *sessionPTY) sendPrompt(text string) error {
	b.mu.Lock()
	b.lastInput = time.Now()
	b.mu.Unlock()
	if _, err := b.currentProc().Write([]byte("\x1b[200~" + text + "\x1b[201~")); err != nil {
		return err
	}
	time.Sleep(pasteSettle)
	// Only a composer on screen can be seen to keep the text.
	var before []string
	if b.harness == "opencode" {
		before = b.view().lines
	}
	confirm := opencodeComposerEnd(before) >= 0
	seen := confirm && opencodeComposerHolds(before, text)
	_, err := b.currentProc().Write([]byte("\r"))
	b.mu.Lock()
	b.lastInput = time.Now()
	b.submittedAt = b.lastInput
	b.mu.Unlock()
	if err != nil || !confirm {
		return err
	}
	return b.confirmOpencodeSubmit(text, seen)
}

// AgentScreen returns the session agent's recent terminal output, raw.
func (m *Manager) AgentScreen(id int64) ([]byte, error) {
	b := m.brokers.get(id, "agent")
	if b == nil {
		return nil, ErrAgentNotRunning
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Snapshot(), nil
}

// AgentScreenSize returns the session agent's recent terminal output and the
// PTY's current size, so callers can replay the stream through a terminal
// emulator of the right dimensions. Raw output comes first.
func (m *Manager) AgentScreenSize(id int64) ([]byte, uint, uint, error) {
	raw, cols, rows, _, err := m.AgentScreenModel(id)
	return raw, cols, rows, err
}

// AgentScreenModel captures a screen and the model of the same process,
// even if a concurrent model switch replaces that process.
func (m *Manager) AgentScreenModel(id int64) ([]byte, uint, uint, string, error) {
	b := m.brokers.get(id, "agent")
	if b == nil {
		return nil, 0, 0, "", ErrAgentNotRunning
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	cols, rows := b.cols, b.rows
	if cols == 0 || rows == 0 {
		cols, rows = 120, 40
	}
	return b.buf.Snapshot(), cols, rows, b.model, nil
}

// StopAgent ends the session's agent, if one is running.
func (m *Manager) StopAgent(ctx context.Context, id int64) {
	b := m.brokers.get(id, "agent")
	if b == nil {
		return
	}
	b.shutdown()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), endPTYTimeout)
	defer cancel()
	if m.endPTY != nil {
		_ = m.endPTY(ctx, b)
	}
}

// A standalone agent runs in a sandbox the caller owns rather than a
// session's, such as a board's director. Its id must not be a session's:
// callers use negative ids.

// StartStandalone starts an agent in sb under id unless one is running, and
// reports whether it started one.
func (m *Manager) StartStandalone(id int64, sb *sandbox.Sandbox, harnessID string, command []string, workDir string) (bool, error) {
	return m.startPTY(sb, id, harnessID, command, workDir)
}

// AttachStandalone connects a WebSocket to a running standalone agent.
func (m *Manager) AttachStandalone(id int64, sb *sandbox.Sandbox, w http.ResponseWriter, r *http.Request) error {
	if !m.AgentRunning(id) {
		http.Error(w, ErrAgentNotRunning.Error(), http.StatusConflict)
		return ErrAgentNotRunning
	}
	return m.attachSandbox(sb, id, w, r, "agent", "", []string{"true"}, "")
}

// AttachStandaloneShell connects a WebSocket to a plain shell in sb under
// id, brokered as kind "shell" independently of any agent under the same id.
// It starts the shell on first attach and reattaches to the running shell on
// later attaches, even when the previous WebSocket closed.
func (m *Manager) AttachStandaloneShell(id int64, sb *sandbox.Sandbox, w http.ResponseWriter, r *http.Request, workDir string) error {
	return m.attachSandbox(sb, id, w, r, "shell", "", shellCommand(), workDir)
}

// StandaloneSpec is the sandbox for a standalone agent that works in a
// board's checkout rather than a session's worktree, such as the director.
// It may write only binds; it gets the board's [sandbox] devShell, binds and
// env, and its board env vars, as a session would, with protect set last.
func (m *Manager) StandaloneSpec(ctx context.Context, b *db.Board, dir string, binds []string, protect map[string]string, roleKey ...string) (sandbox.Spec, error) {
	paths := ResolvePaths(b, &db.Session{})
	root := dir
	if paths.HasRepo {
		root = paths.RepoPath
	}
	file := kanbantoml.LoadFrom(root, dir)
	cfg := file.Sandbox
	if cfg == nil {
		cfg = &kanbantoml.SandboxSection{}
	}
	if err := sandbox.ValidateProfile(cfg); err != nil {
		return sandbox.Spec{}, err
	}
	spec := sandbox.Spec{Dir: dir, Direct: m.direct || (cfg.Enabled != nil && !*cfg.Enabled)}
	if cfg.NixDevelop != nil {
		spec.NixDevelop = expandPath(*cfg.NixDevelop)
	}
	restricted := !spec.Direct && sandbox.RestrictedProfile(cfg)
	if restricted {
		key := firstKey(roleKey)
		if key == "" {
			key = fmt.Sprintf("standalone-%d-%s", b.ID, shortHash(dir))
		}
		home, err := m.restrictedStateHome(key)
		if err != nil {
			return sandbox.Spec{}, fmt.Errorf("create restricted sandbox state home: %w", err)
		}
		spec.StateHome = home
	}
	// Keep the checkout and working directory visible read-only when $HOME is
	// masked (or replaced by a restricted state home), mounted before Binds so
	// .board/ and any caller-requested writable paths overlay them read-write.
	appendStandalonePreROBinds(&spec, paths, dir, binds)
	spec.Binds = append(spec.Binds, binds...)
	if paths.HasRepo {
		// Role binds (the board shell) may include the repo's .git writable;
		// keep the shared config read-only there too.
		gitConfigBinds, err := gitConfigReadOnlyBinds(paths.RepoPath)
		if err != nil {
			return sandbox.Spec{}, err
		}
		spec.ROBinds = append(spec.ROBinds, gitConfigBinds...)
	}
	home, _ := os.UserHomeDir()
	if !restricted {
		prepareStandaloneCaches(ctx, b.ID, home, paths.RepoPath, root, paths.HasRepo, spec.Direct)
		spec.Binds = append(spec.Binds, sandbox.HomeBinds(home)...)
		for _, p := range cfg.Binds {
			spec.Binds = append(spec.Binds, expandPath(p))
		}
		for _, p := range cfg.ROBinds {
			spec.ROBinds = append(spec.ROBinds, expandPath(p))
		}
		if !spec.Direct {
			appendAgentsBinROBind(&spec)
		}
	}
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
		} else if d, err := sandbox.ClaudeConfigDir(home); err == nil {
			env["CLAUDE_CONFIG_DIR"] = d
		}
	}
	if _, set := env[harness.OpencodeConfigEnv]; !set && home != "" {
		env[harness.OpencodeConfigEnv] = opencodeConfigFor(spec.StateHome, home, file.Harness)
	}
	if vars, err := m.store.GetBoardEnvVars(ctx, b.ID); err == nil {
		maps.Copy(env, vars)
	}
	if err := spec.Validate(); err != nil {
		return sandbox.Spec{}, err
	}
	spec.Env = mergeEnv(env, protect)
	applySessionPath(spec.Env, home, spec)
	applyAgentsBinPath(spec.Env)
	return spec, nil
}

func appendStandalonePreROBinds(spec *sandbox.Spec, paths ResolvedPaths, dir string, binds []string) {
	add := func(p string) {
		if p == "" {
			return
		}
		cp := filepath.Clean(p)
		for _, b := range binds {
			if b != "" && filepath.Clean(b) == cp {
				return
			}
		}
		for _, existing := range spec.PreROBinds {
			if filepath.Clean(existing) == cp {
				return
			}
		}
		spec.PreROBinds = append(spec.PreROBinds, cp)
	}
	if paths.HasRepo {
		add(paths.RepoPath)
	}
	add(dir)
}

func prepareStandaloneCaches(ctx context.Context, boardID int64, home, repoPath, root string, hasRepo, direct bool) {
	if err := sandbox.EnsureSharedCaches(home); err != nil {
		log.Printf("standalone sandbox for board %d: prepare shared caches: %v", boardID, err)
	}
	if !direct && hasRepo && root != "" {
		if err := sandbox.PrepareBunNodeModules(ctx, home, repoPath, root); err != nil {
			log.Printf("standalone sandbox for board %d: prepare bun node_modules: %v", boardID, err)
		}
		if err := sandbox.PrepareCargoTargets(ctx, repoPath, root); err != nil {
			log.Printf("standalone sandbox for board %d: prepare cargo target: %v", boardID, err)
		}
	}
}

// ReviewerSpec is the read-only sandbox for the headless first-pass peer
// reviewer. It can read the board's repo and the session's worktree (mounted
// read-only), gets the agent state home binds it needs to start, and has no
// board env vars or KANBAN_* control variables from the server. It never
// mounts the worktree, repo git dir, or project [sandbox].binds read-write.
func (m *Manager) ReviewerSpec(b *db.Board, dir string, roleKey ...string) (sandbox.Spec, error) {
	return m.ReviewerSpecForModel(b, dir, "", roleKey...)
}

// ReviewerSpecForModel is ReviewerSpec with an optional OpenCode model override
// (in provider/model or provider/model#variant form). When set, the reviewer's
// OPENCODE_CONFIG_CONTENT uses that model and gets an isolated
// XDG_STATE_HOME/opencode/model.json so remembered variants in the user's
// model.json cannot override the configured reviewer effort or model.
func (m *Manager) ReviewerSpecForModel(b *db.Board, dir, opencodeModel string, roleKey ...string) (sandbox.Spec, error) {
	paths := ResolvePaths(b, &db.Session{})
	root := dir
	if paths.HasRepo {
		root = paths.RepoPath
	}
	file := kanbantoml.LoadFrom(root, dir)
	cfg := file.Sandbox
	if cfg == nil {
		cfg = &kanbantoml.SandboxSection{}
	}
	if err := sandbox.ValidateProfile(cfg); err != nil {
		return sandbox.Spec{}, err
	}
	spec := sandbox.Spec{Dir: dir, Direct: m.direct || (cfg.Enabled != nil && !*cfg.Enabled)}
	if cfg.NixDevelop != nil {
		spec.NixDevelop = expandPath(*cfg.NixDevelop)
	}
	key := firstKey(roleKey)
	if key == "" {
		key = fmt.Sprintf("reviewer-%d-%s", b.ID, shortHash(dir))
	}
	restricted := !spec.Direct && sandbox.RestrictedProfile(cfg)
	if restricted {
		home, err := m.restrictedStateHome(key)
		if err != nil {
			return sandbox.Spec{}, fmt.Errorf("create restricted sandbox state home: %w", err)
		}
		spec.StateHome = home
	}
	home, _ := os.UserHomeDir()
	if !restricted {
		spec.Binds = append(spec.Binds, sandbox.HomeBinds(home)...)
	}
	if paths.RepoPath != "" {
		spec.ROBinds = append(spec.ROBinds, paths.RepoPath)
	}
	if dir != "" {
		spec.ROBinds = append(spec.ROBinds, dir)
	}
	if !restricted {
		for _, p := range cfg.ROBinds {
			spec.ROBinds = append(spec.ROBinds, expandPath(p))
		}
		if !spec.Direct {
			appendAgentsBinROBind(&spec)
		}
	}
	env := map[string]string{}
	if !spec.Direct && home != "" {
		if restricted {
			env["CLAUDE_CONFIG_DIR"] = filepath.Join(home, ".claude")
		} else if d, err := sandbox.ClaudeConfigDir(home); err == nil {
			env["CLAUDE_CONFIG_DIR"] = d
		}
	}
	if home != "" {
		opencodeModel = strings.TrimSpace(opencodeModel)
		env[harness.OpencodeConfigEnv] = opencodeReviewerConfigFor(spec.StateHome, home, file.Harness, opencodeModel)
		if opencodeModel != "" && harness.ValidateOpencodeModel(opencodeModel) == nil {
			// Isolate model.json so OpenCode's remembered variant cannot drift.
			target, writeDir := opencodeStateDirFor(spec.StateHome, home, key)
			if err := harness.WriteOpencodeModelState(writeDir, opencodeModel); err != nil {
				log.Printf("write opencode reviewer model state for %s: %v", key, err)
			} else {
				env["XDG_STATE_HOME"] = target
			}
		}
	}
	applySessionPath(env, home, spec)
	applyAgentsBinPath(env)
	if err := spec.Validate(); err != nil {
		return sandbox.Spec{}, err
	}
	spec.Env = env
	spec.UnsetPrefixes = []string{"KANBAN_"}
	return spec, nil
}

func firstKey(keys []string) string {
	if len(keys) == 0 {
		return ""
	}
	return keys[0]
}

func shortHash(s string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(s))
	return strconv.FormatUint(h.Sum64(), 16)
}

// prepareClaude answers the prompts Claude Code would otherwise wait at
// before it reads its first message, since nobody is at the terminal: the
// folder-trust prompt, and the Code Mode opt-in when the sandbox asks for it.
func prepareClaude(sb *sandbox.Sandbox, workDir string) {
	var (
		dir string
		err error
	)
	if sb != nil && sb.Spec.StateHome != "" {
		// A restricted sandbox can point CLAUDE_CONFIG_DIR at a directory
		// under $HOME other than ~/.claude; map it into the dedicated state
		// home and never fall back to host state when it is unavailable.
		dir = harness.ClaudeStateDir(sb.Spec.StateHome, sb.Spec.Env)
		if dir == "" {
			log.Printf("claude config: CLAUDE_CONFIG_DIR is unavailable in the restricted sandbox")
			return
		}
		dir, err = sandbox.PrepareClaudeConfigDir(dir, filepath.Join(sb.Spec.StateHome, ".claude.json"))
	} else {
		home, homeErr := os.UserHomeDir()
		if homeErr != nil || home == "" {
			return
		}
		dir, err = sandbox.ClaudeConfigDir(home)
	}
	if err != nil {
		log.Printf("claude config: %v", err)
		return
	}
	if workDir != "" {
		if err := sandbox.TrustDir(dir, workDir); err != nil {
			log.Printf("trust %s for claude: %v", workDir, err)
		}
	}
	if sb != nil && sb.Spec.Env["CLAUDE_CODE_EXPERIMENTAL_CODE_MODE"] == "1" {
		if err := sandbox.AcceptCodeMode(dir); err != nil {
			log.Printf("accept code mode for claude: %v", err)
		}
	}
}

// prepareAgy trusts workDir in Antigravity CLI's trustedWorkspaces setting, so
// an agy started in a fresh kanban worktree doesn't stop at "Do you trust the
// contents of this project?". Tests starting agy must isolate HOME to a temp
// dir so they don't edit the developer's settings.json.
func prepareAgy(sb *sandbox.Sandbox, workDir string) {
	if workDir == "" {
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	if sb != nil && sb.Spec.StateHome != "" {
		home = sb.Spec.StateHome
	}
	if err := sandbox.TrustAgyDir(home, workDir); err != nil {
		log.Printf("trust %s for agy: %v", workDir, err)
	}
}
