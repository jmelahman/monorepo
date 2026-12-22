package director

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/usage"
)

func initNoiseBoard(t *testing.T, store *db.Store, name, repo, project string, dir board.Director) (*db.Board, map[string]db.Column) {
	t.Helper()
	b := &db.Board{Name: name, Slug: name, RepoPath: repo, ProjectDir: project, BaseBranch: "main"}
	if err := store.CreateBoard(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	if _, err := board.Init(filepath.Join(repo, project), board.Board{
		Version:  board.Version,
		Name:     name,
		Columns:  []string{"Backlog", "Doing", "Review", "Done"},
		Director: &dir,
	}); err != nil {
		t.Fatal(err)
	}
	cols, err := store.ListColumns(t.Context(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	byName := make(map[string]db.Column, len(cols))
	for _, c := range cols {
		if c.Name == "Ready" {
			var backlogID int64
			for _, other := range cols {
				if other.Name == "Backlog" {
					backlogID = other.ID
				}
			}
			if err := store.DeleteColumn(t.Context(), c.ID, backlogID); err != nil {
				t.Fatal(err)
			}
			continue
		}
		byName[c.Name] = c
	}
	return b, byName
}

// A harness limit that has already been reported is not repeated in every
// check-in; it appears beside an actionable queue stall that it helps explain.
func TestCheckinOmitsUnchangedLimitUnlessActionable(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	interval := 60
	b, cols := initNoiseBoard(t, store, "limits-quiet", t.TempDir(), "", board.Director{
		Mode:           board.ModeOperator,
		CheckinMinutes: &interval,
		MaxSessions:    2,
		WorkerHarness:  "opencode",
	})
	pty := newFakePTY()
	d := newFastNoiseDirector(t, store, pty, b.ID)

	now := time.Now()
	limits := map[string]usage.Limit{
		"opencode": {Window: "monthly", Until: now.Add(30 * 24 * time.Hour)},
	}
	d.SetUsageReader(func(context.Context) (map[string]usage.Limit, error) { return limits, nil })

	// Start notice is delivered once by ObserveLimits.
	d.ObserveLimits(t.Context(), limits)
	if got := deliverPendingLines(t, d, pty, b.ID); len(got) != 1 || !strings.Contains(got[0], "opencode limited until") {
		t.Fatalf("start limit notice = %q", got)
	}

	// Unchanged limit alone must not produce a check-in.
	d.checkinTick(t.Context(), now)
	d.checkinTick(t.Context(), now.Add(60*time.Minute))
	d.checkinTick(t.Context(), now.Add(120*time.Minute))
	if got := peekPendingLines(d, b.ID); len(got) != 0 {
		t.Fatalf("unchanged limit produced check-ins: %q", got)
	}

	// With another usable harness and a stalled queue, the check-in includes
	// the active limit beside the actionable stall.
	dir := board.Director{
		Mode:           board.ModeOperator,
		CheckinMinutes: &interval,
		MaxSessions:    2,
		HarnessLimits:  map[string]int{"codex": 1},
	}
	fs, err := board.Open(b.RepoPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.UpdateBoard(func(fb *board.Board) error {
		fb.Director = &dir
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	tk := &db.Ticket{BoardID: b.ID, ColumnID: cols["Backlog"].ID, Title: "queued work", Slug: "queued-work"}
	if err := store.CreateTicket(t.Context(), tk); err != nil {
		t.Fatal(err)
	}
	d.checkinTick(t.Context(), now.Add(121*time.Minute))
	d.checkinTick(t.Context(), now.Add(180*time.Minute))
	got := deliverPendingLines(t, d, pty, b.ID)
	if len(got) != 1 || !strings.Contains(got[0], "queue stalled") || !strings.Contains(got[0], "opencode limited until") {
		t.Fatalf("stalled queue check-in = %q, want queue stalled with opencode limit", got)
	}
}

// Idle capacity counts only slots a usable harness can actually run, and is
// sent only when idle capacity newly becomes true.
func TestFreeCapacityCountsUsableSlotsOnly(t *testing.T) {
	limits := board.Director{
		MaxSessions: 8,
		HarnessLimits: map[string]int{
			"agy":      0,
			"claude":   0,
			"opencode": 0,
			"codex":    1,
		},
	}
	c := capacitySnapshot{
		queue: QueueSource{ColumnID: 1, Name: "Backlog"},
		slots: board.NewWorkerSlots(limits.MaxSessions, limits.HarnessLimits),
	}
	if got := c.freeCapacity(limits); got != "1/1 usable slots free (codex 0/1 used)" {
		t.Fatalf("freeCapacity = %q, want %q", got, "1/1 usable slots free (codex 0/1 used)")
	}

	// Usage-limited harness is removed from usable capacity even when its
	// board cap is above zero.
	limits.HarnessLimits = map[string]int{
		"agy":      0,
		"claude":   0,
		"opencode": 0,
		"codex":    2,
	}
	eff := EffectiveLimits(limits, map[string]usage.Limit{
		"codex": {Window: "weekly", Until: time.Now().Add(time.Hour)},
	})
	c.slots = board.NewWorkerSlots(eff.MaxSessions, eff.HarnessLimits)
	if got := c.freeCapacity(eff); got != "" {
		t.Fatalf("all harnesses capped or limited, freeCapacity = %q, want empty", got)
	}
}

func TestIdleCapacitySentOnlyWhenNewlyTrue(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	interval := 60
	b, cols := initNoiseBoard(t, store, "idle-edge", t.TempDir(), "", board.Director{
		Mode:           board.ModeOperator,
		CheckinMinutes: &interval,
		MaxSessions:    8,
		HarnessLimits: map[string]int{
			"agy":      0,
			"claude":   0,
			"opencode": 0,
			"codex":    1,
		},
	})
	pty := newFakePTY()
	d := newFastNoiseDirector(t, store, pty, b.ID)

	now := time.Now()
	d.checkinTick(t.Context(), now)
	d.checkinTick(t.Context(), now.Add(60*time.Minute))
	got := deliverPendingLines(t, d, pty, b.ID)
	if len(got) != 1 || !strings.Contains(got[0], "1/1 usable slots free (codex 0/1 used)") {
		t.Fatalf("first idle check-in = %q", got)
	}

	// Still idle on the next hourly check-in: nothing new to report.
	d.checkinTick(t.Context(), now.Add(120*time.Minute))
	if got := peekPendingLines(d, b.ID); len(got) != 0 {
		t.Fatalf("repeated idle check-in = %q, want none", got)
	}

	// Queue gets a ticket (clearing idle capacity), then empties again.
	tk := &db.Ticket{BoardID: b.ID, ColumnID: cols["Backlog"].ID, Title: "task", Slug: "task"}
	if err := store.CreateTicket(t.Context(), tk); err != nil {
		t.Fatal(err)
	}
	d.checkinTick(t.Context(), now.Add(125*time.Minute))
	if err := store.MoveTicket(t.Context(), tk.ID, cols["Done"].ID, 0); err != nil {
		t.Fatal(err)
	}
	d.checkinTick(t.Context(), now.Add(180*time.Minute))
	got = deliverPendingLines(t, d, pty, b.ID)
	if len(got) != 1 || !strings.Contains(got[0], "idle capacity:") {
		t.Fatalf("newly idle again check-in = %q, want idle capacity", got)
	}
}

// Long-running workers and idle tickets already reported are suppressed until
// their state changes or checkinRepeatInterval (4 hours) passes.
func TestCheckinRepeatsUnchangedEntriesAfterFourHours(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	interval := 60
	after := 30
	b, cols := initNoiseBoard(t, store, "repeat", t.TempDir(), "", board.Director{
		Mode:                board.ModeOperator,
		CheckinMinutes:      &interval,
		CheckinAfterMinutes: after,
		MaxSessions:         1,
		WorkerHarness:       "codex",
		HarnessLimits:       map[string]int{"codex": 0}, // suppress idle capacity
	})
	pty := newFakePTY()
	d := newFastNoiseDirector(t, store, pty, b.ID)

	base := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	stopped := base.Unix()
	tk := &db.Ticket{BoardID: b.ID, ColumnID: cols["Review"].ID, Title: "idle task", Slug: "idle-task"}
	if err := store.CreateTicket(t.Context(), tk); err != nil {
		t.Fatal(err)
	}
	sess := &db.Session{TicketID: tk.ID, Status: db.SessionStatusStopped, StoppedAt: &stopped}
	if err := store.UpsertSession(t.Context(), sess); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	d.checkinTick(t.Context(), now)
	// First due check-in (1h): reported.
	d.checkinTick(t.Context(), now.Add(60*time.Minute))
	got := deliverPendingLines(t, d, pty, b.ID)
	if len(got) != 1 || !strings.Contains(got[0], "idle-task") || !strings.Contains(got[0], "(Review, stopped") {
		t.Fatalf("1h check-in = %q", got)
	}
	// 2h, 3h, 4h (1h, 2h, 3h since reported): suppressed.
	for _, m := range []int{120, 180, 240} {
		d.checkinTick(t.Context(), now.Add(time.Duration(m)*time.Minute))
		if got := peekPendingLines(d, b.ID); len(got) != 0 {
			t.Fatalf("%dm check-in repeated unchanged ticket: %q", m, got)
		}
	}
	// 5h (4h since reported): repeated.
	d.checkinTick(t.Context(), now.Add(300*time.Minute))
	got = deliverPendingLines(t, d, pty, b.ID)
	if len(got) != 1 || !strings.Contains(got[0], "idle-task") {
		t.Fatalf("5h check-in = %q, want repeat after 4h", got)
	}

	// Column change (Review -> Doing) reports immediately on the next check-in.
	if err := store.MoveTicket(t.Context(), tk.ID, cols["Doing"].ID, 0); err != nil {
		t.Fatal(err)
	}
	d.checkinTick(t.Context(), now.Add(360*time.Minute))
	got = deliverPendingLines(t, d, pty, b.ID)
	if len(got) != 1 || !strings.Contains(got[0], "(Doing, stopped") {
		t.Fatalf("changed column check-in = %q, want Doing", got)
	}
	// Unchanged again at 7h: suppressed.
	d.checkinTick(t.Context(), now.Add(420*time.Minute))
	if got := peekPendingLines(d, b.ID); len(got) != 0 {
		t.Fatalf("7h check-in repeated unchanged Doing ticket: %q", got)
	}
}

// Boards managed by the same director align to its check-in clock and send one
// combined message per tick even when the second board joins minutes later.
func TestCheckinCombinesBoardsForSameDirector(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	root := t.TempDir()
	interval := 60
	after := 30
	dir := board.Director{
		Mode:                board.ModeOperator,
		CheckinMinutes:      &interval,
		CheckinAfterMinutes: after,
		MaxSessions:         1,
		WorkerHarness:       "codex",
		HarnessLimits:       map[string]int{"codex": 0}, // suppress idle capacity
	}
	parent, parentCols := initNoiseBoard(t, store, "root", root, "", dir)
	stopped := time.Now().Add(-2 * time.Hour).Unix()
	t1 := &db.Ticket{BoardID: parent.ID, ColumnID: parentCols["Review"].ID, Title: "root task", Slug: "root-task"}
	if err := store.CreateTicket(t.Context(), t1); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertSession(t.Context(), &db.Session{TicketID: t1.ID, Status: db.SessionStatusStopped, StoppedAt: &stopped}); err != nil {
		t.Fatal(err)
	}

	pty := newFakePTY()
	d := New(Config{Store: store, AgentIO: pty, StateDir: t.TempDir()})
	t.Cleanup(func() { d.notices.Clear(parent.ID) })
	// Only parent's director runs; sub falls through to parent.
	pty.set(parent.ID, session.AgentActivity{Running: true, UserTyping: true})

	// Sub board joins 10 minutes after parent; it should align to parent's
	// clock and fire together in one message at +60m.
	now := time.Now()
	d.checkinTick(t.Context(), now)

	sub, subCols := initNoiseBoard(t, store, "sub", root, "sub", dir)
	t2 := &db.Ticket{BoardID: sub.ID, ColumnID: subCols["Doing"].ID, Title: "sub task", Slug: "sub-task"}
	if err := store.CreateTicket(t.Context(), t2); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertSession(t.Context(), &db.Session{TicketID: t2.ID, Status: db.SessionStatusStopped, StoppedAt: &stopped}); err != nil {
		t.Fatal(err)
	}
	d.checkinTick(t.Context(), now.Add(10*time.Minute))
	if got := peekPendingLines(d, parent.ID); len(got) != 0 {
		t.Fatalf("unexpected early check-in at +10m: %q", got)
	}

	d.checkinTick(t.Context(), now.Add(60*time.Minute))
	got := peekPendingLines(d, parent.ID)
	if len(got) != 1 {
		t.Fatalf("expected 1 combined check-in line, got %d: %q", len(got), got)
	}
	line := got[0]
	for _, want := range []string{"[kanban] check-in:", "(root)", "root-task", "(sub)", "sub-task"} {
		if !strings.Contains(line, want) {
			t.Errorf("combined check-in missing %q: %q", want, line)
		}
	}
	if strings.ContainsAny(line, "\n\r\t") {
		t.Errorf("combined check-in is not single-line: %q", line)
	}
}

func TestFilterCheckinVerdictsAndPruning(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	entry := func(id int64, slug, verdict string, conf float64, scored bool) CheckinEntry {
		return CheckinEntry{
			SessionID: id, Slug: slug, Column: "Doing", Harness: "opencode",
			State: session.ActivityWorking, For: time.Hour,
			Verdict: verdict, Confidence: conf, Scored: scored,
		}
	}

	// First report: both entries kept.
	c, rep := filterCheckin(t0, nil, Checkin{
		After:   30 * time.Minute,
		Running: []CheckinEntry{entry(1, "a", "progressing", 0.9, true), entry(2, "b", "looping", 0.8, true)},
	}, true, 0.8)
	if len(c.Running) != 2 || c.AllProgressing {
		t.Fatalf("initial = %+v", c)
	}

	// 1h later: "a" unchanged progressing, "b" scorer failed open -> both suppressed.
	c, rep = filterCheckin(t0.Add(time.Hour), rep, Checkin{
		After:   30 * time.Minute,
		Running: []CheckinEntry{entry(1, "a", "progressing", 0.92, true), entry(2, "b", "", 0, false)},
	}, true, 0.8)
	if len(c.Running) != 0 {
		t.Fatalf("unchanged/failed-open should be suppressed: %+v", c)
	}

	// 2h later: "a" flips to looping -> reported; "b" still looping -> suppressed.
	c, rep = filterCheckin(t0.Add(2*time.Hour), rep, Checkin{
		After:   30 * time.Minute,
		Running: []CheckinEntry{entry(1, "a", "looping", 0.85, true), entry(2, "b", "looping", 0.82, true)},
	}, true, 0.8)
	if len(c.Running) != 1 || c.Running[0].Slug != "a" {
		t.Fatalf("verdict flip = %+v, want only a", c.Running)
	}

	// "b" drops out, then returns -> reported immediately even before 4h.
	_, rep = filterCheckin(t0.Add(3*time.Hour), rep, Checkin{
		After:   30 * time.Minute,
		Running: []CheckinEntry{entry(1, "a", "looping", 0.85, true)},
	}, true, 0.8)
	c, _ = filterCheckin(t0.Add(3*time.Hour+time.Minute), rep, Checkin{
		After:   30 * time.Minute,
		Running: []CheckinEntry{entry(1, "a", "looping", 0.85, true), entry(2, "b", "progressing", 0.95, true)},
	}, true, 0.8)
	if len(c.Running) != 1 || c.Running[0].Slug != "b" || !c.AllProgressing {
		t.Fatalf("returned entry = %+v, want only b with AllProgressing=true", c)
	}
}

func newFastNoiseDirector(t *testing.T, store *db.Store, pty *fakePTY, boardID int64) *Director {
	t.Helper()
	d := New(Config{Store: store, AgentIO: pty, StateDir: t.TempDir()})
	d.notices.quietWindow, d.notices.inputQuietWindow, d.notices.pollInterval = 0, 0, time.Millisecond
	t.Cleanup(func() { d.notices.Clear(boardID) })
	pty.set(boardID, session.AgentActivity{Running: true, UserTyping: true})
	return d
}

func deliverPendingLines(t *testing.T, d *Director, pty *fakePTY, boardID int64) []string {
	t.Helper()
	before := len(pty.received(boardID))
	pty.set(boardID, session.AgentActivity{Running: true, HasOutput: true, LastOutput: time.Now().Add(-time.Minute)})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if d.notices.Pending(boardID) == 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if n := d.notices.Pending(boardID); n != 0 {
		t.Fatalf("still %d pending notices after delivery wait", n)
	}
	pty.set(boardID, session.AgentActivity{Running: true, UserTyping: true})
	return pty.received(boardID)[before:]
}

func peekPendingLines(d *Director, boardID int64) []string {
	d.notices.mu.Lock()
	defer d.notices.mu.Unlock()
	var lines []string
	if target := d.notices.targets[ptyID(boardID)]; target != nil {
		for _, item := range target.items {
			lines = append(lines, item.line)
		}
	}
	return lines
}

// Test (1): A director busy across two check-in intervals must still receive
// the first check-in's entries instead of having the second overwrite them.
func TestCheckinBusyAcrossTwoIntervalsDoesNotLoseFirst(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	interval := 60
	after := 30
	b, cols := initNoiseBoard(t, store, "busy", t.TempDir(), "", board.Director{
		Mode:                board.ModeOperator,
		CheckinMinutes:      &interval,
		CheckinAfterMinutes: after,
		MaxSessions:         1,
		WorkerHarness:       "codex",
		HarnessLimits:       map[string]int{"codex": 0}, // suppress idle capacity
	})
	stopped := time.Now().Add(-2 * time.Hour).Unix()
	t1 := &db.Ticket{BoardID: b.ID, ColumnID: cols["Review"].ID, Title: "first task", Slug: "first-task"}
	if err := store.CreateTicket(t.Context(), t1); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertSession(t.Context(), &db.Session{TicketID: t1.ID, Status: db.SessionStatusStopped, StoppedAt: &stopped}); err != nil {
		t.Fatal(err)
	}

	pty := newFakePTY()
	d := newFastNoiseDirector(t, store, pty, b.ID)
	now := time.Now()
	d.checkinTick(t.Context(), now)

	// First check-in is queued while director stays busy.
	d.checkinTick(t.Context(), now.Add(60*time.Minute))
	if got := peekPendingLines(d, b.ID); len(got) != 1 || !strings.Contains(got[0], "first-task") {
		t.Fatalf("first pending check-in = %q", got)
	}

	// Ticket A moves out; ticket B becomes idle; friction arrives.
	if err := store.MoveTicket(t.Context(), t1.ID, cols["Done"].ID, 0); err != nil {
		t.Fatal(err)
	}
	t2 := &db.Ticket{BoardID: b.ID, ColumnID: cols["Doing"].ID, Title: "second task", Slug: "second-task"}
	if err := store.CreateTicket(t.Context(), t2); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertSession(t.Context(), &db.Session{TicketID: t2.ID, Status: db.SessionStatusStopped, StoppedAt: &stopped}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddFrictionReport(t.Context(), db.FrictionReport{
		BoardID: b.ID, Category: "tooling", Minutes: 10, Text: "slow", CreatedAt: now.Add(70 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	// Second interval fires while the first check-in is still pending: it must
	// not overwrite the first pending line.
	d.checkinTick(t.Context(), now.Add(120*time.Minute))
	first := deliverPendingLines(t, d, pty, b.ID)
	if len(first) != 1 || !strings.Contains(first[0], "first-task") {
		t.Fatalf("delivered first check-in = %q, want first-task preserved", first)
	}

	// Next tick after delivery builds a fresh check-in with the second task
	// and friction report.
	d.checkinTick(t.Context(), now.Add(121*time.Minute))
	second := deliverPendingLines(t, d, pty, b.ID)
	if len(second) != 1 || !strings.Contains(second[0], "second-task") || !strings.Contains(second[0], "1 friction report") {
		t.Fatalf("delivered second check-in = %q, want second-task and friction report", second)
	}
}

// Test (2): Two boards with different check-in intervals sharing one director
// must not overwrite each other's pending check-ins.
func TestCheckinDifferentIntervalsSameDirectorPreservesBoth(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	root := t.TempDir()
	after := 30
	slowInterval := 60
	fastInterval := 30
	parent, parentCols := initNoiseBoard(t, store, "slow", root, "", board.Director{
		Mode:                board.ModeOperator,
		CheckinMinutes:      &slowInterval,
		CheckinAfterMinutes: after,
		MaxSessions:         1,
		WorkerHarness:       "codex",
		HarnessLimits:       map[string]int{"codex": 0},
	})
	sub, subCols := initNoiseBoard(t, store, "fast", root, "fast", board.Director{
		Mode:                board.ModeOperator,
		CheckinMinutes:      &fastInterval,
		CheckinAfterMinutes: after,
		MaxSessions:         1,
		WorkerHarness:       "codex",
		HarnessLimits:       map[string]int{"codex": 0},
	})
	stopped := time.Now().Add(-2 * time.Hour).Unix()
	tSlow := &db.Ticket{BoardID: parent.ID, ColumnID: parentCols["Review"].ID, Title: "slow task", Slug: "slow-task"}
	if err := store.CreateTicket(t.Context(), tSlow); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertSession(t.Context(), &db.Session{TicketID: tSlow.ID, Status: db.SessionStatusStopped, StoppedAt: &stopped}); err != nil {
		t.Fatal(err)
	}
	tFast := &db.Ticket{BoardID: sub.ID, ColumnID: subCols["Doing"].ID, Title: "fast task", Slug: "fast-task"}
	if err := store.CreateTicket(t.Context(), tFast); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertSession(t.Context(), &db.Session{TicketID: tFast.ID, Status: db.SessionStatusStopped, StoppedAt: &stopped}); err != nil {
		t.Fatal(err)
	}

	pty := newFakePTY()
	d := newFastNoiseDirector(t, store, pty, parent.ID)
	now := time.Now()
	d.checkinTick(t.Context(), now)

	// At +30m, fast board fires while director stays busy.
	d.checkinTick(t.Context(), now.Add(30*time.Minute))
	if got := peekPendingLines(d, parent.ID); len(got) != 1 || !strings.Contains(got[0], "fast-task") {
		t.Fatalf("pending at +30m = %q, want fast-task", got)
	}

	// At +60m, slow board is due while fast board's check-in is still pending:
	// fast-task must not be overwritten.
	d.checkinTick(t.Context(), now.Add(60*time.Minute))
	first := deliverPendingLines(t, d, pty, parent.ID)
	if len(first) != 1 || !strings.Contains(first[0], "fast-task") {
		t.Fatalf("first delivered = %q, want fast-task preserved", first)
	}

	// Next tick after delivery delivers slow board's check-in.
	d.checkinTick(t.Context(), now.Add(61*time.Minute))
	second := deliverPendingLines(t, d, pty, parent.ID)
	if len(second) != 1 || !strings.Contains(second[0], "slow-task") {
		t.Fatalf("second delivered = %q, want slow-task", second)
	}
}

// Test (3): A pending check-in dropped by Clear is rolled back so its entries,
// idle capacity warning, and friction report are sent again when the director returns.
func TestCheckinDroppedByClearIsReportedAgain(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	interval := 60
	after := 30
	b, cols := initNoiseBoard(t, store, "cleared", t.TempDir(), "", board.Director{
		Mode:                board.ModeOperator,
		CheckinMinutes:      &interval,
		CheckinAfterMinutes: after,
		MaxSessions:         2,
		HarnessLimits:       map[string]int{"codex": 1},
	})
	stopped := time.Now().Add(-2 * time.Hour).Unix()
	tk := &db.Ticket{BoardID: b.ID, ColumnID: cols["Review"].ID, Title: "dropped task", Slug: "dropped-task"}
	if err := store.CreateTicket(t.Context(), tk); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertSession(t.Context(), &db.Session{TicketID: tk.ID, Status: db.SessionStatusStopped, StoppedAt: &stopped}); err != nil {
		t.Fatal(err)
	}

	pty := newFakePTY()
	d := newFastNoiseDirector(t, store, pty, b.ID)
	now := time.Now()
	d.checkinTick(t.Context(), now)
	if _, err := store.AddFrictionReport(t.Context(), db.FrictionReport{
		BoardID: b.ID, Category: "tests", Minutes: 5, Text: "flake", CreatedAt: now.Add(10 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	// Check-in is queued while director is busy, then dropped by Clear (e.g. restart).
	d.checkinTick(t.Context(), now.Add(60*time.Minute))
	pending := peekPendingLines(d, b.ID)
	if len(pending) != 1 || !strings.Contains(pending[0], "dropped-task") || !strings.Contains(pending[0], "idle capacity:") || !strings.Contains(pending[0], "1 friction report") {
		t.Fatalf("pending check-in = %q", pending)
	}
	d.notices.Clear(b.ID)

	// Director returns: next tick must rebuild and deliver everything that was dropped.
	d.checkinTick(t.Context(), now.Add(61*time.Minute))
	got := deliverPendingLines(t, d, pty, b.ID)
	if len(got) != 1 {
		t.Fatalf("after Clear check-ins = %q, want 1", got)
	}
	for _, want := range []string{"dropped-task", "idle capacity:", "1 friction report"} {
		if !strings.Contains(got[0], want) {
			t.Errorf("after Clear check-in missing %q: %q", want, got[0])
		}
	}
}

// A finish-triggered idle-capacity notice dropped by Clear rolls back its
// flag and cooldown so the next finish sends it again.
func TestIdleCapacityFinishDroppedByClearIsReportedAgain(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	interval := 60
	b, _ := initNoiseBoard(t, store, "finish-clear", t.TempDir(), "", board.Director{
		Mode:           board.ModeOperator,
		CheckinMinutes: &interval,
		MaxSessions:    2,
		HarnessLimits:  map[string]int{"codex": 1},
	})
	pty := newFakePTY()
	d := newFastNoiseDirector(t, store, pty, b.ID)
	if !d.NotifyWorker(t.Context(), b.ID, WorkerNotice{SessionID: 1, State: "finished"}) {
		t.Fatal("finish not queued")
	}
	if got := peekPendingLines(d, b.ID); len(got) != 2 || !strings.Contains(got[1], "idle capacity:") {
		t.Fatalf("pending notices = %q, want finish + idle capacity", got)
	}
	d.notices.Clear(b.ID)

	if !d.NotifyWorker(t.Context(), b.ID, WorkerNotice{SessionID: 2, State: "finished"}) {
		t.Fatal("second finish not queued")
	}
	got := deliverPendingLines(t, d, pty, b.ID)
	if len(got) != 2 || !strings.Contains(got[1], "idle capacity:") {
		t.Fatalf("after Clear notices = %q, want finish + idle capacity again", got)
	}
}
