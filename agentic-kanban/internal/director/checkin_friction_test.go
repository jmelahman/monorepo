package director

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"unicode"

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

func TestSummarizeMetaReviews(t *testing.T) {
	if got := summarizeMetaReviews(nil, 0); got != "" {
		t.Fatalf("no verdicts = %q", got)
	}
	rev := func(id int64, cat, cause string, conf float64, dup string) db.MetaReview {
		return db.MetaReview{SessionID: id, Category: cat, Cause: cause, Confidence: conf, DuplicateOf: dup}
	}
	if got, want := summarizeMetaReviews([]db.MetaReview{rev(3, "tests", "agent", 0.85, "")}, 1),
		"1 meta-review: #3 tests/agent 0.85 (kanban friction sessions)"; got != want {
		t.Fatalf("one verdict = %q, want %q", got, want)
	}
	got := summarizeMetaReviews([]db.MetaReview{
		rev(9, "spec", "spec", 0.7, ""),
		rev(8, "environment", "environment", 0.9, "ticket:fix-vendor"),
		rev(7, "tests", "agent", 0.5, "report:2"),
	}, 4)
	want := "4 meta-reviews: #9 spec/spec 0.70, #8 environment/environment 0.90 (duplicate of ticket:fix-vendor), #7 tests/agent 0.50 (duplicate of report:2), +1 more (kanban friction sessions)"
	if got != want {
		t.Fatalf("four verdicts =\n %q\nwant\n %q", got, want)
	}
}

func TestSummarizeMetaReviewsStripsControls(t *testing.T) {
	got := summarizeMetaReviews([]db.MetaReview{{
		SessionID: 3, Category: "\x1b[31mtests\x1b[0m\x07", Cause: "agent\u009b2J",
		Confidence: 0.85, DuplicateOf: "ticket:\x1b[31mfix\x1b[0m",
	}}, 1)
	if strings.ContainsFunc(got, func(r rune) bool { return unicode.IsControl(r) || (r >= 0x80 && r <= 0x9f) }) {
		t.Fatalf("summary carried control characters: %q", got)
	}
	if strings.Contains(got, "[31m") || strings.Contains(got, "2J") {
		t.Fatalf("summary carried escape payload: %q", got)
	}
	if want := "1 meta-review: #3 tests/agent 0.85 (duplicate of ticket:fix) (kanban friction sessions)"; got != want {
		t.Fatalf("summary = %q, want %q", got, want)
	}
}

func TestFormatCheckinMetaReview(t *testing.T) {
	c := Checkin{After: 30 * time.Minute, MetaReview: "1 meta-review: #3 tests/agent 0.85 (kanban friction sessions)"}
	if c.Empty() {
		t.Fatal("a check-in with only a meta-review is not empty")
	}
	if got, want := FormatCheckin(c), "[kanban] check-in: 1 meta-review: #3 tests/agent 0.85 (kanban friction sessions)"; got != want {
		t.Fatalf("FormatCheckin = %q, want %q", got, want)
	}
}

// TestCheckinTickMetaReviews drives the check-in job over a real database: a
// check-in announces a verdict once, then not again on the next check-in.
func TestCheckinTickMetaReviews(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	b, col := capacityTestBoard(t, store, "board", t.TempDir(), "", 60)
	pty := newFakePTY()
	d := New(Config{Store: store, AgentIO: pty, StateDir: t.TempDir()})
	t.Cleanup(func() { d.notices.Clear(b.ID) })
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
	tk := &db.Ticket{BoardID: b.ID, ColumnID: col.ID, Title: "trace", Slug: "trace"}
	if err := store.CreateTicket(t.Context(), tk); err != nil {
		t.Fatal(err)
	}
	sess := &db.Session{TicketID: tk.ID, Status: db.SessionStatusStopped}
	if err := store.UpsertSession(t.Context(), sess); err != nil {
		t.Fatal(err)
	}
	tick(0)
	if _, err := store.UpsertMetaReview(t.Context(), db.MetaReview{
		SessionID: sess.ID, BoardID: b.ID, TicketSlug: "trace",
		Category: "tests", RootCause: "go test looped", Evidence: []string{"r:1"},
		Cause: "agent", SuggestedFix: "Fix the test", Confidence: 0.85,
		CreatedAt: now.Add(10 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	tick(60)
	got := lines()
	if len(got) != 1 || !strings.Contains(got[0], "1 meta-review: #"+strconv.FormatInt(sess.ID, 10)+" tests/agent 0.85 (kanban friction sessions)") {
		t.Fatalf("check-in lines = %q", got)
	}
	d.notices.Clear(b.ID)
	tick(120)
	if got := lines(); strings.Contains(strings.Join(got, " "), "meta-review") {
		t.Fatalf("second check-in repeats old meta-review: %q", got)
	}
}
