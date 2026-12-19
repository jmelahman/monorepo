package director

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/filesync"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/session"
)

// Send types a message to the director, as the user would in its pane.
func (d *Director) Send(boardID int64, text string) error {
	if err := d.cfg.Sessions.SendAgent(ptyID(boardID), text); err != nil {
		if errors.Is(err, session.ErrAgentNotRunning) {
			return ErrNotRunning
		}
		return err
	}
	return nil
}

// Screen returns what the director's terminal has shown lately.
func (d *Director) Screen(boardID int64) ([]byte, error) {
	raw, _, _, err := d.cfg.Sessions.AgentScreenSize(ptyID(boardID))
	return raw, err
}

// ScreenSize returns the director's raw terminal output and PTY size.
func (d *Director) ScreenSize(boardID int64) ([]byte, uint, uint, error) {
	return d.cfg.Sessions.AgentScreenSize(ptyID(boardID))
}

// Log returns the last n messages of the director's conversation.
func (d *Director) Log(boardID int64, n int) ([]harness.Turn, error) {
	st := d.load(boardID)
	state := d.sandboxStateFor(context.Background(), boardID, fmt.Sprintf("director-%d", boardID))
	var (
		turns []harness.Turn
		err   error
	)
	switch st.agent() {
	case "claude":
		path := harness.ClaudeTranscriptFor(state.Home, state.Env, st.ClaudeSessionID)
		if path == "" {
			return []harness.Turn{}, nil
		}
		turns, err = harness.ClaudeTail(path, n)
	case "codex":
		if st.codexPath == "" || !codexPathAllowed(state, st.codexPath) || harness.CodexSessionID(st.codexPath, "") != st.CodexSessionID {
			return []harness.Turn{}, nil
		}
		turns, err = harness.CodexTail(st.codexPath, n)
	case "opencode":
		path := harness.OpencodeSessionFor(state.Home, state.Env, st.OpencodeSessionID)
		if path == "" {
			return []harness.Turn{}, nil
		}
		turns, err = harness.OpencodeTail(path, st.OpencodeSessionID, n)
	default:
		// Antigravity's conversations aren't a format we read; the UI shows
		// its terminal instead.
		return []harness.Turn{}, nil
	}
	if err != nil {
		return nil, err
	}
	// The prompts the server starts it with aren't the user's words.
	return slices.DeleteFunc(turns, func(t harness.Turn) bool {
		return t.Role == "user" && isServerPrompt(t.Text)
	}), nil
}

// Attach connects a browser terminal to the running director.
func (d *Director) Attach(boardID int64, w http.ResponseWriter, r *http.Request) error {
	sb := d.Sandbox(boardID)
	if sb == nil {
		http.Error(w, ErrNotRunning.Error(), http.StatusConflict)
		return ErrNotRunning
	}
	return d.cfg.Sessions.AttachStandalone(ptyID(boardID), sb, w, r)
}

// AttachShell connects a browser terminal to a plain shell at the board's
// checkout: its repo root, or its project_dir under that. The shell runs in
// its own standalone sandbox built like a ticket session's (the full checkout,
// mount path and the repo's .git directory writable, the user's agent-state
// home binds, and the board's [sandbox] config; [sandbox] enabled = false runs
// it on the host). It is keyed under the director's negative id with kind
// "shell", so it is independent of the director agent and survives director
// pauses and tab switches, just as a ticket's shell outlives its pane.
func (d *Director) AttachShell(ctx context.Context, boardID int64, w http.ResponseWriter, r *http.Request) error {
	sb, root, err := d.boardShellSandbox(ctx, boardID)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, db.ErrNotFound) {
			status = http.StatusNotFound
		} else if errors.Is(err, errBoardShellNoCheckout) {
			status = http.StatusBadRequest
		}
		http.Error(w, err.Error(), status)
		return err
	}
	if !sb.Spec.Direct {
		if err := sandbox.Available(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return err
		}
	}
	return d.cfg.Sessions.AttachStandaloneShell(ptyID(boardID), sb, w, r, root)
}

var errBoardShellNoCheckout = errors.New("has no repo checkout for a shell")

