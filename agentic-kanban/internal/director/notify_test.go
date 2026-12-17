package director

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/session"
)

// fakePTY implements AgentIO in memory so noticeQueue tests can control
// output settling, user typing, and sent notices deterministically.
type fakePTY struct {
	mu   sync.Mutex
	acts map[int64]session.AgentActivity
	sent map[int64][]string
	ch   chan string
}

func newFakePTY() *fakePTY {
	return &fakePTY{
		acts: map[int64]session.AgentActivity{},
		sent: map[int64][]string{},
		ch:   make(chan string, 16),
	}
}

func (f *fakePTY) set(boardID int64, act session.AgentActivity) {
	f.mu.Lock()
	f.acts[ptyID(boardID)] = act
	f.mu.Unlock()
}

func (f *fakePTY) AgentActivity(id int64) session.AgentActivity {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.acts[id]
}

func (f *fakePTY) SendAgent(id int64, text string) error {
	f.mu.Lock()
	act := f.acts[id]
	if !act.Running {
		f.mu.Unlock()
		return session.ErrAgentNotRunning
	}
	f.sent[id] = append(f.sent[id], text)
	f.mu.Unlock()
	f.ch <- text
	return nil
}

func (f *fakePTY) received(boardID int64) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.sent[ptyID(boardID)]...)
}

func TestFormatNotice(t *testing.T) {
	got := FormatNotice(WorkerNotice{
		SessionID: 17,
		Slug:      "fix-bug",
		State:     "finished",
		Summary:   "  all tests\n\tpass  ",
	})
	want := "[kanban] session 17 (fix-bug) finished: all tests pass"
	if got != want {
		t.Fatalf("FormatNotice = %q, want %q", got, want)
	}

	gotNoSummary := FormatNotice(WorkerNotice{SessionID: 9, Slug: "do-it", State: "waiting"})
	if gotNoSummary != "[kanban] session 9 (do-it) waiting" {
		t.Fatalf("FormatNotice no summary = %q", gotNoSummary)
	}

	longSummary := strings.Repeat("x", 250)
	gotLong := FormatNotice(WorkerNotice{SessionID: 1, Slug: "s", State: "finished", Summary: longSummary})
	if len([]rune(gotLong)) > 200 || !strings.HasSuffix(gotLong, "…") {
		t.Fatalf("long summary not truncated cleanly: %q", gotLong)
	}
}

func TestNoticeQueueWaitsForIdlePromptAndNeverInterruptsTyping(t *testing.T) {
	pty := newFakePTY()
	q := newNoticeQueue(pty)
	q.quietWindow = 30 * time.Millisecond
	q.inputQuietWindow = 30 * time.Millisecond
	q.pollInterval = 5 * time.Millisecond

	now := time.Now()
	// Director is running, has output, but user is mid-typing.
	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: now.Add(-time.Second),
		LastInput:  now.Add(-time.Second),
		UserTyping: true,
	})

	q.Enqueue(1, WorkerNotice{SessionID: 17, Slug: "fix-bug", State: "finished", Summary: "done"})

	select {
	case got := <-pty.ch:
		t.Fatalf("delivered notice while user was mid-typing: %q", got)
	case <-time.After(60 * time.Millisecond):
	}
	if q.Pending(1) != 1 {
		t.Fatalf("pending = %d, want 1", q.Pending(1))
	}

	// User submits their message and the director starts streaming output.
	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now(),
		LastInput:  time.Now(),
		UserTyping: false,
	})
	// Keep refreshing output briefly so it stays busy.
	time.Sleep(15 * time.Millisecond)
	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now(),
		LastInput:  time.Now().Add(-time.Second),
		UserTyping: false,
	})
	select {
	case got := <-pty.ch:
		t.Fatalf("delivered notice while director output was still active: %q", got)
	case <-time.After(15 * time.Millisecond):
	}

	// Now let output settle past quietWindow: notice should be typed.
	select {
	case got := <-pty.ch:
		want := "[kanban] session 17 (fix-bug) finished: done"
		if got != want {
			t.Fatalf("delivered = %q, want %q", got, want)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for notice after director settled")
	}
}

