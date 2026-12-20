package director

import (
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/session"
)

func TestSummarizeFriction(t *testing.T) {
	if got := summarizeFriction(nil); got != "" {
		t.Fatalf("no reports = %q", got)
	}
	r := func(cat string, minutes int) db.FrictionReport {
		return db.FrictionReport{Category: cat, Minutes: minutes}
	}
	if got, want := summarizeFriction([]db.FrictionReport{r("spec", 0)}), "1 friction report: spec 1 (kanban friction list)"; got != want {
		t.Fatalf("one report = %q, want %q", got, want)
	}
	got := summarizeFriction([]db.FrictionReport{
		r("tests", 5), r("tooling", 10), r("tooling", 75), r("tests", 0),
		r("flaky", 0), r("permissions", 3), r("tests", 1),
	})
	want := "7 friction reports: tests 3 (6m), tooling 2 (1h25m), permissions 1 (3m), +1 more (kanban friction list)"
	if got != want {
		t.Fatalf("summary =\n %q\nwant\n %q", got, want)
	}
}

func TestFormatCheckinFriction(t *testing.T) {
	c := Checkin{After: 30 * time.Minute, Friction: "2 friction reports: tooling 2 (kanban friction list)"}
	if c.Empty() {
		t.Fatal("a check-in with only friction is not empty")
	}
	if got, want := FormatCheckin(c), "[kanban] check-in: 2 friction reports: tooling 2 (kanban friction list)"; got != want {
		t.Fatalf("FormatCheckin = %q, want %q", got, want)
	}
}

// TestCheckinTickFriction drives the check-in job over a real database: a
// check-in counts only the friction reported on its board since the last
// one.
func TestCheckinTickFriction(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	b, col := capacityTestBoard(t, store, "board", t.TempDir(), "", 60)
	other, _ := capacityTestBoard(t, store, "other", t.TempDir(), "", 60)
	pty := newFakePTY()
	d := New(Config{Store: store, AgentIO: pty, StateDir: t.TempDir()})
	t.Cleanup(func() { d.notices.Clear(b.ID); d.notices.Clear(other.ID) })
	pty.set(b.ID, session.AgentActivity{Running: true, UserTyping: true})
	now := time.Now()
	tick := func(m int) { d.checkinTick(t.Context(), now.Add(time.Duration(m)*time.Minute)) }
	lines := func() []string {
		d.notices.mu.Lock()
		defer d.notices.mu.Unlock()
		var out []string
		if target := d.notices.targets[ptyID(b.ID)]; target != nil {
			for _, item := range target.items {
				out = append(out, item.line)
			}
		}
		return out
	}
	report := func(boardID int64, cat string, minutes int, at time.Time) {
		t.Helper()
		if _, err := store.AddFrictionReport(t.Context(), db.FrictionReport{BoardID: boardID, Category: cat, Minutes: minutes, Text: "x", CreatedAt: at}); err != nil {
			t.Fatal(err)
		}
	}

	report(b.ID, "spec", 0, now.Add(-time.Hour)) // before the clock started
	tick(0)
	report(b.ID, "tooling", 12, now.Add(10*time.Minute))
	report(b.ID, "tooling", 3, now.Add(20*time.Minute))
	report(other.ID, "tests", 0, now.Add(20*time.Minute))
	tk := &db.Ticket{BoardID: b.ID, ColumnID: col.ID, Title: "trace", Slug: "trace"}
	if err := store.CreateTicket(t.Context(), tk); err != nil {
		t.Fatal(err)
	}
	sess := &db.Session{TicketID: tk.ID, Status: db.SessionStatusStopped}
	if err := store.UpsertSession(t.Context(), sess); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpsertSessionFriction(t.Context(), db.SessionFriction{SessionID: sess.ID, BoardID: b.ID, Score: 53, Flagged: true, AnalyzedAt: now.Add(30 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	tick(60)
	got := lines()
	if len(got) != 1 || !strings.Contains(got[0], "newly flagged: #1 (53)") || !strings.Contains(got[0], "2 friction reports: tooling 2 (15m) (kanban friction list)") {
		t.Fatalf("check-in lines = %q", got)
	}
	d.notices.Clear(b.ID)
	tick(120)
	if got := lines(); strings.Contains(strings.Join(got, " "), "friction") {
		t.Fatalf("second check-in repeats old friction: %q", got)
	}
}
