package kanbantest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// RecordAgentArgv puts a test agent in the pinned-agents dir (and on PATH for
// packages without one) and returns the directory where it records each
// launch's NUL-separated arguments. The script answers `usage --json` with no
// plan, so the server's quota sampling runs the fake instead of a host CLI.
// See REGRESSIONS.md: "Host usage limits change dispatch and notices".
func RecordAgentArgv(t *testing.T, harnessID string) string {
	t.Helper()
	bin, args := t.TempDir(), t.TempDir()
	dir := "'" + strings.ReplaceAll(args, "'", "'\"'\"'") + "'"
	script := "#!/bin/sh\nif [ \"$1\" = usage ] && [ \"$2\" = --json ]; then printf '%s' '{\"status\":\"SUCCESS\",\"command\":{\"name\":\"usage\",\"data\":{\"groups\":[]}}}'; exit 0; fi\nf=" + dir + "/argv-$$\nprintf '%s\\0' \"$@\" > \"$f.tmp\" && mv \"$f.tmp\" \"$f\"\nexec sleep 60\n"
	if err := os.WriteFile(filepath.Join(bin, harnessID), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KANBAN_AGENTS_BIN", bin)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return args
}
