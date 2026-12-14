package server

import (
	"os"
	"testing"

	"github.com/jmelahman/kanban/internal/kanbantest"
)

// TestMain isolates git, the kanban user config and docker from the caller's
// machine; see kanbantest.IsolateEnv. Without it, a pre-commit hook's GIT_DIR
// and GIT_INDEX_FILE reach these tests, and their git calls commit to the
// repo being committed to.
func TestMain(m *testing.M) {
	kanbantest.IsolateEnv()
	os.Exit(m.Run())
}
