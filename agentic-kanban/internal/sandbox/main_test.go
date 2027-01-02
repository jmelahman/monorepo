package sandbox

import (
	"os"
	"testing"

	"github.com/jmelahman/kanban/internal/gittest"
)

// Isolate the temp git repos these tests create from a caller's git
// environment and gitconfig, such as the variables a pre-commit hook hands
// down.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == dialArg {
		os.Exit(dialSockets(os.Args[2:]))
	}
	gittest.IsolateEnv()
	os.Exit(m.Run())
}
