package session

import (
	"slices"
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
