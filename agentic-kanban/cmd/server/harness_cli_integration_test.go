package server

import (
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/kanbantest"
)

func TestHarnessLimitCLI(t *testing.T) {
	t.Setenv("KANBAN_SESSION_ID", "")
	e := kanbantest.New(t)
	run := func(args ...string) string {
		t.Helper()
		out, err := runCLICommand(t, harnessCmd(), append(args, "--server", e.Server.URL)...)
		if err != nil {
			t.Fatal(out, err)
		}
		return out
	}
	until := time.Now().UTC().Add(time.Hour).Truncate(time.Minute)
	run("limit", "agy", "--until", until.Format("2006-01-02T15:04Z"))
	if got := run("list"); !strings.Contains(got, "agy limited until "+until.Format(time.RFC3339)) {
		t.Fatal(got)
	}
	run("clear", "agy")
	if got := run("list"); got != "" {
		t.Fatal(got)
	}
}
