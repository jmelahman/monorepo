package api_test

import (
	"fmt"
	"os"
	"testing"

	"github.com/jmelahman/kanban/internal/kanbantest"
	"github.com/jmelahman/kanban/internal/ptyhold"
	"github.com/jmelahman/kanban/internal/usagetest"
)

// TestMain isolates git, the kanban user config and docker from the caller's
// machine; see kanbantest.IsolateEnv.
func TestMain(m *testing.M) {
	for i, arg := range os.Args {
		if arg == "--pty-hold" {
			var specPath string
			for j := i + 1; j < len(os.Args)-1; j++ {
				if os.Args[j] == "--spec" {
					specPath = os.Args[j+1]
					break
				}
			}
			if err := ptyhold.Run(specPath); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			os.Exit(0)
		}
	}
	kanbantest.IsolateEnv()
	// See REGRESSIONS.md: "Host usage limits change dispatch and notices".
	home, err := os.MkdirTemp("", "kanban-api-home")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	// Usage sampling runs on activity reports, dispatch and queue reads, so
	// every test in this package must keep it off the host's installed CLIs:
	// a host `agy usage --json` reports the caller's real account quota. An
	// empty pinned-agents dir makes every harness unresolvable, which the
	// samplers treat as no plan. Tests that spawn a fake agent point
	// KANBAN_AGENTS_BIN at their own dir (kanbantest.RecordAgentArgv does)
	// or clear it to fall back to PATH.
	agentsBin, err := os.MkdirTemp("", "kanban-api-agents-bin")
	if err != nil {
		panic(err)
	}
	os.Setenv("KANBAN_AGENTS_BIN", agentsBin)
	for _, key := range []string{"XDG_DATA_HOME", "CLAUDE_CONFIG_DIR", "CODEX_HOME"} {
		os.Unsetenv(key)
	}
	if err := usagetest.EmptyOpencodeDB(home); err != nil {
		panic(err)
	}
	code := m.Run()
	_ = os.RemoveAll(home)
	_ = os.RemoveAll(agentsBin)
	os.Exit(code)
}
