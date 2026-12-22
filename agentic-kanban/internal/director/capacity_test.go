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
	c := capacitySnapshot{queue: QueueSource{ColumnID: 1, Name: "Ready", Legacy: true}, slots: board.NewWorkerSlots(limits.MaxSessions, limits.HarnessLimits)}
	c.slots.Occupy("agy")
	c.slots.Occupy("codex")
	if got := c.freeCapacity(limits); !strings.Contains(got, "1/3 usable slots free") ||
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

// The notices name no slot that a global cap forbids, and show both counts.
func TestFreeCapacityGlobalCaps(t *testing.T) {
	limits := board.Director{MaxSessions: 4, HarnessLimits: map[string]int{"claude": 2, "codex": 0, "opencode": 0}}
	sample := func(caps board.WorkerCaps, elsewhere ...string) string {
		c := capacitySnapshot{queue: QueueSource{ColumnID: 1, Name: "Backlog"}, slots: board.NewWorkerSlots(limits.MaxSessions, limits.HarnessLimits)}
		c.slots.WithGlobal(caps, elsewhere)
		c.slots.Occupy("claude")
		return c.freeCapacity(limits)
	}
	caps := board.WorkerCaps{Harnesses: map[string]int{"claude": 4, "agy": 2}}
	if got := sample(caps, "claude", "claude", "agy"); !strings.Contains(got, "claude 1/2 here, 3/4 overall used") ||
		!strings.Contains(got, "agy 0 here, 1/2 overall used") {
		t.Errorf("room for both = %q", got)
	}
	if got := sample(caps, "claude", "claude", "claude", "agy"); strings.Contains(got, "claude") || !strings.Contains(got, "agy") {
		t.Errorf("claude full elsewhere = %q", got)
	}
	total := board.WorkerCaps{Total: new(3)}
	if got := sample(total, "claude"); !strings.HasPrefix(got, "1/2 usable slots free") || !strings.Contains(got, "all workers 2/3 overall") {
		t.Errorf("one slot under the total = %q", got)
	}
	if got := sample(total, "claude", "agy"); got != "" {
		t.Errorf("total full = %q", got)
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
	d.notices.quietWindow, d.notices.inputQuietWindow, d.notices.pollInterval = 0, 0, time.Millisecond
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
		!strings.Contains(lines[1], "(first) idle capacity: 1/1 usable slots free (codex 0/1 used); queue is empty: nothing in Ready, groom Backlog into Ready") ||
		!strings.Contains(lines[3], "(second) idle capacity:") ||
		strings.Contains(lines[4], "idle capacity") {
		t.Fatalf("unexpected notices: %q", lines)
	}
	// Deliver pending notices before testing post-cooldown idle capacity.
	deliverPendingLines(t, d, pty, parent.ID)
	// After cooldown while still idle, idle capacity is not resent until it
	// clears and becomes true again.
	advance.Store(int64(30 * time.Minute))
	finish(a.ID, 4)
	d.checkins.mu.Lock()
	last := d.checkins.lastCapacityNotice[a.ID]
	d.checkins.mu.Unlock()
	if !last.Equal(now) {
		t.Fatalf("repeated idle capacity updated lastCapacityNotice: last = %v, want %v", last, now)
	}
	// Once idle capacity clears (ticket queued) and clears back to idle,
	// finish notifies again after cooldown.
	_, aReady := a, (*db.Column)(nil)
	aCols, err := store.ListColumns(t.Context(), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i := range aCols {
		if aCols[i].Name == "Ready" {
			aReady = &aCols[i]
		}
	}
	tk := &db.Ticket{BoardID: a.ID, ColumnID: aReady.ID, Title: "work", Slug: "work"}
	if err := store.CreateTicket(t.Context(), tk); err != nil {
		t.Fatal(err)
	}
	finish(a.ID, 5) // clears idleCapacity[a.ID]
	if err := store.MoveTicket(t.Context(), tk.ID, aCols[len(aCols)-1].ID, 0); err != nil {
		t.Fatal(err)
	}
	finish(a.ID, 6)
	d.checkins.mu.Lock()
	last = d.checkins.lastCapacityNotice[a.ID]
	d.checkins.mu.Unlock()
	if want := now.Add(30 * time.Minute); !last.Equal(want) {
		t.Fatalf("newly idle after cooldown did not notify: last = %v, want %v", last, want)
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
	expect("queue stalled: 1 queued in Ready, no worker started for 11m")
	d.RecordWorkerStart(b.ID, now.Add(14*time.Minute))
	tick(15)
	expect("")
	tick(25)
	expect("queue stalled: 1 queued in Ready, no worker started for 11m")

	// The only allowed harness is at its cap, although the board-wide
	// budget still has room. Queued work is not stalled on dispatch.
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

// The stalled and check-in notices stay quiet while a global cap leaves the
// board no slot, although its own caps have room.
func TestCheckinCapacityGlobalCap(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	b, _ := capacityTestBoard(t, store, "board", t.TempDir(), "", 1)
	manager := session.NewManager(store, nil)
	d := New(Config{Store: store, Sessions: manager, AgentIO: newFakePTY(), StateDir: t.TempDir()})
	free := func() string {
		t.Helper()
		sample, err := d.loadCheckinBoard(t.Context(), b.ID)
		if err != nil {
			t.Fatal(err)
		}
		limits := d.Limits(t.Context(), b.ID)
		return d.sampleCapacity(sample, limits).freeCapacity(limits)
	}
	if free() == "" {
		t.Fatal("no free slot without a global cap")
	}
	if err := store.SetWorkerCaps(t.Context(), board.WorkerCaps{Total: new(1)}); err != nil {
		t.Fatal(err)
	}
	// A worker on some other board takes the only slot.
	dir := t.TempDir()
	sb := &sandbox.Sandbox{ID: "global-cap-test", Spec: sandbox.Spec{Dir: dir, Direct: true}}
	if started, err := manager.StartStandalone(99, sb, "codex", []string{"sleep", "60"}, dir); err != nil || !started {
		t.Fatalf("start worker = %v, %v", started, err)
	}
	t.Cleanup(func() { manager.StopAgent(t.Context(), 99) })
	if got := free(); got != "" {
		t.Fatalf("free = %q, want none", got)
	}
	rb, err := d.resumedBoard(t.Context(), *b, nil)
	if err != nil || rb.Slots != 0 || *rb.GlobalUsed != 1 || *rb.GlobalLimit != 1 {
		t.Fatalf("resumed board = %+v, %v", rb, err)
	}
}

func TestQueueColumn(t *testing.T) {
	cols := func(names ...string) []db.Column {
		out := make([]db.Column, len(names))
		for i, n := range names {
			out[i] = db.Column{ID: int64(i + 1), Name: n, Position: i}
		}
		return out
	}
	for _, tc := range []struct {
		names  []string
		want   string
		legacy bool
	}{
		{[]string{"Backlog", "Ready", "Doing"}, "Ready", true},
		{[]string{"Untriaged", "Backlog", "Doing"}, "Backlog", false},
		{[]string{"Untriaged", "Todo", "Doing"}, "Todo", false},
		{[]string{"Untriaged"}, "", false},
	} {
		got := QueueColumn(cols(tc.names...))
		if got.Name != tc.want || got.Legacy != tc.legacy {
			t.Errorf("QueueColumn(%v) = %+v, want %q legacy=%v", tc.names, got, tc.want, tc.legacy)
		}
	}
	unsorted := []db.Column{
		{ID: 1, Name: "Later", Position: 4},
		{ID: 2, Name: "First", Position: 1},
		{ID: 3, Name: "Tied", Position: 1},
	}
	if got := QueueColumn(unsorted); got.ColumnID != 2 {
		t.Errorf("QueueColumn(%v) = %+v, want first column by position, breaking ties by input order", unsorted, got)
	}
}

func TestCountQueuedTickets(t *testing.T) {
	now := time.Now().Unix()
	tickets := []db.Ticket{
		{Slug: "queued", ColumnID: 1},
		{Slug: "asked", ColumnID: 1},
		{Slug: "archived", ColumnID: 1, ArchivedAt: &now},
		{Slug: "doing", ColumnID: 2},
	}
	waiting := func(slug string) bool {
		switch slug {
		case "asked":
			return true
		case "queued":
			return false
		default:
			t.Fatalf("looked up a question for non-queue ticket %q", slug)
			return false
		}
	}
	if got := CountQueuedTickets(QueueSource{ColumnID: 1}, tickets, waiting); got != 1 {
		t.Errorf("backlog count = %d, want 1", got)
	}
	if got := CountQueuedTickets(QueueSource{ColumnID: 1, Legacy: true}, tickets, func(string) bool {
		t.Fatal("consulted questions in a legacy Ready column")
		return false
	}); got != 2 {
		t.Errorf("ready count = %d, want 2", got)
	}
}

// A board without Ready queues from the top of Backlog: a ticket waiting on
// the user's answer is skipped, so the check-in reports idle capacity until
// it is answered, then a queue stall.
func TestCheckinQueueFromBacklog(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	repo := t.TempDir()
	b := &db.Board{Name: "backlog", Slug: "backlog", RepoPath: repo, BaseBranch: "main"}
	if err := store.CreateBoard(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	cols, err := store.ListColumns(t.Context(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	var backlogID int64
	for _, c := range cols {
		if c.Name == "Backlog" {
			backlogID = c.ID
		}
	}
	for _, c := range cols {
		if c.Name == "Ready" {
			if err := store.DeleteColumn(t.Context(), c.ID, backlogID); err != nil {
				t.Fatal(err)
			}
		}
	}
	interval := 1
	fs, err := board.Init(repo, board.Board{
		Version: board.Version, Name: "backlog", Columns: []string{"Backlog", "Doing", "Review", "Done"},
		Director: &board.Director{Mode: board.ModeOperator, CheckinMinutes: &interval, MaxSessions: 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	ft, err := fs.Create(board.Ticket{Title: "Pick a design", Column: "Backlog"}, "director")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Ask(ft.Slug, "Which design?", []string{"a", "b"}, "director"); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateTicket(t.Context(), &db.Ticket{BoardID: b.ID, ColumnID: backlogID, Title: ft.Title, Slug: ft.Slug}); err != nil {
		t.Fatal(err)
	}

	pty := newFakePTY()
	d := New(Config{Store: store, Sessions: session.NewManager(store, nil), AgentIO: pty, StateDir: t.TempDir()})
	t.Cleanup(func() { d.notices.Clear(b.ID) })
	pty.set(b.ID, session.AgentActivity{Running: true, UserTyping: true})
	now := time.Now()
	tick := func(m int) string {
		t.Helper()
		d.checkinTick(t.Context(), now.Add(time.Duration(m)*time.Minute))
		d.notices.mu.Lock()
		target := d.notices.targets[ptyID(b.ID)]
		var lines []string
		if target != nil {
			for _, item := range target.items {
				lines = append(lines, item.line)
			}
		}
		d.notices.mu.Unlock()
		d.notices.Clear(b.ID)
		return strings.Join(lines, "\n")
	}
	tick(0)
	if got := tick(1); !strings.Contains(got, "idle capacity:") || !strings.Contains(got, "nothing in Backlog without an open question") {
		t.Fatalf("open question check-in = %q", got)
	}
	if _, err := fs.Answer(ft.Slug, "a", "user"); err != nil {
		t.Fatal(err)
	}
	tick(2)
	if got := tick(13); !strings.Contains(got, "queue stalled: 1 queued in Backlog, no worker started for 11m") {
		t.Fatalf("answered check-in = %q", got)
	}
}
