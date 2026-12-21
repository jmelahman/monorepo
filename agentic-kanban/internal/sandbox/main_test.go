package sandbox

import (
	"os"
	"testing"

	"github.com/jmelahman/kanban/internal/gittest"
)

// TestMain isolates git from the caller's environment and gitconfig, so a
// test that creates or inspects a repo never writes the repo a pre-commit
// hook ran from.
func TestMain(m *testing.M) {
	gittest.IsolateEnv()
	os.Exit(m.Run())
}
