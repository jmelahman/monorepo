package sandbox

import (
	"os"
	"testing"

	"github.com/jmelahman/kanban/internal/gittest"
)

// Isolate the temp git repos these tests create from a caller's git
// environment and gitconfig, such as the variables a pre-commit hook hands
// down. See REGRESSIONS.md: "Tests inherit the caller's git environment and
// gitconfig".
func TestMain(m *testing.M) {
	gittest.IsolateEnv()
	os.Exit(m.Run())
}