// boardShellSandbox builds the sandbox for a board's TERMINAL pane shell.
// Its HISTFILE lives in the board's persistent shell state dir, which is bound
// read-write into the sandbox so zsh can lock and append history without
// making $HOME or ~/.zsh_history writable. A board-specific ZDOTDIR wrapper
// re-applies HISTFILE after the user's .zshrc, which may point it back at
// ~/.zsh_history. See REGRESSIONS.md: "Terminal shell history must use a
// writable bind".
func (d *Director) boardShellSandbox(ctx context.Context, boardID int64) (*sandbox.Sandbox, string, error) {
	b, err := d.cfg.Store.GetBoard(ctx, boardID)
	if err != nil {
		return nil, "", err
	}
	root := filesync.Root(b)
	if root == "" {
		return nil, "", fmt.Errorf("board %q %w", b.Slug, errBoardShellNoCheckout)
	}
	historyDir, err := d.shellStateDir(b.ID)
	if err != nil {
		return nil, "", err
	}
	if err := os.MkdirAll(historyDir, 0o700); err != nil {
		return nil, "", fmt.Errorf("create board shell history dir: %w", err)
	}
	binds := []string{root, historyDir}
	if b.RepoPath != "" && b.RepoPath != root {
		binds = append(binds, b.RepoPath)
	}
	if b.MountPath != "" && b.MountPath != root && b.MountPath != b.RepoPath {
		binds = append(binds, b.MountPath)
	}
	if b.RepoPath != "" {
		gitDir := filepath.Join(b.RepoPath, ".git")
		if fi, err := os.Stat(gitDir); err == nil && fi.IsDir() {
			binds = append(binds, gitDir)
		}
	}
	spec, err := d.cfg.Sessions.StandaloneSpec(ctx, b, root, binds, map[string]string{
		"KANBAN_BOARD_ID": strconv.FormatInt(b.ID, 10),
		"KANBAN_API_URL":  d.cfg.APIBase,
	}, fmt.Sprintf("director-shell-%d", b.ID))
	if err != nil {
		return nil, "", err
	}
	zdotdir, histfile, err := prepareBoardShellZdotdir(historyDir, spec.Env["ZDOTDIR"])
	if err != nil {
		return nil, "", err
	}
	spec.Env["HISTFILE"] = histfile
	spec.Env["ZDOTDIR"] = zdotdir
	// A board shell is not a worker session, even if the server environment
	// or an old board env row still carries KANBAN_SESSION_ID.
	delete(spec.Env, "KANBAN_SESSION_ID")
	spec.Unset = append(spec.Unset, "KANBAN_SESSION_ID")
	sb := &sandbox.Sandbox{ID: fmt.Sprintf("director-shell-%d", boardID), Spec: spec}
	return sb, root, nil
}

// prepareBoardShellZdotdir writes a ZDOTDIR wrapper that preserves the user's
// zsh startup files and pins HISTFILE to the board shell's writable history
// file after the user's .zshrc runs. It returns the wrapper ZDOTDIR and the
// history file path.
func prepareBoardShellZdotdir(historyDir, userZdotdir string) (string, string, error) {
	zdotdir := filepath.Join(historyDir, "zdotdir")
	if err := os.MkdirAll(zdotdir, 0o700); err != nil {
		return "", "", fmt.Errorf("create board shell ZDOTDIR: %w", err)
	}
	userExpr := `"$HOME"`
	if user := strings.TrimSpace(userZdotdir); user != "" {
		userExpr = shellQuote(user)
	}
	histfile := filepath.Join(historyDir, ".zsh_history")
	header := "# Managed by kanban for the board TERMINAL pane; edits are overwritten.\n"
	sourceFile := func(name string, keepWrapperZDOTDIR bool) string {
		restore := "ZDOTDIR=" + shellQuote(zdotdir) + "\n"
		if !keepWrapperZDOTDIR {
			restore = ""
		}
		return fmt.Sprintf("%s__kanban_user_zdotdir=%s\nif [[ -r \"$__kanban_user_zdotdir/%s\" ]]; then\n  ZDOTDIR=\"$__kanban_user_zdotdir\"\n  source \"$__kanban_user_zdotdir/%s\"\nfi\n",
			header, userExpr, name, name) + restore + "unset __kanban_user_zdotdir\n"
	}
	zshrc := fmt.Sprintf("%s__kanban_user_zdotdir=%s\nZDOTDIR=\"$__kanban_user_zdotdir\"\nif [[ -r \"$ZDOTDIR/.zshrc\" ]]; then\n  source \"$ZDOTDIR/.zshrc\"\nfi\nHISTFILE=%s\nunset __kanban_user_zdotdir\n",
		header, userExpr, shellQuote(histfile))
	files := map[string]string{
		".zshenv":   sourceFile(".zshenv", true),
		".zprofile": sourceFile(".zprofile", true),
		".zshrc":    zshrc,
	}
	for name, body := range files {
		if err := writeBoardShellFile(filepath.Join(zdotdir, name), []byte(body), 0o600); err != nil {
			return "", "", fmt.Errorf("write board shell %s wrapper: %w", name, err)
		}
	}
	return zdotdir, histfile, nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func writeBoardShellFile(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// shellStateDir is a board's persistent directory for TERMINAL pane state such
// as shell history.
func (d *Director) shellStateDir(boardID int64) (string, error) {
	root := d.cfg.StateDir
	if root == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			return "", fmt.Errorf("resolve board shell state dir: %w", err)
		}
		root = filepath.Join(cache, "kanban", "director")
	}
	return filepath.Join(root, "shells", strconv.FormatInt(boardID, 10)), nil
}

