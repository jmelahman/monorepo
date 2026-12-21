package director

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/session"
)

func TestDiskLimitBytes(t *testing.T) {
	const gib = int64(1) << 30
	for _, tc := range []struct {
		name    string
		total   int64
		gb, pct float64
		want    int64
	}{
		// On a 100 GiB filesystem 5% (5 GiB) is smaller than 20 GB.
		{"percent_smaller", 100 * gib, 20, 5, 5 * gib},
		// On a 1000 GiB filesystem 20 GB is smaller than 5% (50 GiB).
		{"gb_smaller", 1000 * gib, 20, 5, 20 * gib},
		// Configured bounds override the defaults.
		{"configured", 100 * gib, 1, 50, 1 * gib},
		{"percent_only", 1000 * gib, 0, 10, 100 * gib},
		{"gb_only", 100 * gib, 3, 0, 3 * gib},
		{"disabled", 100 * gib, 0, 0, 0},
	} {
		if got := diskLimitBytes(tc.total, tc.gb, tc.pct); got != tc.want {
			t.Errorf("%s: diskLimitBytes = %d, want %d", tc.name, got, tc.want)
		}
	}
}

func diskTestBoard(t *testing.T, store *db.Store, name string, interval int) (*db.Board, map[string]db.Column) {
	t.Helper()
	repo := t.TempDir()
	b := &db.Board{Name: name, Slug: name, RepoPath: repo, BaseBranch: "main"}
	if err := store.CreateBoard(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	if _, err := board.Init(repo, board.Board{
		Version:  board.Version,
		Name:     name,
		Columns:  []string{"Ready", "Doing", "Done"},
		Director: &board.Director{Mode: board.ModeOperator, CheckinMinutes: &interval, MaxSessions: 2},
	}); err != nil {
		t.Fatal(err)
	}
	cols, err := store.ListColumns(t.Context(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]db.Column{}
	for _, c := range cols {
		out[c.Name] = c
	}
	return b, out
}

// TestDiskWarningCrossingStayingLowAndRecovering drives the check-in tick over
// a real database with a fake free-space reader: one notice on the downward
// crossing, silence while it stays low, and a fresh notice after recovering.
func TestDiskWarningCrossingStayingLowAndRecovering(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	b, _ := diskTestBoard(t, store, "disk", 60)
	pty := newFakePTY()
	pty.set(b.ID, session.AgentActivity{Running: true, UserTyping: true})
	const total = int64(100) << 30
	var free atomic.Int64
	free.Store(6 << 30) // above the default 5 GiB limit on a 100 GiB filesystem
	alerts := false
	dataDir := t.TempDir()
	d := New(Config{
		Store:          store,
		AgentIO:        pty,
		StateDir:       t.TempDir(),
		DataDir:        dataDir,
		CapacityAlerts: &alerts,
		DiskFree: func(string) (int64, int64, error) {
			return free.Load(), total, nil
		},
	})
	t.Cleanup(func() { d.notices.Clear(b.ID) })
	now := time.Now()
	tick := func(m int) { d.checkinTick(t.Context(), now.Add(time.Duration(m)*time.Minute)) }
	diskLines := func() []string {
		d.notices.mu.Lock()
		defer d.notices.mu.Unlock()
		var out []string
		if target := d.notices.targets[ptyID(b.ID)]; target != nil {
			for _, item := range target.items {
				if strings.Contains(item.line, "disk space low") {
					out = append(out, item.line)
				}
			}
		}
		return out
	}

	tick(0)
	if lines := diskLines(); len(lines) != 0 {
		t.Fatalf("above limit produced disk notices: %q", lines)
	}
	free.Store(4 << 30)
	tick(1)
	lines := diskLines()
	if len(lines) != 1 {
		t.Fatalf("crossing below limit: lines = %q, want one", lines)
	}
	for _, want := range []string{"disk space low", "4.0 GB free of 100 GB", "warn below 5.0 GB", "Done worktrees", "job logs", "caches"} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("disk notice missing %q: %q", want, lines[0])
		}
	}
	d.notices.Clear(b.ID)

	free.Store(3 << 30)
	tick(2)
	if lines := diskLines(); len(lines) != 0 {
		t.Fatalf("staying below limit repeated notice: %q", lines)
	}
	free.Store(8 << 30)
	tick(3)
	if lines := diskLines(); len(lines) != 0 {
		t.Fatalf("recovery emitted notice: %q", lines)
	}
	free.Store(4 << 30)
	tick(4)
	if lines := diskLines(); len(lines) != 1 {
		t.Fatalf("new crossing after recovery: lines = %q, want one", lines)
	}
	d.notices.Clear(b.ID)

	// A real check-in refreshes the stored breakdown without another notice.
	if err := os.MkdirAll(filepath.Join(dataDir, "jobs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "jobs", "1.log"), make([]byte, 10), 0o644); err != nil {
		t.Fatal(err)
	}
	tick(60)
	if lines := diskLines(); len(lines) != 0 {
		t.Fatalf("staying low through check-in emitted disk notice: %q", lines)
	}
	d.disk.mu.Lock()
	gotBreakdown, gotAt := d.disk.breakdown, d.disk.breakdownAt
	d.disk.mu.Unlock()
	if gotBreakdown.JobLogsBytes != 10 {
		t.Errorf("check-in breakdown job logs = %d, want 10", gotBreakdown.JobLogsBytes)
	}
	if want := now.Add(60 * time.Minute); !gotAt.Equal(want) {
		t.Errorf("check-in breakdown time = %v, want %v", gotAt, want)
	}
}

func seedDiskBreakdownFixture(t *testing.T) (*db.Store, *db.Board, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	b, cols := diskTestBoard(t, store, "disk", 60)

	writeFile := func(path string, size int) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// One Done ticket with a worktree to report, and one Doing worktree that
	// must not count as a Done worktree.
	doneTicket := &db.Ticket{BoardID: b.ID, ColumnID: cols["Done"].ID, Title: "Done work", Slug: "done-work"}
	if err := store.CreateTicket(t.Context(), doneTicket); err != nil {
		t.Fatal(err)
	}
	doneWT := filepath.Join(t.TempDir(), "done-wt")
	writeFile(filepath.Join(doneWT, "file.bin"), 400)
	doneSess := &db.Session{TicketID: doneTicket.ID, Status: db.SessionStatusStopped, WorktreePath: doneWT}
	if err := store.UpsertSession(t.Context(), doneSess); err != nil {
		t.Fatal(err)
	}
	doingTicket := &db.Ticket{BoardID: b.ID, ColumnID: cols["Doing"].ID, Title: "Doing work", Slug: "doing-work"}
	if err := store.CreateTicket(t.Context(), doingTicket); err != nil {
		t.Fatal(err)
	}
	doingWT := filepath.Join(t.TempDir(), "doing-wt")
	writeFile(filepath.Join(doingWT, "big.bin"), 9000)
	doingSess := &db.Session{TicketID: doingTicket.ID, Status: db.SessionStatusStopped, WorktreePath: doingWT}
	if err := store.UpsertSession(t.Context(), doingSess); err != nil {
		t.Fatal(err)
	}

	dataDir := t.TempDir()
	writeFile(filepath.Join(dataDir, "jobs", "1.log"), 100)
	writeFile(filepath.Join(dataDir, "jobs", "1.json"), 10) // not a log
	writeFile(filepath.Join(dataDir, "sandbox-state", "session-1", "state"), 200)
	writeFile(filepath.Join(home, ".cache", "kanban", "cargo-target", "out"), 300)
	return store, b, dataDir
}

// TestDiskStatusDoesNotWalkDirectories shows that a status poll reads only
// free space and whatever breakdown was already stored by the background
// check-in loop, even when kanban-owned files exist to be measured.
func TestDiskStatusDoesNotWalkDirectories(t *testing.T) {
	store, b, dataDir := seedDiskBreakdownFixture(t)
	const total = int64(100) << 30
	d := New(Config{
		Store:    store,
		Sessions: session.NewManager(store, nil),
		StateDir: filepath.Join(dataDir, "director"),
		DataDir:  dataDir,
		DiskFree: func(string) (int64, int64, error) {
			return 4 << 30, total, nil
		},
	})
	st, err := d.Status(t.Context(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.Disk == nil {
		t.Fatal("status has no disk warning below the limit")
	}
	if st.Disk.FreeBytes != 4<<30 || st.Disk.TotalBytes != total || st.Disk.LimitBytes != 5<<30 || !st.Disk.BelowLimit {
		t.Fatalf("disk numbers = %+v", st.Disk)
	}
	if st.Disk.DoneWorktreesBytes != 0 || st.Disk.JobLogsBytes != 0 || st.Disk.CachesBytes != 0 {
		t.Fatalf("status walked directories instead of using stored breakdown: %+v", st.Disk)
	}
	if st.Disk.BreakdownAt != nil {
		t.Fatalf("status reported a breakdown time before any check-in: %v", st.Disk.BreakdownAt)
	}
}

// TestDiskStatusReturnsStoredBreakdown stores a breakdown from a check-in
// crossing, removes the measured files, and verifies status returns the
// stored numbers and time with fresh free space.
func TestDiskStatusReturnsStoredBreakdown(t *testing.T) {
	store, b, dataDir := seedDiskBreakdownFixture(t)
	const total = int64(100) << 30
	var free atomic.Int64
	free.Store(4 << 30)
	pty := newFakePTY()
	pty.set(b.ID, session.AgentActivity{Running: true, UserTyping: true})
	d := New(Config{
		Store:    store,
		Sessions: session.NewManager(store, nil),
		AgentIO:  pty,
		StateDir: filepath.Join(dataDir, "director"),
		DataDir:  dataDir,
		DiskFree: func(string) (int64, int64, error) {
			return free.Load(), total, nil
		},
	})
	t.Cleanup(func() { d.notices.Clear(b.ID) })
	breakdownAt := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	d.checkDisk(t.Context(), []int64{b.ID}, breakdownAt)

	// Remove what the breakdown measured: a status poll that walked anew
	// would report zeroes.
	for _, dir := range []string{dataDir, filepath.Join(os.Getenv("HOME"), ".cache", "kanban")} {
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	free.Store(3 << 30)
	st, err := d.Status(t.Context(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.Disk == nil {
		t.Fatal("status has no disk warning below the limit")
	}
	if st.Disk.FreeBytes != 3<<30 || st.Disk.TotalBytes != total || st.Disk.LimitBytes != 5<<30 || !st.Disk.BelowLimit {
		t.Fatalf("disk numbers = %+v", st.Disk)
	}
	if st.Disk.DoneWorktreesBytes != 400 {
		t.Errorf("Done worktrees = %d, want 400", st.Disk.DoneWorktreesBytes)
	}
	if st.Disk.JobLogsBytes != 100 {
		t.Errorf("job logs = %d, want 100", st.Disk.JobLogsBytes)
	}
	if st.Disk.CachesBytes != 500 {
		t.Errorf("caches = %d, want 500", st.Disk.CachesBytes)
	}
	if st.Disk.BreakdownAt == nil || !st.Disk.BreakdownAt.Equal(breakdownAt) {
		t.Errorf("breakdown time = %v, want %v", st.Disk.BreakdownAt, breakdownAt)
	}
	if !strings.Contains(st.Disk.Summary(), "Done worktrees 400 B, job logs 100 B, caches 500 B") {
		t.Errorf("summary = %q", st.Disk.Summary())
	}

	free.Store(8 << 30)
	st, err = d.Status(t.Context(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.Disk != nil {
		t.Fatalf("status still reports disk above limit: %+v", st.Disk)
	}
}
