// Package testenv keeps test processes independent of the kanban environment
// a worker session, hook or job hands down.
package testenv

import (
	"os"
	"strings"
)

// ClearKanbanEnv unsets every KANBAN_* variable the product reads. The
// browser test runner sets KANBAN_E2E_* for its own servers, so those stay.
// A test that needs any of the product variables sets it with t.Setenv after
// TestMain has run.
func ClearKanbanEnv() {
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "KANBAN_") && !strings.HasPrefix(k, "KANBAN_E2E_") {
			_ = os.Unsetenv(k)
		}
	}
}
