package filesync

import (
	"os"
	"testing"

	"github.com/jmelahman/kanban/internal/gittest"
)

// TestMain keeps the git commands in these tests off the repo a pre-commit
// hook runs them from.
func TestMain(m *testing.M) {
	gittest.IsolateEnv()
	os.Exit(m.Run())
}
