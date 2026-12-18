package director_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
	"github.com/jmelahman/kanban/internal/kanbantest"
	"github.com/jmelahman/kanban/internal/session"
)

type launch struct {
	pid  string
	argv []string
}

func readLaunch(t *testing.T, path string) launch {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Base(path)
	return launch{
		pid:  strings.TrimPrefix(base, "argv-"),
		argv: strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00"),
	}
}

func waitLaunches(t *testing.T, dir string, want int) []launch {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		matches, _ := filepath.Glob(filepath.Join(dir, "argv-*[0-9]"))
		if len(matches) == want {
			out := make([]launch, 0, len(matches))
			for _, m := range matches {
				out = append(out, readLaunch(t, m))
			}
			return out
		}
		if len(matches) > want {
			t.Fatalf("%d launches recorded, want %d", len(matches), want)
		}
		time.Sleep(20 * time.Millisecond)
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "argv-*[0-9]"))
	t.Fatalf("timed out waiting for %d agent launches; found %d %v", want, len(matches), matches)
	return nil
}

func launchByArg(launches []launch, want, value string) (launch, bool) {
	for _, l := range launches {
		for i := range len(l.argv) - 1 {
			if l.argv[i] == want && l.argv[i+1] == value {
				return l, true
			}
		}
	}
	return launch{}, false
}

func launchContaining(launches []launch, substr string) (launch, bool) {
	for _, l := range launches {
		for _, arg := range l.argv {
			if strings.Contains(arg, substr) {
				return l, true
			}
		}
	}
	return launch{}, false
}

func clearDirEntries(t *testing.T, dir, pattern string) {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(dir, pattern))
	for _, m := range matches {
		if err := os.Remove(m); err != nil {
			t.Fatal(err)
		}
	}
}

func waitReceived(t *testing.T, path, want string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(data), want) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	data, _ := os.ReadFile(path)
	t.Fatalf("staff never received %q; file %q holds %q", want, path, data)
}

