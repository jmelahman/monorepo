package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/check"
	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/kanbantest"
)

func TestRunTicketCheckCLI(t *testing.T) {
	env := kanbantest.New(t)
	runGit := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit(env.RepoPath, "branch", "-M", "master")
	b := &db.Board{
		Name:         "CheckCLI",
		Slug:         "checkcli",
		RepoPath:     env.RepoPath,
		WorktreeRoot: filepath.Join(env.Dir, "worktrees"),
		BaseBranch:   "master",
	}
	if err := env.Store.CreateBoard(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	cols, err := env.Store.ListColumns(context.Background(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	tk := &db.Ticket{BoardID: b.ID, ColumnID: cols[0].ID, Title: "Fix CLI", Slug: "fix-cli"}
	if err := env.Store.CreateTicket(context.Background(), tk); err != nil {
		t.Fatal(err)
	}
	// Seed a ticket branch with one commit.
	runGit(env.RepoPath, "checkout", "-q", "-b", "kanban/checkcli/fix-cli")
	if err := os.WriteFile(filepath.Join(env.RepoPath, "hello.txt"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(env.RepoPath, "add", "hello.txt")
	runGit(env.RepoPath, "commit", "-q", "-m", "add hello")
	runGit(env.RepoPath, "checkout", "-q", "master")

	store, err := board.Init(env.RepoPath, board.Board{
		Name:     "CheckCLI",
		Columns:  []string{"Doing"},
		Director: &board.Director{Check: board.CheckCommands{"test -f hello.txt"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	c := client.New(env.Server.URL, nil)
	var out bytes.Buffer
	if err := runTicketCheck(context.Background(), c, &out, b.ID, "fix-cli", client.CheckTicketArgs{}, false); err != nil {
		t.Fatalf("runTicketCheck pass: %v\nout:\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "check PASS (0)") || !strings.Contains(out.String(), "log: ") {
		t.Fatalf("pass output = %q", out.String())
	}

	// Switch check command to fail with a pytest name and verify exit code and --json.
	if _, err := store.UpdateDirector(func(d *board.Director) {
		d.Check = board.CheckCommands{`printf 'FAILED tests/test_cli.py::test_boom - assert False\n'; exit 2`}
	}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	err = runTicketCheck(context.Background(), c, &out, b.ID, "fix-cli", client.CheckTicketArgs{}, true)
	var coded interface{ ExitCode() int }
	if !errors.As(err, &coded) || coded.ExitCode() != 2 {
		t.Fatalf("fail err = %v, want exit code 2\nout:\n%s", err, out.String())
	}
	var summary check.Summary
	if jerr := json.Unmarshal(out.Bytes(), &summary); jerr != nil {
		t.Fatalf("decode json: %v\n%s", jerr, out.String())
	}
	if summary.Status != "fail" || summary.ExitCode != 2 || summary.LogPath == "" ||
		len(summary.Commands) != 1 || len(summary.Commands[0].Tests) != 1 ||
		summary.Commands[0].Tests[0].Name != "tests/test_cli.py::test_boom" {
		t.Fatalf("summary = %+v", summary)
	}
}
