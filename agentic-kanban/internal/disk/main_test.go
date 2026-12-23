package disk

import (
	"os"
	"testing"

	"github.com/jmelahman/kanban/internal/gittest"
)

func TestMain(m *testing.M) {
	gittest.IsolateEnv()
	os.Exit(m.Run())
}