// A board configured with staff starts each staff agent beside the director,
// sends a message into the named staff agent's PTY, and after a server
// restart resumes the staff conversation from the per-board state file.
func TestStaffStartSendAndRestore(t *testing.T) {
	e := kanbantest.New(t)
	ctx := context.Background()

	home := t.TempDir()
	t.Setenv("HOME", home)
	bin := t.TempDir()
	argvDir := t.TempDir()
	recvDir := t.TempDir()
	script := `#!/bin/sh
f="` + argvDir + `/argv-$$"
printf '%s\0' "$@" > "$f.tmp" && mv "$f.tmp" "$f"
echo "actor=$KANBAN_ACTOR"
IFS= read -r line
printf '%s' "$line" > "` + recvDir + `/recv-$$"
exec sleep 60
`
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	root := e.RepoPath
	if err := os.MkdirAll(filepath.Join(root, ".board"), 0o755); err != nil {
		t.Fatal(err)
	}
	const scoutBrief = "# Scout\nResearch tickets against the repo and reply with a precise brief."
	const sreBrief = "# SRE\nWatch errors and report patterns."
	for name, body := range map[string]string{"scout": scoutBrief, "sre": sreBrief} {
		if err := os.WriteFile(filepath.Join(root, ".board", name+".md"), []byte(body+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files, err := board.Init(root, board.Board{
		Name:    "Root",
		Columns: []string{"Ready", "Doing", "Done"},
		Director: &board.Director{Staff: []board.StaffAgent{
			{Name: "scout", Harness: "claude", BriefFile: ".board/scout.md"},
			{Name: "sre", Harness: "claude", BriefFile: ".board/sre.md"},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	b := &db.Board{Name: "Root", Slug: "root", RepoPath: root, BaseBranch: "main"}
	if err := e.Store.CreateBoard(ctx, b); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(e.Dir, "director")
	cfg := director.Config{Store: e.Store, Sessions: e.Sessions, StateDir: stateDir, APIBase: e.Server.URL}
	d := director.New(cfg)
	t.Cleanup(func() { _, _ = d.Stop(context.Background(), b.ID, false) })
	if _, err := d.SetAgent(ctx, b.ID, "claude"); err != nil {
		t.Fatal(err)
	}

	if _, err := d.Start(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	launches := waitLaunches(t, argvDir, 3)

	scout, ok := launchContaining(launches, "You are this board's scout staff agent. Read .board/scout.md")
	if !ok {
		t.Fatalf("scout launch not found among %d launches", len(launches))
	}
	if _, ok := launchContaining(launches, "You are this board's sre staff agent. Read .board/sre.md"); !ok {
		t.Fatal("sre launch not found")
	}
	if _, ok := launchContaining(launches, "You are this board's director."); !ok {
		t.Fatal("director launch not found")
	}
	if i := slices.Index(scout.argv, "--append-system-prompt"); i < 0 || i+1 >= len(scout.argv) || scout.argv[i+1] != scoutBrief {
		t.Fatalf("scout --append-system-prompt missing its brief: %q", scout.argv)
	}
	scoutID := ""
	if i := slices.Index(scout.argv, "--session-id"); i >= 0 && i+1 < len(scout.argv) {
		scoutID = scout.argv[i+1]
	}
	if scoutID == "" {
		t.Fatalf("scout fresh launch has no --session-id: %q", scout.argv)
	}

	if err := d.SendStaff(ctx, b.ID, "scout", "scope fix-bug"); err != nil {
		t.Fatalf("SendStaff: %v", err)
	}
	waitReceived(t, filepath.Join(recvDir, "recv-"+scout.pid), "scope fix-bug")
	if err := d.SendStaff(ctx, b.ID, "nobody", "hello"); !errors.Is(err, director.ErrStaffNotFound) {
		t.Fatalf("SendStaff unknown = %v, want ErrStaffNotFound", err)
	}

	// The scout's conversation now exists on disk, as Claude Code would leave it.
	transcript := filepath.Join(home, ".claude", "projects", "repo", scoutID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(transcript), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(transcript, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Save the running state as the server would leave it on a crash, then
	// stop the processes cleanly so the restored Director can launch them.
	stateFile := filepath.Join(stateDir, fmt.Sprintf("%d.json", b.ID))
	runningState, err := os.ReadFile(stateFile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Stop(ctx, b.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stateFile, runningState, 0o600); err != nil {
		t.Fatal(err)
	}
	clearDirEntries(t, argvDir, "argv-*")
	clearDirEntries(t, recvDir, "recv-*")

	// A fresh Director over the same state dir restores the board, resuming
	// the scout's conversation by id.
	d2 := director.New(cfg)
	t.Cleanup(func() { _, _ = d2.Stop(context.Background(), b.ID, false) })
	d2.Restore(ctx)
	launches = waitLaunches(t, argvDir, 3)
	resumed, ok := launchByArg(launches, "--resume", scoutID)
	if !ok {
		t.Fatalf("scout was not resumed with %s after restore", scoutID)
	}
	if i := slices.Index(resumed.argv, "--append-system-prompt"); i < 0 || i+1 >= len(resumed.argv) || resumed.argv[i+1] != scoutBrief {
		t.Fatalf("resumed scout --append-system-prompt missing its brief: %q", resumed.argv)
	}
	sre, ok := launchContaining(launches, "You are this board's sre staff agent. Read .board/sre.md")
	if !ok {
		t.Fatal("sre was not started again after restore")
	}

	edit := func(fn func(*board.Director)) {
		t.Helper()
		if _, err := files.UpdateDirector(fn); err != nil {
			t.Fatal(err)
		}
	}
	edit(func(cfg *board.Director) { slices.Reverse(cfg.Staff) })
	if err := d2.SendStaff(ctx, b.ID, "scout", "scope second"); err != nil {
		t.Fatalf("SendStaff after restore: %v", err)
	}
	waitReceived(t, filepath.Join(recvDir, "recv-"+resumed.pid), "scope second")

	if err := d2.SendStaff(ctx, b.ID, "sre", "check errors"); err != nil {
		t.Fatal(err)
	}
	waitReceived(t, filepath.Join(recvDir, "recv-"+sre.pid), "check errors")
	for _, name := range []string{"scout", "sre"} {
		screen, _, _, err := d2.ScreenStaff(ctx, b.ID, name)
		if err != nil || !strings.Contains(string(screen), "actor="+name) {
			t.Fatalf("%s screen %q: %v", name, screen, err)
		}
	}
	edit(func(cfg *board.Director) { cfg.Staff = cfg.Staff[1:] })
	if err := d2.SendStaff(ctx, b.ID, "sre", "removed"); !errors.Is(err, director.ErrStaffNotFound) {
		t.Fatalf("removed SRE: %v", err)
	}
	edit(func(cfg *board.Director) {
		cfg.Staff = append(cfg.Staff, board.StaffAgent{Name: "ops", Harness: "claude", BriefFile: ".board/sre.md"})
	})
	if _, _, _, err := d2.ScreenStaff(ctx, b.ID, "ops"); !errors.Is(err, session.ErrAgentNotRunning) {
		t.Fatalf("unstarted replacement screen: %v", err)
	}
	if err := d2.SendStaff(ctx, b.ID, "ops", "too early"); err == nil {
		t.Fatal("unstarted replacement accepted message")
	}
	if _, err := d2.Start(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	ops, ok := launchContaining(waitLaunches(t, argvDir, 4), "this board's ops staff agent")
	if !ok {
		t.Fatal("replacement never started")
	}
	waitStopped(t, sre)
	if err := d2.SendStaff(ctx, b.ID, "ops", "new role"); err != nil {
		t.Fatal(err)
	}
	waitReceived(t, filepath.Join(recvDir, "recv-"+ops.pid), "new role")
	edit(func(cfg *board.Director) { cfg.Staff = nil })
	if _, err := d2.Stop(ctx, b.ID, false); err != nil {
		t.Fatal(err)
	}
	waitStopped(t, resumed)
	waitStopped(t, ops)
}

func waitStopped(t *testing.T, l launch) {
	t.Helper()
	pid, err := strconv.Atoi(l.pid)
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("staff process %d survived shutdown", pid)
}
