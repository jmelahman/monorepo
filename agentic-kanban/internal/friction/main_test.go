package friction

import (
	"os"
	"testing"

	"github.com/jmelahman/kanban/internal/gittest"
)

// TestMain isolates git from the caller's environment and gitconfig, so any
// test that reads a repo through this package stays off the caller's checkout.
func TestMain(m *testing.M) {
	gittest.IsolateEnv()
	os.Exit(m.Run())
}
