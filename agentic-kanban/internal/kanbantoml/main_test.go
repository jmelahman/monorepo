package kanbantoml

import (
	"os"
	"testing"

	"github.com/jmelahman/kanban/internal/testenv"
)

func TestMain(m *testing.M) {
	testenv.ClearKanbanEnv()
	os.Exit(m.Run())
}
