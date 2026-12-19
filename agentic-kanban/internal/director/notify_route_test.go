package director

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/session"
)

// captureLog redirects the standard logger for the test.
func captureLog(t *testing.T) *syncBuffer {
	t.Helper()
	var buf syncBuffer
	prev, flags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(prev); log.SetFlags(flags) })
	return &buf
}

// monorepoBoards makes a repo-root operator board and a project board under
// it whose director config is sub.
func monorepoBoards(t *testing.T, store *db.Store, sub *board.Director) (root, project *db.Board) {
	t.Helper()
	repo := t.TempDir()
	if _, err := board.Init(repo, board.Board{
		Version: board.Version, Name: "Root", Columns: []string{"Ready", "Done"},
		Director: &board.Director{Mode: board.ModeOperator},
	}); err != nil {
		t.Fatalf("init root board: %v", err)
	}
	subDir := filepath.Join(repo, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir sub: %v", err)
	}
	if _, err := board.Init(subDir, board.Board{
		Version: board.Version, Name: "Sub", Columns: []string{"Ready", "Done"}, Director: sub,
	}); err != nil {
		t.Fatalf("init sub board: %v", err)
	}
	root = &db.Board{Name: "Root", Slug: "root", RepoPath: repo, BaseBranch: "main"}
	if err := store.CreateBoard(context.Background(), root); err != nil {
		t.Fatalf("create root board: %v", err)
	}
	project = &db.Board{Name: "Sub", Slug: "sub", RepoPath: repo, BaseBranch: "main", ProjectDir: "sub"}
	if err := store.CreateBoard(context.Background(), project); err != nil {
		t.Fatalf("create sub board: %v", err)
	}
	return root, project
}

