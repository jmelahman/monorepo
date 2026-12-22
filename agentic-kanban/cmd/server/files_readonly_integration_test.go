//go:build unix

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/kanbantest"
	"github.com/jmelahman/kanban/internal/testenv"
)

// setBoardWritable makes the .board/ directories under roots writable or
// read-only, as a sandbox's lost bind leaves them.
func setBoardWritable(t *testing.T, writable bool, roots ...string) {
	t.Helper()
	for _, root := range roots {
		err := filepath.WalkDir(filepath.Join(root, board.Dir), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			mode := os.FileMode(0o444)
			switch {
			case d.IsDir() && writable:
				mode = 0o755
			case d.IsDir():
				mode = 0o555
			case writable:
				mode = 0o644
			}
			return os.Chmod(p, mode)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestFilesCLIWritesThroughServerWhenBoardIsReadOnly is the director that
// lost its bind of .board/: the CLI can't take the board's lock, so new,
// move, note and ask go through the server, for the director's own board
// (found from the working directory) and for a project board it names with
// --root. A --root naming a board the agent doesn't run still fails.
func TestFilesCLIWritesThroughServerWhenBoardIsReadOnly(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes through file modes")
	}
	env := kanbantest.New(t)
	ctx := context.Background()
	project := filepath.Join(env.RepoPath, "game")
	other := t.TempDir()
	mk := func(name, projectDir string) *db.Board {
		b := &db.Board{Name: name, Slug: name, RepoPath: env.RepoPath, ProjectDir: projectDir,
			WorktreeRoot: filepath.Join(env.Dir, "wt-"+name), BaseBranch: "main"}
		if err := env.Store.CreateBoard(ctx, b); err != nil {
			t.Fatal(err)
		}
		return b
	}
	own, proj := mk("root", ""), mk("game", "game")
	for _, root := range []string{env.RepoPath, project, other} {
		if _, err := board.Init(root, board.Board{Name: filepath.Base(root), Columns: []string{"Backlog", "Doing"}}); err != nil {
			t.Fatal(err)
		}
	}

	// The server sees the board writable; the CLI, as in the sandbox, doesn't.
	roots := []string{env.RepoPath, project, other}
	setBoardWritable(t, false, roots...)
	t.Cleanup(func() { setBoardWritable(t, true, roots...) })
	inner := env.Server.Config.Handler
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setBoardWritable(t, true, roots...)
		defer setBoardWritable(t, false, roots...)
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	t.Setenv("KANBAN_URL", "")
	t.Setenv("KANBAN_API_URL", srv.URL)
	t.Setenv("KANBAN_SESSION_ID", "")
	t.Setenv("KANBAN_BOARD_ID", strconv.FormatInt(own.ID, 10))
	t.Setenv("KANBAN_PROJECT_BOARDS", strconv.FormatInt(proj.ID, 10))
	t.Chdir(env.RepoPath)

	run := func(args ...string) (string, error) {
		cmd := filesCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append([]string{"--as", "director", "--json"}, args...))
		err := cmd.Execute()
		return out.String(), err
	}
	mustRun := func(args ...string) ticketJSON {
		t.Helper()
		out, err := run(args...)
		if err != nil {
			t.Fatalf("files %v: %v\n%s", args, err, out)
		}
		var tk ticketJSON
		if err := json.Unmarshal([]byte(out), &tk); err != nil {
			t.Fatalf("files %v printed %q: %v", args, out, err)
		}
		return tk
	}

	for _, tc := range []struct {
		name string
		root string
		pre  []string
	}{
		{"own board", env.RepoPath, nil},
		{"project board", project, []string{"--root", project}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := func(args ...string) []string { return append(append([]string(nil), tc.pre...), args...) }
			created := mustRun(at("new", "Fix the gulls", "--body", "they clip the pier")...)
			if created.Slug != "fix-the-gulls" || created.Column != "Backlog" {
				t.Fatalf("new = %+v, want fix-the-gulls in Backlog", created)
			}
			mustRun(at("new", "Pier lights")...)
			if moved := mustRun(at("move", "fix-the-gulls", "Doing")...); moved.Column != "Doing" {
				t.Fatalf("move = %+v, want Doing", moved)
			}
			mustRun(at("move", "pier-lights", "Doing", "--before", "fix-the-gulls")...)
			mustRun(at("note", "fix-the-gulls", "started on the flock")...)
			asked := mustRun(at("ask", "fix-the-gulls", "Gulls or terns?", "--option", "gulls", "--option", "terns")...)
			if asked.NeedsUser == nil || len(asked.NeedsUser.Options) != 2 {
				t.Fatalf("ask = %+v, want a question with two options", asked.NeedsUser)
			}

			s, err := board.Open(tc.root)
			if err != nil {
				t.Fatal(err)
			}
			got, err := s.Get("fix-the-gulls")
			if err != nil {
				t.Fatal(err)
			}
			if got.Column != "Doing" || got.Body != "they clip the pier" ||
				len(got.Notes) != 1 || got.Notes[0].Author != "director" ||
				got.NeedsUser == nil || got.NeedsUser.Question != "Gulls or terns?" {
				t.Fatalf("saved ticket = %+v", got)
			}
			lights, err := s.Get("pier-lights")
			if err != nil {
				t.Fatal(err)
			}
			if lights.Column != "Doing" || lights.Rank >= got.Rank {
				t.Fatalf("pier-lights = %+v, want above fix-the-gulls in Doing", lights)
			}
		})
	}

	// A board this agent doesn't run gets no server fallback.
	if out, err := run("--root", other, "new", "Stray"); err == nil {
		t.Fatalf("new on another board succeeded: %s", out)
	}
	if ts, _, err := mustOpen(t, other).List(false); err != nil || len(ts) != 0 {
		t.Fatalf("other board tickets = %v, %v; want none", ts, err)
	}
}

// An explicit --as on a server-fallback edit wins over $KANBAN_ACTOR.
func TestFilesCLIExplicitAsBeatsAmbientActorThroughServer(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes through file modes")
	}
	env := kanbantest.New(t)
	ctx := context.Background()
	b := &db.Board{Name: "As Board", Slug: "as-board", RepoPath: env.RepoPath,
		WorktreeRoot: filepath.Join(env.Dir, "wt-as"), BaseBranch: "main"}
	if err := env.Store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	if _, err := board.Init(env.RepoPath, board.Board{Name: "As Board", Columns: []string{"Untriaged", "Backlog", "Doing"}}); err != nil {
		t.Fatal(err)
	}
	setBoardWritable(t, false, env.RepoPath)
	t.Cleanup(func() { setBoardWritable(t, true, env.RepoPath) })
	inner := env.Server.Config.Handler
	srv := testenv.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setBoardWritable(t, true, env.RepoPath)
		defer setBoardWritable(t, false, env.RepoPath)
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	t.Setenv("KANBAN_URL", "")
	t.Setenv("KANBAN_API_URL", srv.URL)
	t.Setenv("KANBAN_SESSION_ID", "")
	t.Setenv("KANBAN_BOARD_ID", strconv.FormatInt(b.ID, 10))
	t.Setenv("KANBAN_ACTOR", "director")
	t.Chdir(env.RepoPath)

	cmd := filesCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--as", "user", "--json", "new", "User idea"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("files new: %v\n%s", err, out.String())
	}
	var created ticketJSON
	if err := json.Unmarshal(out.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Column != "Backlog" || created.Reporter != "user" {
		t.Fatalf("created = %+v, want Backlog reported by user despite KANBAN_ACTOR=director", created)
	}
}

func mustOpen(t *testing.T, root string) *board.Store {
	t.Helper()
	s, err := board.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
