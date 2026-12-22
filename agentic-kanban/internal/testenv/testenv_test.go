package testenv

import (
	"os"
	"testing"
)

func TestClearKanbanEnv(t *testing.T) {
	t.Setenv("KANBAN_BOARD_ID", "7")
	t.Setenv("KANBAN_SESSION_ID", "11")
	t.Setenv("KANBAN_DATA_DIR", "/tmp/elsewhere")
	t.Setenv("KANBAN_CONFIG", "/tmp/config.toml")
	t.Setenv("KANBAN_E2E_CHROMIUM", "/bin/chromium")
	ClearKanbanEnv()
	for _, k := range []string{"KANBAN_BOARD_ID", "KANBAN_SESSION_ID", "KANBAN_DATA_DIR", "KANBAN_CONFIG"} {
		if v, ok := os.LookupEnv(k); ok {
			t.Errorf("%s = %q, want it unset", k, v)
		}
	}
	if got := os.Getenv("KANBAN_E2E_CHROMIUM"); got != "/bin/chromium" {
		t.Errorf("KANBAN_E2E_CHROMIUM = %q, want it kept", got)
	}
}
