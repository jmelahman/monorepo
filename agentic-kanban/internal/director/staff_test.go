package director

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
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/session"
)

func TestStaffPTYIDsHaveOwnNamespace(t *testing.T) {
	if got := ptyID(1); got != -1 {
		t.Fatalf("director ptyID(1) = %d, want -1", got)
	}
	seen := map[int64]string{}
	for _, boardID := range []int64{1, 2, 42} {
		dir := ptyID(boardID)
		seen[dir] = "director"
		for i := range 3 {
			got := staffPTYID(boardID, i)
			if got >= 0 {
				t.Fatalf("staffPTYID(%d, %d) = %d, want negative", boardID, i, got)
			}
			if prev, ok := seen[got]; ok {
				t.Fatalf("staffPTYID(%d, %d) = %d collides with %s", boardID, i, got, prev)
			}
			seen[got] = "staff"
		}
	}
}

func TestStaffCommandPlan(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".board"), 0o755); err != nil {
		t.Fatal(err)
	}
	const brief = "# Scout\nResearch the ticket against the repo."
	if err := os.WriteFile(filepath.Join(root, ".board", "scout.md"), []byte(brief+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	staff := board.StaffAgent{Name: "scout", Harness: "claude", BriefFile: ".board/scout.md"}
	fb := &board.Board{
		Version:  board.Version,
		Name:     "Test",
		Columns:  []string{"Backlog"},
		Director: &board.Director{Staff: []board.StaffAgent{staff}, AutocompactTokens: 150000},
	}
	d := New(Config{})

	t.Run("claude fresh", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		ss := StaffState{}
		argv, err := d.staffCommand(harness.Get("claude"), staff, &ss, fb, root, "", nil)
		if err != nil {
			t.Fatalf("staffCommand: %v", err)
		}
		if !slices.Contains(argv, "--session-id") || ss.ClaudeSessionID == "" {
			t.Fatalf("fresh claude launch missing session id: %v (state %+v)", argv, ss)
		}
		if got, ok := flagValue(argv, "--append-system-prompt"); !ok || got != brief {
			t.Errorf("--append-system-prompt = (%q, %v), want brief %q", got, ok, brief)
		}
		if got, ok := flagValue(argv, "--autocompact"); !ok || got != "150000" {
			t.Errorf("--autocompact = (%q, %v), want 150000 in %v", got, ok, argv)
		}
		if !slices.ContainsFunc(argv, func(a string) bool {
			return strings.Contains(a, "You are this board's scout staff agent")
		}) {
			t.Errorf("missing staff start prompt in %v", argv)
		}
	})

	t.Run("claude resumes", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		const id = "11111111-1111-4111-8111-111111111111"
		path := filepath.Join(home, ".claude", "projects", "test", id+".jsonl")
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		ss := StaffState{ClaudeSessionID: id}
		argv, err := d.staffCommand(harness.Get("claude"), staff, &ss, fb, root, "", nil)
		if err != nil {
			t.Fatalf("staffCommand: %v", err)
		}
		if got, ok := flagValue(argv, "--resume"); !ok || got != id {
			t.Errorf("--resume = (%q, %v), want %q in %v", got, ok, id, argv)
		}
		if slices.Contains(argv, "You are this board's scout staff agent") {
			t.Errorf("interactive resume should not pass a prompt: %v", argv)
		}
	})

	t.Run("opencode fresh uses brief as prompt", func(t *testing.T) {
		ss := StaffState{}
		argv, err := d.staffCommand(harness.Get("opencode"), board.StaffAgent{Name: "scout", Harness: "opencode", BriefFile: ".board/scout.md"}, &ss, fb, root, "", nil)
		if err != nil {
			t.Fatalf("staffCommand: %v", err)
		}
		if id, ok := flagValue(argv, "--session"); !ok || !strings.HasPrefix(id, "ses_") || ss.OpencodeSessionID != id {
			t.Errorf("--session = (%q, %v), state %q; argv %v", id, ok, ss.OpencodeSessionID, argv)
		}
		prompt, ok := flagValue(argv, "--prompt")
		if !ok || !strings.Contains(prompt, brief) || !strings.Contains(prompt, "scout staff agent") {
			t.Errorf("--prompt = (%q, %v), want brief and start prompt", prompt, ok)
		}
	})

	t.Run("agy fresh uses brief as prompt", func(t *testing.T) {
		ss := StaffState{}
		argv, err := d.staffCommand(harness.Get("agy"), board.StaffAgent{Name: "scout", Harness: "agy", BriefFile: ".board/scout.md"}, &ss, fb, root, "", nil)
		if err != nil {
			t.Fatalf("staffCommand: %v", err)
		}
		if !slices.Contains(argv, "--dangerously-skip-permissions") {
			t.Errorf("agy staff missing skip permissions: %v", argv)
		}
		initial, ok := flagValue(argv, "-i")
		if !ok || !strings.Contains(initial, brief) || !strings.Contains(initial, "scout staff agent") {
			t.Errorf("-i = (%q, %v), want brief and start prompt", initial, ok)
		}
	})
}

