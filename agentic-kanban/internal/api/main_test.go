package api_test

import (
	"os"
	"testing"

	"github.com/jmelahman/kanban/internal/kanbantest"
	"github.com/jmelahman/kanban/internal/usagetest"
)

// TestMain isolates git, the kanban user config and docker from the caller's
// machine; see kanbantest.IsolateEnv.
func TestMain(m *testing.M) {
	kanbantest.IsolateEnv()
	// See REGRESSIONS.md: "Host usage limits change dispatch and notices".
	home, err := os.MkdirTemp("", "kanban-api-home")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	for _, key := range []string{"XDG_DATA_HOME", "CLAUDE_CONFIG_DIR", "CODEX_HOME"} {
		os.Unsetenv(key)
	}
	if err := usagetest.EmptyOpencodeDB(home); err != nil {
		panic(err)
	}
	code := m.Run()
	_ = os.RemoveAll(home)
	os.Exit(code)
}
