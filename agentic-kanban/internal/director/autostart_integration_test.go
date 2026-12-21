package director_test

import (
	"context"
	"fmt"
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

// After a restart, Autostart resumes the director that was on with its
// conversation and the resume prompt passed to the director itself. It leaves
// alone a board that opts out, one stopped by hand, and operator and
// interactive boards whose director never ran: nothing new is spawned. A
// second Autostart starts nothing, so no director runs twice.
func TestAutostartResumesOnlyRunningDirectors(t *testing.T) {
	e := kanbantest.New(t)
	ctx := context.Background()
	home, bin := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	// Each launch records its argv under the board directory's name, in the
	// directory named by argvdir when it starts, so a launch from before the
	// restart that writes late can't be taken for one after it.
	pointer := filepath.Join(bin, "argvdir")
	setArgvDir := func() string {
		dir := t.TempDir()
		if err := os.WriteFile(pointer, []byte(dir), 0o600); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	setArgvDir()
	script := "#!/bin/sh\nf=$(cat " + pointer + ")/$(basename \"$PWD\")-$$\nprintf '%s\\0' \"$@\" > $f.tmp && mv $f.tmp $f\nexec sleep 60\n"
	for _, name := range []string{"claude", "agy"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	off := false
	cols := []string{"Ready", "Doing", "Done"}
	ids := map[string]int64{}
	for _, c := range []struct {
		name string
		dir  board.Director
	}{
		{"resumed", board.Director{Mode: board.ModeOperator}},
		{"optout", board.Director{Mode: board.ModeOperator, Autostart: &off}},
		{"stopped", board.Director{Mode: board.ModeOperator}},
		{"fresh", board.Director{Mode: board.ModeOperator}},
		{"interactive", board.Director{Mode: board.ModeInteractive}},
	} {
		root := filepath.Join(e.RepoPath, c.name)
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
		dir := c.dir
		if _, err := board.Init(root, board.Board{Name: c.name, Columns: cols, Director: &dir}); err != nil {
			t.Fatal(err)
		}
		b := &db.Board{Name: c.name, Slug: c.name, RepoPath: e.RepoPath, ProjectDir: c.name, BaseBranch: "main"}
		if err := e.Store.CreateBoard(ctx, b); err != nil {
			t.Fatal(err)
		}
		ids[c.name] = b.ID
	}

	cfg := director.Config{
		Store: e.Store, Sessions: e.Sessions, StateDir: filepath.Join(e.Dir, "director"), APIBase: e.Server.URL,
		ServerVersion: func() director.ServerVersion {
			return director.ServerVersion{
				Version: "v1", Commit: "0123456789abcdef", Short: "01234567",
				PreviousCommit: "fedcba9876543210", PreviousShort: "fedcba98", HasPrev: true,
			}
		},
	}
	d := director.New(cfg)
	for _, name := range []string{"resumed", "optout", "stopped"} {
		if _, err := d.SetAgent(ctx, ids[name], "claude"); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Start(ctx, ids[name]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.Stop(ctx, ids["stopped"]); err != nil {
		t.Fatal(err)
	}
	st, err := d.Status(ctx, ids["resumed"])
	if err != nil || st.ClaudeSessionID == "" {
		t.Fatalf("resumed director status = %+v, %v", st, err)
	}
	conv := st.ClaudeSessionID
	transcript := filepath.Join(home, ".claude", "projects", "repo", conv+".jsonl")
	if err := os.MkdirAll(filepath.Dir(transcript), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(transcript, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// The server goes down: its directors' agents die with it, but their
	// saved state stays.
	for _, id := range ids {
		e.Sessions.StopAgent(ctx, -id)
	}
	waitNotRunning(t, d, ids)
	argvDir := setArgvDir()

	d2 := director.New(cfg)
	t.Cleanup(func() {
		for _, id := range ids {
			_, _ = d2.Stop(context.Background(), id)
		}
	})
	started := d2.Autostart(ctx)
	want := []int64{ids["resumed"]}
	if !slices.Equal(started, want) {
		t.Fatalf("Autostart started boards %v, want %v (ids %v)", started, want, ids)
	}
	for name, id := range ids {
		st, err := d2.Status(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if running := slices.Contains(want, id); st.Running != running {
			t.Errorf("board %s running = %v, want %v", name, st.Running, running)
		}
	}

	argv := waitBoardArgv(t, argvDir, "resumed")
	if i := slices.Index(argv, "--resume"); i < 0 || i+1 >= len(argv) || argv[i+1] != conv {
		t.Fatalf("resumed director doesn't resume conversation %s: %q", conv, argv)
	}
	foundPrompt := false
	for _, arg := range argv {
		if strings.HasPrefix(arg, "The kanban server restarted; carry on.") {
			foundPrompt = true
			if n := strings.Count(arg, "resumed server:"); n != 1 {
				t.Fatalf("resume prompt has %d resumed-state summaries, want exactly 1: %q", n, arg)
			}
			for _, want := range []string{
				"resumed server: commit 01234567 (prev fedcba98)",
				"harness limits: none",
				fmt.Sprintf("board %d resumed", ids["resumed"]),
				"slots: 0/2 used, 2 free",
				"top queued: none (0 queued)",
			} {
				if !strings.Contains(arg, want) {
					t.Errorf("resume prompt missing %q:\n%s", want, arg)
				}
			}
		}
	}
	if !foundPrompt {
		t.Fatalf("resumed director wasn't given the resume prompt: %q", argv)
	}

	// Idempotent: everything that should run already does.
	if again := d2.Autostart(ctx); len(again) != 0 {
		t.Fatalf("second Autostart started %v, want nothing", again)
	}
	time.Sleep(100 * time.Millisecond)
	matches, _ := filepath.Glob(filepath.Join(argvDir, "*-*[0-9]"))
	if len(matches) != 1 {
		t.Fatalf("launches after two Autostarts = %v, want only the resumed director's", matches)
	}
}

func waitNotRunning(t *testing.T, d *director.Director, ids map[string]int64) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for name, id := range ids {
		for {
			st, err := d.Status(context.Background(), id)
			if err == nil && !st.Running {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("board %s's director still running", name)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}

// waitBoardArgv returns the argv of the one launch recorded for the board
// directory name.
func waitBoardArgv(t *testing.T, dir, name string) []string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		matches, _ := filepath.Glob(filepath.Join(dir, name+"-*[0-9]"))
		if len(matches) == 1 {
			data, err := os.ReadFile(matches[0])
			if err != nil {
				t.Fatal(err)
			}
			return strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00")
		}
		if len(matches) > 1 {
			t.Fatalf("%d launches recorded for %s, want 1", len(matches), name)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s's director was never launched", name)
	return nil
}
