package server

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/director"
)

func TestBoardUpdateJobMinMemoryCLI(t *testing.T) {
	srv, _, b := newKanbanCLITestServer(t)
	if _, err := board.Init(b.RepoPath, board.Board{
		Name:    "CLI Board",
		Columns: []string{"Backlog", "Ready", "Doing", "Review", "Done"},
		Director: &board.Director{
			Mode:        board.ModeOperator,
			MaxSessions: 2,
		},
	}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(b.RepoPath, board.Dir, "board.json")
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
	raw := func(t *testing.T) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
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
	check := func(t *testing.T, want map[string]float64, args ...string) {
		t.Helper()
		out, err := run(t, append([]string{"update", b.Slug}, args...)...)
		if err != nil {
			t.Fatalf("board update %v: %v\n%s", args, err, out)
		}
		fb := read(t)
		if !maps.Equal(fb.ResourceMinMemoryGB, want) {
			t.Fatalf("resource_min_memory_gb = %v, want %v", fb.ResourceMinMemoryGB, want)
		}
		if fb.Name != "CLI Board" || fb.Director.MaxSessions != 2 || fb.Director.Mode != board.ModeOperator || len(fb.Columns) != 5 {
			t.Fatalf("other board.json keys changed: %+v", fb)
		}
	}

	t.Run("user sets, changes and removes", func(t *testing.T) {
		t.Setenv("KANBAN_ACTOR", "")
		t.Setenv("KANBAN_SESSION_ID", "")
		check(t, map[string]float64{"unreal": 12}, "--job-min-memory", "unreal=12")
		check(t, map[string]float64{"unreal": 16, "gpu": 2.5}, "--job-min-memory", "unreal=16", "--job-min-memory", "gpu=2.5")
		check(t, map[string]float64{"gpu": 2.5}, "--job-min-memory", "unreal=0")
		check(t, nil, "--job-min-memory", "gpu=0")
		if strings.Contains(raw(t), "resource_min_memory_gb") {
			t.Fatalf("empty key left in board.json:\n%s", raw(t))
		}
	})

	t.Run("director may", func(t *testing.T) {
		t.Setenv("KANBAN_ACTOR", director.Actor)
		t.Setenv("KANBAN_SESSION_ID", "")
		check(t, map[string]float64{"unreal": 12}, "--job-min-memory", "unreal=12")
	})

	before := raw(t)
	for _, tc := range []struct {
		name string
		arg  string
		want string
	}{
		{"negative", "unreal=-1", "must be >= 0"},
		{"not a number", "unreal=lots", "not a number"},
		{"NaN", "unreal=NaN", "must be >= 0"},
		{"infinite", "unreal=+Inf", "must be >= 0"},
		{"no resource", "=4", "empty resource name"},
		{"no amount", "unreal", "RESOURCE=GB"},
	} {
		t.Run("bad value: "+tc.name, func(t *testing.T) {
			out, err := run(t, "update", b.Slug, "--job-min-memory", "gpu=1", "--job-min-memory", tc.arg)
			if err == nil || !strings.Contains(out+err.Error(), tc.want) {
				t.Fatalf("err = %v, out = %q, want %q", err, out, tc.want)
			}
			if got := raw(t); got != before {
				t.Fatalf("refused update changed board.json:\n%s", got)
			}
		})
	}

	// Each refusal is of the whole command: nothing in it is applied.
	for _, tc := range []struct {
		name  string
		actor string
		sid   string
		args  []string
		want  string
	}{
		{"worker", "", "7", []string{"--job-min-memory", "unreal=0"}, "worker sessions may not"},
		{"worker claiming the director's name", director.Actor, "7", []string{"--job-min-memory", "unreal=0"}, "worker sessions may not"},
		{"staff agent", "scout", "", []string{"--job-min-memory", "unreal=0"}, "only the user may"},
		{"director max sessions", director.Actor, "", []string{"--max-sessions", "9"}, "--max-sessions 9"},
		{"director harness limit", director.Actor, "", []string{"--harness-limit", "claude=9"}, "--harness-limit claude=9"},
		{"director mixed with max sessions", director.Actor, "", []string{"--job-min-memory", "unreal=4", "--max-sessions", "9", "--name", "Renamed"}, "changing worker limits is the user's decision"},
		{"director mixed with harness limit", director.Actor, "", []string{"--job-min-memory", "unreal=4", "--harness-limit", "claude=9"}, "changing worker limits is the user's decision"},
		{"worker mixed", "", "7", []string{"--job-min-memory", "unreal=4", "--max-sessions", "9"}, "changing worker limits is the user's decision"},
	} {
		t.Run(tc.name+" refused", func(t *testing.T) {
			t.Setenv("KANBAN_ACTOR", tc.actor)
			t.Setenv("KANBAN_SESSION_ID", tc.sid)
			out, err := run(t, append([]string{"update", b.Slug}, tc.args...)...)
			if err == nil || !strings.Contains(out+err.Error(), tc.want) {
				t.Fatalf("err = %v, out = %q, want %q", err, out, tc.want)
			}
			if got := raw(t); got != before {
				t.Fatalf("refused update changed board.json:\n%s", got)
			}
			t.Setenv("KANBAN_ACTOR", "")
			t.Setenv("KANBAN_SESSION_ID", "")
			if out, err := run(t, "list"); err != nil || strings.Contains(out, "Renamed") {
				t.Fatalf("board list: %v\n%s", err, out)
			}
		})
	}
}