func TestNoticeQueueSendsCompactFollowUpBeforeNoticesWhenIdle(t *testing.T) {
	pty := newFakePTY()
	d := New(Config{AgentIO: pty})
	q := d.notices
	q.quietWindow = 25 * time.Millisecond
	q.inputQuietWindow = 25 * time.Millisecond
	q.pollInterval = 5 * time.Millisecond

	boardID := int64(3)
	now := time.Now()
	// Still busy: output just landed, so the compact is running.
	pty.set(boardID, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: now,
	})
	q.EnqueuePrompt(boardID, operatorResumePrompt)
	q.Enqueue(boardID, WorkerNotice{SessionID: 21, Slug: "task", State: "finished", Summary: "ok"})
	if q.Pending(boardID) != 2 {
		t.Fatalf("pending = %d, want 2", q.Pending(boardID))
	}
	select {
	case got := <-pty.ch:
		t.Fatalf("sent while director was still active: %q", got)
	case <-time.After(20 * time.Millisecond):
	}

	// Compaction finished and the director is back at its prompt.
	pty.set(boardID, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: now.Add(-time.Second),
	})
	var got []string
	for range 2 {
		select {
		case msg := <-pty.ch:
			got = append(got, msg)
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for follow-up and notice; got %q", got)
		}
	}
	want := []string{
		operatorResumePrompt,
		"[kanban] session 21 (task) finished: ok",
	}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("sent = %q, want %q", got, want)
	}
}

func TestNoticeQueueDeduplicatesAndOrdersFIFO(t *testing.T) {
	pty := newFakePTY()
	q := newNoticeQueue(pty)
	q.quietWindow = 25 * time.Millisecond
	q.inputQuietWindow = 25 * time.Millisecond
	q.pollInterval = 5 * time.Millisecond

	// Hold notices while user is typing.
	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-time.Second),
		UserTyping: true,
	})
	q.Enqueue(1, WorkerNotice{SessionID: 10, Slug: "first", State: "finished", Summary: "v1"})
	q.Enqueue(1, WorkerNotice{SessionID: 10, Slug: "first", State: "finished", Summary: "v2"})
	q.Enqueue(1, WorkerNotice{SessionID: 11, Slug: "second", State: "waiting", Summary: "allow bash?"})

	if got := q.Pending(1); got != 2 {
		t.Fatalf("pending = %d, want 2 (duplicate coalesced)", got)
	}

	// Release: both notices should arrive in FIFO order.
	pty.set(1, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-time.Second),
		UserTyping: false,
	})
	var got []string
	for range 2 {
		select {
		case msg := <-pty.ch:
			got = append(got, msg)
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for notices; got %v", got)
		}
	}
	want := []string{
		"[kanban] session 10 (first) finished: v2",
		"[kanban] session 11 (second) waiting: allow bash?",
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("delivered = %v, want %v", got, want)
	}
}