// findAgy fills in the Antigravity conversation the director started, once
// it's on disk, and saves it so a restart resumes it.
func (d *Director) findAgy(boardID int64, st *State) {
	if st.AgyConversationID != "" {
		return
	}
	d.mu.Lock()
	start, ok := d.agy[boardID]
	d.mu.Unlock()
	if !ok {
		return
	}
	id := harness.AgyNewFor(start.stateHome, start.before, start.since)
	if id == "" {
		return
	}
	st.AgyConversationID = id
	d.mu.Lock()
	delete(d.agy, boardID)
	d.mu.Unlock()
	if err := d.save(boardID, *st); err != nil {
		log.Printf("director: board %d: %v", boardID, err)
	}
}

// transcript is the file of the director's current conversation, or "".
func (d *Director) transcript(boardID int64, st State) string {
	state := d.sandboxStateFor(context.Background(), boardID, fmt.Sprintf("director-%d", boardID))
	switch st.agent() {
	case "agy":
		d.findAgy(boardID, &st)
		return harness.AgyConversationFor(state.Home, st.AgyConversationID)
	case "codex":
		if !codexPathAllowed(state, st.codexPath) {
			return ""
		}
		return st.codexPath
	case "opencode":
		return harness.OpencodeSessionFor(state.Home, state.Env, st.OpencodeSessionID)
	}
	return harness.ClaudeTranscriptFor(state.Home, state.Env, st.ClaudeSessionID)
}

// codexPathUnderHome reports whether path is under home's sessions directory.
// An empty home is never usable.
func codexPathUnderHome(home, path string) bool {
	if home == "" || path == "" || !filepath.IsAbs(path) {
		return false
	}
	rel, err := filepath.Rel(filepath.Join(home, "sessions"), filepath.Clean(path))
	if err != nil || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return true
}

// codexPathAllowed lets the default profile use its persisted host path, and
// in the restricted profile requires the path to live under the dedicated
// state home's Codex sessions directory.
func codexPathAllowed(state session.SandboxState, path string) bool {
	if state.Home == "" {
		return true
	}
	return codexPathUnderHome(harness.CodexStateHome(state.Home, state.Env), path)
}

func (d *Director) sandboxStateFor(ctx context.Context, boardID int64, key string) session.SandboxState {
	b, err := d.cfg.Store.GetBoard(ctx, boardID)
	if err != nil {
		return session.SandboxState{}
	}
	return d.cfg.Sessions.StandaloneSandboxState(ctx, b, filesync.Root(b), key)
}

// SetAgent switches the harness the director runs on, restarting it if it
// was running. The board, brief and roadmap are files, so the new agent
// picks up the work where the old one left it.
func (d *Director) SetAgent(ctx context.Context, boardID int64, agent string) (*Status, error) {
	if !slices.Contains(Agents, agent) {
		return nil, fmt.Errorf("the director runs on %v, not %q", Agents, agent)
	}
	st := d.load(boardID)
	if st.agent() == agent {
		return d.Status(ctx, boardID)
	}
	running := d.cfg.Sessions.AgentRunning(ptyID(boardID))
	if running {
		if _, err := d.Stop(ctx, boardID); err != nil {
			return nil, err
		}
		st = d.load(boardID)
	}
	st.Agent = agent
	d.mu.Lock()
	delete(d.agy, boardID)
	d.mu.Unlock()
	if err := d.save(boardID, st); err != nil {
		return nil, err
	}
	if running {
		return d.Start(ctx, boardID)
	}
	return d.published(ctx, boardID)
}
