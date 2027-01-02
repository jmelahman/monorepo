package session

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/sandbox"
)

// Codex's default shell environment policy only inherits a core allowlist.
// A session launch must override it so the worker's shell commands get the
// KANBAN_* variables the CLI uses to reach the board server.
func TestCodexContextKeepsSessionServerEnvReachable(t *testing.T) {
	sb := &sandbox.Sandbox{Spec: sandbox.Spec{Env: map[string]string{
		"KANBAN_SESSION_ID": "42",
		"KANBAN_BOARD_ID":   "7",
		"KANBAN_API_URL":    "http://127.0.0.1:7474",
	}}}
	base := []string{"codex", "--sandbox", "danger-full-access", "--ask-for-approval", "never", "fix it"}
	_, cmd, err := ConfigureAgent(sb, "codex", base, t.TempDir(), board.Director{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(cmd, `shell_environment_policy.inherit="all"`) {
		t.Fatalf("codex launch = %q, want shell_environment_policy.inherit=all", cmd)
	}
}

// Codex's shell snapshot sources user rc files (such as ~/.zshrc) that can
// re-export GOPATH=~/.go after the sandbox environment is applied. Every
// CacheEnv key set on the sandbox must be pinned through
// shell_environment_policy.set so the sandbox's writable caches win, while
// unrelated session variables stay out of .set.
func TestCodexContextPinsSandboxCacheEnvOnly(t *testing.T) {
	home := t.TempDir()
	env := sandbox.CacheEnv(home)
	env["GOPATH"] = filepath.Join(home, "custom-go")
	env["KANBAN_API_URL"] = "http://127.0.0.1:7474"
	sb := &sandbox.Sandbox{Spec: sandbox.Spec{Env: env}}
	base := []string{"codex", "--sandbox", "danger-full-access", "--ask-for-approval", "never", "fix it"}

	_, cmd, err := ConfigureAgent(sb, "codex", base, t.TempDir(), board.Director{})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range sandbox.CacheEnvKeys {
		want := `shell_environment_policy.set.` + k + `="` + env[k] + `"`
		if !slices.Contains(cmd, want) {
			t.Errorf("codex launch = %q, missing %q", cmd, want)
		}
	}
	for _, arg := range cmd {
		if strings.HasPrefix(arg, "shell_environment_policy.set.KANBAN_") {
			t.Errorf("unexpected non-cache variable pinned in codex launch: %q", arg)
		}
	}

	// Restricted sandboxes without CacheEnv must not emit empty .set flags.
	_, restrictedCmd, err := ConfigureAgent(&sandbox.Sandbox{Spec: sandbox.Spec{StateHome: t.TempDir()}}, "codex", base, t.TempDir(), board.Director{})
	if err != nil {
		t.Fatal(err)
	}
	for _, arg := range restrictedCmd {
		if strings.HasPrefix(arg, "shell_environment_policy.set.") {
			t.Errorf("restricted codex launch pinned cache env unexpectedly: %q", arg)
		}
	}
}

func TestAgyContextSettingsAreUnchanged(t *testing.T) {
	cmd := harness.Get("agy").PTYCommand
	sb := &sandbox.Sandbox{Spec: sandbox.Spec{Env: map[string]string{"EXAMPLE": "value"}}}
	for _, limits := range []board.Director{{}, {AutocompactTokens: 150000}} {
		gotSB, gotCmd, err := ConfigureAgent(sb, "agy", cmd, "", limits)
		if err != nil || gotSB != sb || !slices.Equal(gotCmd, cmd) {
			t.Fatalf("agy launch changed with cap %d: %v, %v, %v", limits.AutocompactTokens, gotSB, gotCmd, err)
		}
	}
}

func TestRestrictedConfigureAgentUsesDedicatedCodexHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	hostCodex := filepath.Join(t.TempDir(), "host-codex")
	writeConfig := func(dir, server string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		body := "[mcp_servers." + server + "]\ncommand = \"x\"\n"
		if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeConfig(hostCodex, "hostleak")
	t.Setenv("CODEX_HOME", hostCodex)
	stateHome := filepath.Join(t.TempDir(), "state")
	writeConfig(filepath.Join(stateHome, ".codex"), "restrictedonly")

	base := []string{"codex", "--sandbox", "danger-full-access", "--ask-for-approval", "never", "fix it"}
	_, cmd, err := ConfigureAgent(&sandbox.Sandbox{Spec: sandbox.Spec{StateHome: stateHome}}, "codex", base, t.TempDir(), board.Director{})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(cmd, "\x00")
	if strings.Contains(joined, "hostleak") {
		t.Fatalf("restricted codex launch read host CODEX_HOME: %q", cmd)
	}
	if !strings.Contains(joined, "restrictedonly") {
		t.Fatalf("restricted codex launch missing state-home config: %q", cmd)
	}

	_, cmd, err = ConfigureAgent(&sandbox.Sandbox{Spec: sandbox.Spec{StateHome: stateHome, Env: map[string]string{"CODEX_HOME": hostCodex}}}, "codex", base, t.TempDir(), board.Director{})
	if err != nil {
		t.Fatal(err)
	}
	joined = strings.Join(cmd, "\x00")
	if strings.Contains(joined, "hostleak") || strings.Contains(joined, "restrictedonly") {
		t.Fatalf("outside-home sandbox CODEX_HOME should be unavailable, got %q", cmd)
	}
}

func TestWorkerAgentContextClaudeMCP(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfgDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}

	repo := filepath.Join(t.TempDir(), "repo")
	worktree := filepath.Join(t.TempDir(), "wt")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(worktree, 0o755); err != nil {
		t.Fatal(err)
	}
	writeJSON := func(path string, v any) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	store, err := db.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	b := &db.Board{Name: "MCP", Slug: "mcp", RepoPath: repo, BaseBranch: "main"}
	if err := store.CreateBoard(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	cols, err := store.ListColumns(context.Background(), b.ID)
	if err != nil || len(cols) == 0 {
		t.Fatalf("ListColumns: %v", err)
	}
	tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: "test", Slug: "test", Position: 1}
	if err := store.CreateTicket(context.Background(), tk); err != nil {
		t.Fatal(err)
	}
	sess := &db.Session{
		TicketID:     tk.ID,
		WorktreePath: worktree,
		BranchName:   "kanban/mcp/test",
		Status:       db.SessionStatusIdle,
	}
	if err := store.UpsertSession(context.Background(), sess); err != nil {
		t.Fatal(err)
	}
	sbID := "sbx-claude-mcp"
	sess.ContainerID = &sbID
	sb := &sandbox.Sandbox{
		ID: sbID,
		Spec: sandbox.Spec{
			Dir: worktree,
			Env: map[string]string{"CLAUDE_CONFIG_DIR": cfgDir},
		},
	}
	m := &Manager{store: store, sandboxes: map[int64]*sandbox.Sandbox{sess.ID: sb}}

	// 1. No .mcp.json: no --settings flag.
	_, cmd, err := m.workerAgentContext(context.Background(), sess, "claude", []string{"claude"}, worktree)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(cmd, "--settings") {
		t.Fatalf("unexpected --settings with no .mcp.json: %q", cmd)
	}

	// 2. Unapproved and approved servers: only unapproved is disabled, and
	// ConfigureAgent (used by director/staff) stays unchanged.
	writeJSON(filepath.Join(worktree, ".mcp.json"), map[string]any{
		"mcpServers": map[string]any{
			"approved":   map[string]any{"command": "true"},
			"unapproved": map[string]any{"command": "true"},
		},
	})
	writeJSON(filepath.Join(cfgDir, ".claude.json"), map[string]any{
		"projects": map[string]any{
			repo: map[string]any{"enabledMcpjsonServers": []string{"approved"}},
		},
	})

	_, cmd, err = m.workerAgentContext(context.Background(), sess, "claude", []string{"claude"}, worktree)
	if err != nil {
		t.Fatal(err)
	}
	idx := slices.Index(cmd, "--settings")
	if idx < 0 || idx+1 >= len(cmd) {
		t.Fatalf("missing --settings in worker cmd: %q", cmd)
	}
	var got struct {
		Disabled []string `json:"disabledMcpjsonServers"`
	}
	if err := json.Unmarshal([]byte(cmd[idx+1]), &got); err != nil {
		t.Fatalf("invalid --settings %q: %v", cmd[idx+1], err)
	}
	if !slices.Equal(got.Disabled, []string{"unapproved"}) {
		t.Fatalf("disabledMcpjsonServers = %q, want [unapproved]", got.Disabled)
	}

	_, dirCmd, err := ConfigureAgent(sb, "claude", []string{"claude"}, worktree, board.Director{})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(dirCmd, "--settings") {
		t.Fatalf("ConfigureAgent should not inject --settings for directors/staff: %q", dirCmd)
	}
}
