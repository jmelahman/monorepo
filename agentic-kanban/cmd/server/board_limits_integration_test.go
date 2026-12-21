package server

import (
	"bytes"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/director"
)

func TestBoardUpdateWorkerLimitsCLI(t *testing.T) {
	srv, _, b := newKanbanCLITestServer(t)
	if _, err := board.Init(b.RepoPath, board.Board{
		Name:    "CLI Board",
		Columns: []string{"Backlog", "Ready", "Doing", "Review", "Done"},
		Lanes:   []string{"Core"},
		Director: &board.Director{
			Mode:          board.ModeOperator,
			MaxSessions:   2,
			HarnessLimits: map[string]int{"agy": 2},
			AllowedTools:  []string{"Bash(make:*)"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	run := func(t *testing.T, args ...string) (string, error) {
		t.Helper()
		cmd := boardCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append(args, "--server", srv.URL))
		err := cmd.ExecuteContext(t.Context())
		return out.String(), err
	}
	read := func(t *testing.T) board.Board {
		t.Helper()
		fs, err := board.Open(b.RepoPath)
		if err != nil {
			t.Fatal(err)
		}
		fb, err := fs.Board()
		if err != nil {
			t.Fatal(err)
		}
		return fb
	}

	// Set max_sessions and add a harness cap; other keys stay.
	out, err := run(t, "update", b.Slug, "--max-sessions", "6", "--harness-limit", "claude=2")
	if err != nil {
		t.Fatalf("board update: %v\n%s", err, out)
	}
	fb := read(t)
	if fb.Director.MaxSessions != 6 || !maps.Equal(fb.Director.HarnessLimits, map[string]int{"agy": 2, "claude": 2}) ||
		fb.Director.Mode != board.ModeOperator || !slices.Equal(fb.Director.AllowedTools, []string{"Bash(make:*)"}) {
		t.Fatalf("board.json director after set = %+v", fb.Director)
	}
	if fb.Name != "CLI Board" || !slices.Equal(fb.Lanes, []string{"Core"}) ||
		!slices.Equal(fb.Columns, []string{"Backlog", "Ready", "Doing", "Review", "Done"}) {
		t.Fatalf("board.json keys not preserved: %+v", fb)
	}

	// Change both, and add another harness in one call.
	out, err = run(t, "update", b.Slug, "--max-sessions", "4", "--harness-limit", "claude=1", "--harness-limit", "opencode=3")
	if err != nil {
		t.Fatalf("board update change: %v\n%s", err, out)
	}
	wantCaps := map[string]int{"agy": 2, "claude": 1, "opencode": 3}
	if fb = read(t); fb.Director.MaxSessions != 4 || !maps.Equal(fb.Director.HarnessLimits, wantCaps) {
		t.Fatalf("board.json director after change = %+v", fb.Director)
	}

	// Bad harness name and negative values are refused without writing.
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"bad harness", []string{"update", b.Slug, "--harness-limit", "nope=2"}, "unknown harness"},
		{"negative harness limit", []string{"update", b.Slug, "--harness-limit", "claude=-1"}, "at least 0"},
		{"negative max sessions", []string{"update", b.Slug, "--max-sessions=-1"}, "at least 1"},
		{"malformed harness limit", []string{"update", b.Slug, "--harness-limit", "claude"}, "HARNESS=N"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := run(t, tc.args...)
			if err == nil || !strings.Contains(out+err.Error(), tc.want) {
				t.Fatalf("err = %v, out = %q, want %q", err, out, tc.want)
			}
			if fb := read(t); fb.Director.MaxSessions != 4 || !maps.Equal(fb.Director.HarnessLimits, wantCaps) {
				t.Fatalf("refused update changed board.json: %+v", fb.Director)
			}
		})
	}

	// A worker session and the director are refused with the command for the user.
	for _, tc := range []struct {
		name string
		env  map[string]string
	}{
		{"worker", map[string]string{"KANBAN_SESSION_ID": "7", "KANBAN_ACTOR": ""}},
		{"director", map[string]string{"KANBAN_ACTOR": director.Actor, "KANBAN_SESSION_ID": ""}},
	} {
		t.Run(tc.name+" refused", func(t *testing.T) {
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			out, err := run(t, "update", b.Slug, "--max-sessions", "9")
			if err == nil || !strings.Contains(out+err.Error(), "kanban board update") || !strings.Contains(out+err.Error(), "--max-sessions 9") {
				t.Fatalf("err = %v, out = %q, want refusal naming the user command", err, out)
			}
			if fb := read(t); fb.Director.MaxSessions != 4 || !maps.Equal(fb.Director.HarnessLimits, wantCaps) {
				t.Fatalf("refused update changed board.json: %+v", fb.Director)
			}
		})
	}
}
