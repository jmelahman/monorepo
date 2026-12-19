package director

import (
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/session"
)

func TestFreeCapacity(t *testing.T) {
	limits := board.Director{MaxSessions: 3, HarnessLimits: map[string]int{"claude": 0, "codex": 2, "agy": 1}}
	c := capacitySnapshot{hasReady: true, slots: board.NewWorkerSlots(limits.MaxSessions, limits.HarnessLimits)}
	c.slots.Occupy("agy")
	c.slots.Occupy("codex")
	if got := c.freeCapacity(limits); !strings.Contains(got, "1/3 slots free overall") ||
		!strings.Contains(got, "codex 1/2 used") || strings.Contains(got, "claude") || strings.Contains(got, "agy") {
		t.Fatalf("freeCapacity = %q", got)
	}
	limits.WorkerHarness = "agy"
	if got := c.freeCapacity(limits); got != "" {
		t.Fatalf("fixed harness is full: %q", got)
	}
	limits.WorkerHarness = ""
	limits.Forbid = []string{board.ActWorkers}
	if got := c.freeCapacity(limits); got != "" {
		t.Fatalf("board forbids worker starts: %q", got)
	}
	limits.Forbid = nil
	c.slots.Occupy("opencode")
	if got := c.freeCapacity(limits); got != "" {
		t.Fatalf("overall cap is full: %q", got)
	}
}

func capacityTestBoard(t *testing.T, store *db.Store, name, repo, project string, interval int) (*db.Board, *db.Column) {
	t.Helper()
	b := &db.Board{Name: name, Slug: name, RepoPath: repo, ProjectDir: project, BaseBranch: "main"}
	if err := store.CreateBoard(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(repo, project)
	if _, err := board.Init(dir, board.Board{
		Version: board.Version, Name: name, Columns: []string{"Ready", "Doing"},
		Director: &board.Director{
			Mode: board.ModeOperator, CheckinMinutes: &interval, MaxSessions: 2,
			WorkerHarness: "codex", HarnessLimits: map[string]int{"codex": 1, "claude": 0},
		},
	}); err != nil {
		t.Fatal(err)
	}
	cols, err := store.ListColumns(t.Context(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, col := range cols {
		if col.Name == "Ready" {
			return b, &col
		}
	}
	t.Fatal("board has no Ready column")
	return nil, nil
}

func TestIdleCapacityFinishCooldownPerSourceBoard(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	root := t.TempDir()
	parent, _ := capacityTestBoard(t, store, "root", root, "", 60)
	a, _ := capacityTestBoard(t, store, "first", root, "first", 60)
	b, _ := capacityTestBoard(t, store, "second", root, "second", 60)
	pty := newFakePTY()
	d := New(Config{Store: store, AgentIO: pty, StateDir: t.TempDir()})
	t.Cleanup(func() { d.notices.Clear(parent.ID) })
	now := time.Now()
	var advance atomic.Int64
	d.notices.now = func() time.Time { return now.Add(time.Duration(advance.Load())) }
	// Keep the notices pending to also test their board-specific queue keys.
	pty.set(parent.ID, session.AgentActivity{Running: true, UserTyping: true})

	finish := func(boardID, sessionID int64) {
		t.Helper()
		if !d.NotifyWorker(t.Context(), boardID, WorkerNotice{SessionID: sessionID, State: "finished"}) {
			t.Fatal("finish not queued")
		}
	}
	finish(a.ID, 1)
	finish(b.ID, 2)
	advance.Store(int64(29 * time.Minute))
	finish(a.ID, 3)
	d.notices.mu.Lock()
	lines := make([]string, 0, len(d.notices.targets[ptyID(parent.ID)].items))
	for _, item := range d.notices.targets[ptyID(parent.ID)].items {
		lines = append(lines, item.line)
	}
	d.notices.mu.Unlock()
	if len(lines) != 5 ||
		!strings.Contains(lines[1], "(first) idle capacity: 2/2 slots free overall (codex 0/1 used); Ready is empty") ||
		!strings.Contains(lines[3], "(second) idle capacity:") ||
		strings.Contains(lines[4], "idle capacity") {
		t.Fatalf("unexpected notices: %q", lines)
	}
	advance.Store(int64(30 * time.Minute))
	finish(a.ID, 4)
	d.checkins.mu.Lock()
	last := d.checkins.lastCapacityNotice[a.ID]
	d.checkins.mu.Unlock()
	if want := now.Add(30 * time.Minute); !last.Equal(want) {
		t.Fatalf("cooldown did not expire: last = %v, want %v", last, want)
	}
}

func TestCheckinCapacityAndReadyStall(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	b, ready := capacityTestBoard(t, store, "board", t.TempDir(), "", 1)
	pty := newFakePTY()
	manager := session.NewManager(store, nil)
	d := New(Config{Store: store, Sessions: manager, AgentIO: pty, StateDir: t.TempDir()})
	t.Cleanup(func() { d.notices.Clear(b.ID) })
	pty.set(b.ID, session.AgentActivity{Running: true, UserTyping: true})
	now := time.Now()
	tick := func(m int) { d.checkinTick(t.Context(), now.Add(time.Duration(m)*time.Minute)) }
	expect := func(contains string) {
		t.Helper()
		d.notices.mu.Lock()
		target := d.notices.targets[ptyID(b.ID)]
		var lines []string
		if target != nil {
			for _, item := range target.items {
				lines = append(lines, item.line)
			}
		}
		d.notices.mu.Unlock()
		if contains == "" && len(lines) == 0 {
			return
		}
		if contains == "" || len(lines) != 1 || !strings.Contains(lines[0], contains) {
			t.Fatalf("check-in lines = %q, want %q", lines, contains)
		}
		d.notices.Clear(b.ID)
	}
	tick(0)
	expect("")
	tick(1)
	expect("[kanban] check-in: idle capacity:")

	ticket := &db.Ticket{BoardID: b.ID, ColumnID: ready.ID, Title: "Ready work", Slug: "ready-work"}
	if err := store.CreateTicket(t.Context(), ticket); err != nil {
		t.Fatal(err)
	}
	if !d.NotifyWorker(t.Context(), b.ID, WorkerNotice{SessionID: 1, State: "finished"}) {
		t.Fatal("finish not queued")
	}
	expect("[kanban] session 1 finished")
	tick(2)
	expect("")
	tick(12)
	expect("")
	tick(13)
	expect("Ready stalled: 1 ready, no worker started for 11m")
	d.RecordWorkerStart(b.ID, now.Add(14*time.Minute))
	tick(15)
	expect("")
	tick(25)
	expect("Ready stalled: 1 ready, no worker started for 11m")

	// The only allowed harness is at its cap, although the board-wide
	// budget still has room. Ready work is not stalled on dispatch.
	sess := &db.Session{TicketID: ticket.ID, Status: db.SessionStatusIdle}
	if err := store.UpsertSession(t.Context(), sess); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	sb := &sandbox.Sandbox{ID: "capacity-test", Spec: sandbox.Spec{Dir: dir, Direct: true}}
	started, err := manager.StartStandalone(sess.ID, sb, "codex", []string{"sleep", "60"}, dir)
	if err != nil || !started {
		t.Fatalf("start worker = %v, %v", started, err)
	}
	t.Cleanup(func() { manager.StopAgent(t.Context(), sess.ID) })
	tick(26)
	expect("")
	tick(37)
	expect("")
}
