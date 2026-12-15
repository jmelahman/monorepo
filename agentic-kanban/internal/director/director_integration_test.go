package director_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/kanbantest"
)

func TestMain(m *testing.M) {
	kanbantest.IsolateEnv()
	os.Exit(m.Run())
}

// A repo-root director that is started, stopped and started again must get
// the current director skill, Projects section and all, on the resumed
// launch too, and must tell Claude Code to send it rather than replay the
// system prompt it recorded on the first launch.
func TestResumedDirectorGetsCurrentSkill(t *testing.T) {
	e := kanbantest.New(t)
	ctx := context.Background()

	// A HOME of its own: the director looks for its Claude transcript and
	// writes Claude's folder trust there.
	home := t.TempDir()
	t.Setenv("HOME", home)

	// `claude` on PATH is a script that records the argv it was started
	// with, one file per launch, and then waits to be stopped.
	bin := t.TempDir()
	argvDir := t.TempDir()
	script := "#!/bin/sh\nf=" + argvDir + "/argv-$$\nprintf '%s\\0' \"$@\" > $f.tmp && mv $f.tmp $f\nexec sleep 60\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	cols := []string{"Ready", "Doing", "Done"}
	if _, err := board.Init(e.RepoPath, board.Board{Name: "Root", Columns: cols}); err != nil {
		t.Fatal(err)
	}
	if _, err := board.Init(filepath.Join(e.RepoPath, "game"), board.Board{Name: "Game", Columns: cols}); err != nil {
		t.Fatal(err)
	}
	root := &db.Board{Name: "Root", Slug: "root", RepoPath: e.RepoPath, BaseBranch: "main"}
	if err := e.Store.CreateBoard(ctx, root); err != nil {
		t.Fatal(err)
	}
	game := &db.Board{Name: "Game", Slug: "game", RepoPath: e.RepoPath, ProjectDir: "game", BaseBranch: "main"}
	if err := e.Store.CreateBoard(ctx, game); err != nil {
		t.Fatal(err)
	}

	stateDir := filepath.Join(e.Dir, "director")
	d := director.New(director.Config{
		Store: e.Store, Sessions: e.Sessions, StateDir: stateDir, APIBase: e.Server.URL,
	})
	t.Cleanup(func() { _, _ = d.Stop(context.Background(), root.ID, false) })
	// Directors default to Antigravity; this is about Claude Code's resume.
	if _, err := d.SetAgent(ctx, root.ID, "claude"); err != nil {
		t.Fatal(err)
	}

	skill, err := os.ReadFile(filepath.Join("..", "skills", "director", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(skill), "\n## Projects") {
		t.Fatal("internal/skills/director/SKILL.md has no Projects section to look for")
	}
	_, body, _ := strings.Cut(strings.TrimPrefix(string(skill), "---\n"), "\n---\n")
	body = strings.TrimSpace(body)

	checkSkill := func(t *testing.T, argv []string) {
		t.Helper()
		i := slices.Index(argv, "--append-system-prompt")
		if i < 0 || i+1 >= len(argv) {
			t.Fatalf("no --append-system-prompt in %q", argv)
		}
		if argv[i+1] != body {
			t.Errorf("--append-system-prompt isn't the current SKILL.md body")
		}
		if !strings.Contains(argv[i+1], "## Projects") {
			t.Errorf("--append-system-prompt has no Projects section")
		}
		j := slices.Index(argv, "--system-prompt-snapshot")
		if j < 0 || j+1 >= len(argv) || argv[j+1] != "off" {
			t.Errorf("want --system-prompt-snapshot off, so a resume sends this skill instead of the recorded one; argv %q", argv[:i])
		}
	}

	// Fresh launch.
	st, err := d.Start(ctx, root.ID)
	if err != nil {
		t.Fatal(err)
	}
	argv := waitArgv(t, argvDir)
	if !slices.Contains(argv, "--session-id") {
		t.Fatalf("first launch isn't a fresh conversation: %q", argv)
	}
	checkSkill(t, argv)
	if !strings.Contains(argv[0], "game (board ") {
		t.Errorf("first prompt doesn't name the game project: %q", argv[0])
	}

	// The conversation now exists on disk, as Claude Code would leave it.
	id := st.ClaudeSessionID
	if id == "" {
		t.Fatal("no Claude session id saved")
	}
	transcript := filepath.Join(home, ".claude", "projects", "repo", id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(transcript), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(transcript, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := d.Stop(ctx, root.ID, true); err != nil {
		t.Fatal(err)
	}
	clearArgv(t, argvDir)

	// Resumed launch.
	if _, err := d.Start(ctx, root.ID); err != nil {
		t.Fatal(err)
	}
	argv = waitArgv(t, argvDir)
	if i := slices.Index(argv, "--resume"); i < 0 || i+1 >= len(argv) || argv[i+1] != id {
		t.Fatalf("second launch doesn't resume %s: %q", id, argv)
	}
	// An interactive director resumes with no prompt, so the skill is what
	// carries the Projects section.
	checkSkill(t, argv)
}

// waitArgv returns the argv of the one launch recorded in dir.
func waitArgv(t *testing.T, dir string) []string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		matches, _ := filepath.Glob(filepath.Join(dir, "argv-*[0-9]"))
		if len(matches) == 1 {
			data, err := os.ReadFile(matches[0])
			if err != nil {
				t.Fatal(err)
			}
			return strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00")
		}
		if len(matches) > 1 {
			t.Fatalf("%d launches recorded, want 1", len(matches))
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("claude was never launched")
	return nil
}

func clearArgv(t *testing.T, dir string) {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(dir, "argv-*"))
	for _, m := range matches {
		if err := os.Remove(m); err != nil {
			t.Fatal(err)
		}
	}
}