func TestStaffCommandRejectsSymlinkedBrief(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".board"), 0o755); err != nil {
		t.Fatal(err)
	}
	const secret = "SECRET OUTSIDE BRIEF"
	outside := filepath.Join(t.TempDir(), "secret.md")
	if err := os.WriteFile(outside, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, ".board", "x.md")); err != nil {
		t.Fatal(err)
	}
	staff := board.StaffAgent{Name: "scout", Harness: "claude", BriefFile: ".board/x.md"}
	fb := &board.Board{
		Version:  board.Version,
		Name:     "Test",
		Columns:  []string{"Backlog"},
		Director: &board.Director{Staff: []board.StaffAgent{staff}},
	}
	d := New(Config{})
	argv, err := d.staffCommand(harness.Get("claude"), staff, &StaffState{}, fb, root, "", nil)
	if err == nil {
		t.Fatal("staffCommand accepted a symlinked brief_file")
	}
	if slices.ContainsFunc(argv, func(arg string) bool { return strings.Contains(arg, secret) }) {
		t.Fatalf("staff argv contains outside brief content: %q", argv)
	}
	if len(argv) != 0 {
		t.Fatalf("failed staffCommand returned argv %q, want none", argv)
	}
}

func TestNotifyWorkerCanTargetStaffByName(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".board"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".board", "scout.md"), []byte("# Scout\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := board.Init(root, board.Board{
		Version:  board.Version,
		Name:     "Staff",
		Columns:  []string{"Ready", "Done"},
		Director: &board.Director{Mode: board.ModeOperator, Staff: []board.StaffAgent{{Name: "scout", Harness: "claude", BriefFile: ".board/scout.md"}}},
	}); err != nil {
		t.Fatalf("board.Init: %v", err)
	}
	b := &db.Board{Name: "Staff", Slug: "staff", RepoPath: root, BaseBranch: "main"}
	if err := store.CreateBoard(context.Background(), b); err != nil {
		t.Fatalf("CreateBoard: %v", err)
	}
	pty := newFakePTY()
	staffPTY := staffPTYID(b.ID, 7) // The launch ID is independent of list position.
	pty.mu.Lock()
	pty.acts[staffPTY] = session.AgentActivity{Running: true, HasOutput: true, LastOutput: time.Now().Add(-time.Second)}
	pty.mu.Unlock()
	d := New(Config{Store: store, AgentIO: pty, StateDir: t.TempDir()})
	d.staff[staffKey{b.ID, "scout"}] = staffRun{pty: staffPTY}
	d.notices.quietWindow = 10 * time.Millisecond
	d.notices.inputQuietWindow = 10 * time.Millisecond
	d.notices.pollInterval = 5 * time.Millisecond

	if !d.NotifyWorker(context.Background(), b.ID, WorkerNotice{SessionID: 8, Slug: "scope-me", State: "finished", Staff: "scout"}) {
		t.Fatal("expected staff notice to be queued")
	}
	select {
	case got := <-pty.ch:
		if got != "[kanban] session 8 (scope-me) finished" {
			t.Fatalf("got %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for staff notice")
	}
	if got := pty.received(b.ID); len(got) != 0 {
		t.Fatalf("director received %v, want none", got)
	}
	if d.NotifyWorker(context.Background(), b.ID, WorkerNotice{SessionID: 9, State: "finished", Staff: "nobody"}) {
		t.Fatal("unknown staff name should not queue a notice")
	}
}
