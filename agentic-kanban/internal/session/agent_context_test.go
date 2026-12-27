package session

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/board"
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