func TestNotifyWorkerRespectsBoardConfigAndOperatorDefault(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	makeBoard := func(name string, dirCfg *board.Director) *db.Board {
		root := t.TempDir()
		_, err := board.Init(root, board.Board{
			Version:  board.Version,
			Name:     name,
			Columns:  []string{"Ready", "Doing", "Done"},
			Director: dirCfg,
		})
		if err != nil {
			t.Fatalf("board.Init: %v", err)
		}
		b := &db.Board{
			Name:       name,
			Slug:       strings.ToLower(name),
			RepoPath:   root,
			BaseBranch: "main",
		}
		if err := store.CreateBoard(context.Background(), b); err != nil {
			t.Fatalf("CreateBoard: %v", err)
		}
		return b
	}

	boolPtr := func(v bool) *bool { return &v }

	interactiveDefault := makeBoard("Interactive", nil)
	interactiveOn := makeBoard("InteractiveOn", &board.Director{Mode: board.ModeInteractive, Notify: boolPtr(true)})
	operatorDefault := makeBoard("Operator", &board.Director{Mode: board.ModeOperator})
	operatorOff := makeBoard("OperatorOff", &board.Director{Mode: board.ModeOperator, Notify: boolPtr(false)})

	pty := newFakePTY()
	d := New(Config{Store: store, AgentIO: pty, StateDir: t.TempDir()})
	d.notices.quietWindow = 10 * time.Millisecond
	d.notices.inputQuietWindow = 10 * time.Millisecond
	d.notices.pollInterval = 5 * time.Millisecond

	settled := session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-time.Second),
	}
	for _, b := range []*db.Board{interactiveDefault, interactiveOn, operatorDefault, operatorOff} {
		pty.set(b.ID, settled)
	}

	notice := WorkerNotice{SessionID: 42, Slug: "task", State: "finished", Summary: "ok"}
	if d.NotifyWorker(context.Background(), interactiveDefault.ID, notice) {
		t.Error("interactive mode with notify unset should not notify")
	}
	if !d.NotifyWorker(context.Background(), interactiveOn.ID, notice) {
		t.Error("interactive mode with notify=true should notify")
	}
	if !d.NotifyWorker(context.Background(), operatorDefault.ID, notice) {
		t.Error("operator mode with notify unset should notify by default")
	}
	if d.NotifyWorker(context.Background(), operatorOff.ID, notice) {
		t.Error("operator mode with notify=false should not notify")
	}

	// Drain both expected deliveries.
	for range 2 {
		select {
		case <-pty.ch:
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for queued director notices")
		}
	}
	if got := len(pty.received(interactiveOn.ID)); got != 1 {
		t.Errorf("interactiveOn received %d notices, want 1", got)
	}
	if got := len(pty.received(operatorDefault.ID)); got != 1 {
		t.Errorf("operatorDefault received %d notices, want 1", got)
	}
}

func TestNotifyWorkerRoutesSubprojectToRepoRootDirector(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	repo := t.TempDir()
	if _, err := board.Init(repo, board.Board{
		Version:  board.Version,
		Name:     "Root",
		Columns:  []string{"Ready", "Done"},
		Director: &board.Director{Mode: board.ModeOperator},
	}); err != nil {
		t.Fatalf("init root board: %v", err)
	}
	subDir := filepath.Join(repo, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir sub: %v", err)
	}
	if _, err := board.Init(subDir, board.Board{
		Version: board.Version,
		Name:    "Sub",
		Columns: []string{"Ready", "Done"},
	}); err != nil {
		t.Fatalf("init sub board: %v", err)
	}

	rootBoard := &db.Board{Name: "Root", Slug: "root", RepoPath: repo, BaseBranch: "main"}
	if err := store.CreateBoard(context.Background(), rootBoard); err != nil {
		t.Fatalf("create root board: %v", err)
	}
	subBoard := &db.Board{Name: "Sub", Slug: "sub", RepoPath: repo, BaseBranch: "main", ProjectDir: "sub"}
	if err := store.CreateBoard(context.Background(), subBoard); err != nil {
		t.Fatalf("create sub board: %v", err)
	}

	pty := newFakePTY()
	pty.set(rootBoard.ID, session.AgentActivity{
		Running:    true,
		HasOutput:  true,
		LastOutput: time.Now().Add(-time.Second),
	})
	d := New(Config{Store: store, AgentIO: pty, StateDir: t.TempDir()})
	d.notices.quietWindow = 10 * time.Millisecond
	d.notices.inputQuietWindow = 10 * time.Millisecond
	d.notices.pollInterval = 5 * time.Millisecond

	if !d.NotifyWorker(context.Background(), subBoard.ID, WorkerNotice{SessionID: 7, Slug: "sub-task", State: "finished"}) {
		t.Fatal("expected subproject worker notice to route to repo-root operator director")
	}
	select {
	case got := <-pty.ch:
		if got != "[kanban] session 7 (sub-task) finished" {
			t.Fatalf("got %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for routed notice")
	}
}