func openStore(t *testing.T) *db.Store {
	t.Helper()
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func settledActivity() session.AgentActivity {
	return session.AgentActivity{Running: true, HasOutput: true, LastOutput: time.Now().Add(-time.Second)}
}

// The live failure: the repo-root operator director (board 27) runs workers on
// project boards (28, 30) that autostart their own interactive directors with
// notify unset. Each project director was running, so every notice and
// check-in went to it, was found disabled, and was dropped; the root
// director never heard of a finished or waiting worker.
func TestNotifyWorkerRoutesPastProjectDirectorWithNotifyUnset(t *testing.T) {
	store := openStore(t)
	root, project := monorepoBoards(t, store, &board.Director{Mode: board.ModeInteractive})

	pty := newFakePTY()
	pty.set(root.ID, settledActivity())
	pty.set(project.ID, settledActivity())
	d := New(Config{Store: store, AgentIO: pty, StateDir: t.TempDir()})
	d.notices.quietWindow = 10 * time.Millisecond
	d.notices.inputQuietWindow = 10 * time.Millisecond
	d.notices.pollInterval = 5 * time.Millisecond

	if got := d.notifyTarget(context.Background(), project.ID); got != root.ID {
		t.Fatalf("notifyTarget(project) = %d, want repo-root board %d", got, root.ID)
	}
	if !d.NotifyWorker(context.Background(), project.ID, WorkerNotice{SessionID: 9, Slug: "sub-task", State: "waiting"}) {
		t.Fatal("project worker notice was not queued for the repo-root director")
	}
	select {
	case got := <-pty.ch:
		if got != "[kanban] session 9 (sub-task) waiting" {
			t.Fatalf("got %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for the routed notice")
	}
	if got := pty.received(root.ID); len(got) != 1 {
		t.Errorf("root received %v, want one notice", got)
	}
	if got := pty.received(project.ID); len(got) != 0 {
		t.Errorf("project director with notify unset received %v, want none", got)
	}
}

func TestNotifyWorkerProjectDirectorWithNotifyOnKeepsItsNotices(t *testing.T) {
	store := openStore(t)
	on := true
	root, project := monorepoBoards(t, store, &board.Director{Mode: board.ModeInteractive, Notify: &on})

	pty := newFakePTY()
	pty.set(root.ID, settledActivity())
	pty.set(project.ID, settledActivity())
	d := New(Config{Store: store, AgentIO: pty, StateDir: t.TempDir()})

	if got := d.notifyTarget(context.Background(), project.ID); got != project.ID {
		t.Fatalf("notifyTarget(project) = %d, want the project's own board %d", got, project.ID)
	}
}

func TestNotifyWorkerLogsWhyANoticeIsNotDelivered(t *testing.T) {
	buf := captureLog(t)
	store := openStore(t)
	off := false
	root, project := monorepoBoards(t, store, &board.Director{Mode: board.ModeInteractive, Notify: &off})

	pty := newFakePTY()
	pty.set(root.ID, settledActivity())
	pty.set(project.ID, settledActivity())
	d := New(Config{Store: store, AgentIO: pty, StateDir: t.TempDir()})

	if d.NotifyWorker(context.Background(), project.ID, WorkerNotice{SessionID: 5, Slug: "quiet", State: "finished"}) {
		t.Fatal("a project board with notify = false must not reach the root director")
	}
	got := buf.String()
	if !strings.Contains(got, "session 5 finished not delivered") || !strings.Contains(got, "notify = false") {
		t.Fatalf("missing not-delivered log with its reason: %q", got)
	}

	// With no director running anywhere, the log says so.
	pty.set(root.ID, session.AgentActivity{})
	pty.set(project.ID, session.AgentActivity{})
	if d.NotifyWorker(context.Background(), root.ID, WorkerNotice{SessionID: 6, Slug: "x", State: "waiting"}) {
		t.Fatal("no running director should take the notice")
	}
	if got := buf.String(); !strings.Contains(got, "session 6 waiting not delivered: no director running") {
		t.Fatalf("missing no-director log: %q", got)
	}
}

func TestNoticeQueueForcesDeliveryPastLongSoftHold(t *testing.T) {
	buf := captureLog(t)
	pty := newFakePTY()
	q := newNoticeQueue(pty)
	q.quietWindow = 10 * time.Millisecond
	q.pollInterval = 5 * time.Millisecond
	q.forceAfter = 50 * time.Millisecond

	// The screen never settles: output keeps arriving, as with a TUI whose
	// spinner or clock redraws at the prompt.
	pty.set(1, session.AgentActivity{Running: true, HasOutput: true, LastOutput: time.Now().Add(time.Hour)})
	start := time.Now()
	q.Enqueue(1, WorkerNotice{SessionID: 3, Slug: "stuck", State: "finished"})

	select {
	case got := <-pty.ch:
		if got != "[kanban] session 3 (stuck) finished" {
			t.Fatalf("got %q", got)
		}
		if waited := time.Since(start); waited < q.forceAfter {
			t.Fatalf("delivered after %s, before the %s force bound", waited, q.forceAfter)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a notice held by unsettled output was never delivered")
	}
	if got := buf.String(); !strings.Contains(got, "output not quiet") {
		t.Fatalf("forced delivery not logged with its hold reason: %q", got)
	}
}

func TestNoticeQueueNeverForcesPastLiveTyping(t *testing.T) {
	pty := newFakePTY()
	q := newNoticeQueue(pty)
	q.quietWindow = 10 * time.Millisecond
	q.pollInterval = 5 * time.Millisecond
	q.forceAfter = 20 * time.Millisecond

	pty.set(1, session.AgentActivity{
		Running: true, HasOutput: true, LastOutput: time.Now().Add(-time.Second),
		UserTyping: true, LastInput: time.Now(),
	})
	q.Enqueue(1, WorkerNotice{SessionID: 4, Slug: "typing", State: "finished"})
	select {
	case got := <-pty.ch:
		t.Fatalf("typed %q over a user mid-typing", got)
	case <-time.After(150 * time.Millisecond):
	}
	q.Clear(1)
}

func TestNoticeQueueLogsDropWhenAgentStopped(t *testing.T) {
	buf := captureLog(t)
	pty := newFakePTY()
	q := newNoticeQueue(pty)
	q.pollInterval = 5 * time.Millisecond

	pty.set(1, session.AgentActivity{})
	q.Enqueue(1, WorkerNotice{SessionID: 8, Slug: "gone", State: "finished"})
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(buf.String(), "dropped") {
		if time.Now().After(deadline) {
			t.Fatalf("no drop log; got %q", buf.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.Contains(buf.String(), "agent not running") {
		t.Fatalf("drop log lacks its reason: %q", buf.String())
	}
}
