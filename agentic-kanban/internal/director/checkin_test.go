package director

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/systemone"
)

var checkinNow = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

func ago(d time.Duration) time.Time { return checkinNow.Add(-d) }

func TestSelectCheckin(t *testing.T) {
	after := 30 * time.Minute
	tickets := []checkinTicket{
		// Running long enough, in any column.
		{Slug: "long", Column: "Doing", SessionID: 17, Harness: "opencode", Live: true, Activity: session.ActivityWorking, WorkingSince: ago(82 * time.Minute), LastOutput: ago(time.Minute)},
		{Slug: "longer", Column: "Ready", SessionID: 3, Live: true, Activity: session.ActivityWorking, WorkingSince: ago(2 * time.Hour)},
		// Exactly at the threshold counts.
		{Slug: "edge", Column: "Doing", SessionID: 4, Live: true, Activity: session.ActivityWorking, WorkingSince: ago(after)},
		// Working, but not long enough.
		{Slug: "fresh", Column: "Doing", SessionID: 5, Live: true, Activity: session.ActivityWorking, WorkingSince: ago(29 * time.Minute)},
		// Working with no clock yet is never listed.
		{Slug: "unclocked", Column: "Doing", SessionID: 6, Live: true, Activity: session.ActivityWorking},
		// Idle in Review/Doing, each state.
		{Slug: "waiting", Column: "Review", SessionID: 9, Live: true, Activity: session.ActivityWaitingForInput, IdleSince: ago(70 * time.Minute)},
		{Slug: "blocked", Column: "doing", SessionID: 10, Live: true, Activity: session.ActivityPromptBlocked, IdleSince: ago(40 * time.Minute)},
		{Slug: "stopped", Column: "Review", SessionID: 11, Activity: session.ActivityExited, IdleSince: ago(3 * time.Hour)},
		{Slug: "orphan", Column: "Doing", IdleSince: ago(time.Hour)},
		// Idle, but not long enough, or with an unknown idle time.
		{Slug: "recent", Column: "Review", SessionID: 12, Activity: session.ActivityExited, IdleSince: ago(10 * time.Minute)},
		{Slug: "unknown", Column: "Review", SessionID: 13, Activity: session.ActivityExited},
		// Auto-review running: not idle.
		{Slug: "reviewing", Column: "Doing", SessionID: 14, Activity: session.ActivityReviewing, IdleSince: ago(time.Hour)},
		// Idle outside Review/Doing.
		{Slug: "backlog", Column: "Backlog", IdleSince: ago(48 * time.Hour)},
		{Slug: "done", Column: "Done", SessionID: 15, Activity: session.ActivityExited, IdleSince: ago(48 * time.Hour)},
	}
	c := selectCheckin(checkinNow, after, tickets)

	if got, want := slugs(c.Running), "longer,long,edge"; got != want {
		t.Errorf("running = %s; want %s", got, want)
	}
	if got, want := slugs(c.Idle), "stopped,waiting,orphan,blocked"; got != want {
		t.Errorf("idle = %s; want %s", got, want)
	}
	long := c.Running[1]
	if long.For != 82*time.Minute || long.SinceOutput != time.Minute || long.State != session.ActivityWorking || long.SessionID != 17 {
		t.Errorf("long entry = %+v", long)
	}
	states := map[string]string{}
	for _, e := range c.Idle {
		states[e.Slug] = e.State
	}
	want := map[string]string{"waiting": checkinWaiting, "blocked": checkinBlocked, "stopped": checkinStopped, "orphan": checkinNoWorker}
	for slug, st := range want {
		if states[slug] != st {
			t.Errorf("%s state = %q; want %q", slug, states[slug], st)
		}
	}
}

func TestSelectCheckinTiesSortBySlug(t *testing.T) {
	since := ago(time.Hour)
	c := selectCheckin(checkinNow, 30*time.Minute, []checkinTicket{
		{Slug: "b", SessionID: 2, Live: true, Activity: session.ActivityWorking, WorkingSince: since},
		{Slug: "a", SessionID: 1, Live: true, Activity: session.ActivityWorking, WorkingSince: since},
	})
	if got := slugs(c.Running); got != "a,b" {
		t.Errorf("running = %s; want a,b", got)
	}
	if !selectCheckin(checkinNow, time.Hour, nil).Empty() {
		t.Error("no tickets should select nothing")
	}
}

func slugs(es []CheckinEntry) string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.Slug
	}
	return strings.Join(out, ",")
}

func TestFormatCheckin(t *testing.T) {
	c := Checkin{
		After: 30 * time.Minute,
		Running: []CheckinEntry{
			{SessionID: 947, Slug: "fix-bug", Harness: "opencode", For: 82 * time.Minute, Verdict: "waiting_for_input", Confidence: 0.82, Scored: true},
			{SessionID: 3, Slug: "plain", Harness: "claude", For: 45 * time.Minute},
		},
		Idle: []CheckinEntry{
			{SessionID: 9, Slug: "docs", Column: "Review", State: checkinWaiting, For: 70 * time.Minute},
			{Slug: "orphan", Column: "Doing", State: checkinNoWorker, For: 26 * time.Hour},
		},
	}
	want := "[kanban] check-in: 2 running over 30m: fix-bug #947 (1h22m, opencode) — likely waiting for input 0.82; plain #3 (45m, claude)" +
		" · 2 idle in Review/Doing: docs #9 (Review, waiting 1h10m); orphan (Doing, no worker 26h00m)"
	if got := FormatCheckin(c); got != want {
		t.Errorf("FormatCheckin =\n%q\nwant\n%q", got, want)
	}

	c.Board = "sub\nboard"
	c.Idle = nil
	c.Running[0].Verdict, c.Running[0].Confidence = "progressing", 0.95
	c.Running[1].Verdict, c.Running[1].Confidence, c.Running[1].Scored = "progressing", 0.9, true
	c.AllProgressing = true
	want = "[kanban] check-in (sub board): 2 running over 30m, all progressing: fix-bug #947 (1h22m); plain #3 (45m)"
	if got := FormatCheckin(c); got != want {
		t.Errorf("terse FormatCheckin =\n%q\nwant\n%q", got, want)
	}
}

func TestFormatCheckinCapsEntriesAndStaysOneLine(t *testing.T) {
	c := Checkin{After: time.Hour}
	for i := range maxCheckinEntries + 3 {
		c.Idle = append(c.Idle, CheckinEntry{Slug: "t\tx", SessionID: int64(i + 1), Column: "Doing", State: checkinStopped, For: 2 * time.Hour})
	}
	got := FormatCheckin(c)
	if !strings.HasPrefix(got, "[kanban] check-in: 11 idle in Review/Doing: t x #1 (Doing, stopped 2h00m)") {
		t.Errorf("line = %q", got)
	}
	if !strings.HasSuffix(got, "; +3 more") {
		t.Errorf("line should end with the overflow count: %q", got)
	}
	if strings.ContainsAny(got, "\n\r\t") {
		t.Errorf("line is not single-line: %q", got)
	}
	if got := FormatCheckin(Checkin{After: 30 * time.Minute}); got != "[kanban] check-in: nothing running over 30m" {
		t.Errorf("empty = %q", got)
	}
}

func TestFormatCheckinDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0:                            "0m",
		-time.Minute:                 "0m",
		59*time.Second + time.Minute: "1m",
		59 * time.Minute:             "59m",
		time.Hour:                    "1h00m",
		82 * time.Minute:             "1h22m",
		25*time.Hour + 5*time.Minute: "25h05m",
	} {
		if got := formatCheckinDuration(d); got != want {
			t.Errorf("formatCheckinDuration(%s) = %q; want %q", d, got, want)
		}
	}
}

// fakeAsker answers the check-in question per slug found in the state.
type fakeAsker struct {
	mu      sync.Mutex
	answers map[string]systemone.Answer
	errs    map[string]error
	states  []string
	qs      [][]systemone.Question
}

func (f *fakeAsker) Ask(_ context.Context, state string, qs []systemone.Question) (systemone.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.states = append(f.states, state)
	f.qs = append(f.qs, qs)
	for slug, err := range f.errs {
		if strings.Contains(state, "slug: "+slug+"\n") {
			return nil, err
		}
	}
	for slug, a := range f.answers {
		if strings.Contains(state, "slug: "+slug+"\n") {
			return systemone.Result{"worker_state": a}, nil
		}
	}
	return systemone.Result{}, nil
}

func choice(label string, conf float64) systemone.Answer {
	return systemone.Answer{Type: systemone.KindChoice, Choice: label, Confidence: conf}
}

func runningCheckin(slugs ...string) Checkin {
	c := Checkin{After: 30 * time.Minute}
	for i, s := range slugs {
		c.Running = append(c.Running, CheckinEntry{SessionID: int64(i + 1), Slug: s, Harness: "opencode", For: time.Hour, SinceOutput: 20 * time.Minute, State: session.ActivityWorking})
	}
	return c
}

func TestAnnotateCheckin(t *testing.T) {
	asker := &fakeAsker{
		answers: map[string]systemone.Answer{
			"stuck":   choice("looping", 0.7),
			"moving":  choice("progressing", 0.95),
			"bogus":   choice("dancing", 0.9),
			"badconf": choice("progressing", 1.5),
		},
		errs: map[string]error{"down": errors.New("model unreachable")},
	}
	screens := map[int64][]string{1: {"$ go test ./...", "FAIL", "$ go test ./...", "FAIL"}}
	in := runningCheckin("stuck", "moving", "bogus", "badconf", "down")
	c := annotateCheckin(context.Background(), asker, 1, in, func(id int64) []string { return screens[id] }, 0.8)

	if in.Running[0].Scored {
		t.Error("annotateCheckin mutated its input")
	}
	if got := slugs(c.Running); got != "stuck,moving,bogus,badconf,down" {
		t.Errorf("annotation changed the selection: %s", got)
	}
	scored := map[string]CheckinEntry{}
	for _, e := range c.Running {
		scored[e.Slug] = e
	}
	if e := scored["stuck"]; !e.Scored || e.Verdict != "looping" || e.Confidence != 0.7 {
		t.Errorf("stuck = %+v", e)
	}
	if e := scored["moving"]; !e.Scored || e.Verdict != "progressing" {
		t.Errorf("moving = %+v", e)
	}
	for _, slug := range []string{"bogus", "badconf", "down"} {
		if scored[slug].Scored {
			t.Errorf("%s should fail open unscored: %+v", slug, scored[slug])
		}
	}
	if c.AllProgressing {
		t.Error("AllProgressing with a looping worker")
	}
	if len(asker.states) != 5 {
		t.Fatalf("asked %d times; want 5", len(asker.states))
	}
	st := asker.states[0]
	for _, want := range []string{"slug: stuck\n", "worker-harness: opencode\n", "working-for: 1h00m\n", "since-last-output: 20m\n", "screen-tail:\n$ go test ./...\nFAIL\n"} {
		if !strings.Contains(st, want) {
			t.Errorf("state missing %q:\n%s", want, st)
		}
	}
	q := asker.qs[0]
	if len(q) != 1 || q[0].ID != "worker_state" || q[0].Type != systemone.KindChoice || len(q[0].Options) != len(checkinVerdictText) {
		t.Errorf("questions = %+v", q)
	}
	line := FormatCheckin(c)
	if !strings.Contains(line, "stuck #1 (1h00m, opencode) — likely looping or stuck 0.70") ||
		!strings.Contains(line, "bogus #3 (1h00m, opencode); ") {
		t.Errorf("annotated line = %q", line)
	}
}

func TestAnnotateCheckinAllProgressing(t *testing.T) {
	asker := &fakeAsker{answers: map[string]systemone.Answer{
		"a": choice("progressing", 0.9),
		"b": choice("progressing", 0.85),
	}}
	c := annotateCheckin(context.Background(), asker, 1, runningCheckin("a", "b"), nil, 0.8)
	if !c.AllProgressing {
		t.Fatal("every worker progressing above the threshold should be terse")
	}
	if got := FormatCheckin(c); got != "[kanban] check-in: 2 running over 30m, all progressing: a #1 (1h00m); b #2 (1h00m)" {
		t.Errorf("terse line = %q", got)
	}
	// Below the configured threshold the full line goes out.
	c = annotateCheckin(context.Background(), asker, 1, runningCheckin("a", "b"), nil, 0.88)
	if c.AllProgressing {
		t.Error("0.85 is below the 0.88 threshold")
	}
	if got := FormatCheckin(c); !strings.Contains(got, "b #2 (1h00m, opencode) — progressing 0.85") {
		t.Errorf("full line = %q", got)
	}
	// One unscored worker keeps the full line.
	c = annotateCheckin(context.Background(), asker, 1, runningCheckin("a", "unknown"), nil, 0.8)
	if c.AllProgressing {
		t.Error("an unscored worker is not known to be progressing")
	}
}

func TestAnnotateCheckinFailsOpen(t *testing.T) {
	in := runningCheckin("a")
	in.Idle = []CheckinEntry{{Slug: "idle", Column: "Review", State: checkinStopped, For: time.Hour}}
	plain := FormatCheckin(in)
	if got := FormatCheckin(annotateCheckin(context.Background(), nil, 1, in, nil, 0.8)); got != plain {
		t.Errorf("nil asker changed the line:\n%q\n%q", got, plain)
	}
	down := &fakeAsker{errs: map[string]error{"a": errors.New("timeout")}}
	if got := FormatCheckin(annotateCheckin(context.Background(), down, 1, in, nil, 0.8)); got != plain {
		t.Errorf("asker error changed the line:\n%q\n%q", got, plain)
	}
	// Idle tickets are never scored.
	idleOnly := Checkin{After: time.Hour, Idle: in.Idle}
	asker := &fakeAsker{}
	annotateCheckin(context.Background(), asker, 1, idleOnly, nil, 0.8)
	if len(asker.states) != 0 {
		t.Errorf("asked about idle tickets: %v", asker.states)
	}
}

func TestEnqueueLineDeliversAndReplaces(t *testing.T) {
	pty := newFakePTY()
	q := newNoticeQueue(pty)
	q.quietWindow, q.inputQuietWindow, q.pollInterval = 0, 0, time.Millisecond
	pty.set(1, session.AgentActivity{Running: true})
	q.enqueueLine(ptyID(1), "checkin:1", "[kanban] check-in: old")
	q.enqueueLine(ptyID(1), "checkin:1", "[kanban] check-in: new")
	if n := q.Pending(1); n != 1 {
		t.Fatalf("pending = %d; want the second line to replace the first", n)
	}
	pty.set(1, session.AgentActivity{Running: true, HasOutput: true, LastOutput: time.Now().Add(-time.Minute)})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(pty.received(1)) == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	if got := pty.received(1); len(got) != 1 || got[0] != "[kanban] check-in: new" {
		t.Errorf("received %q", got)
	}
}

func TestCheckinRecordsWorkerStateCall(t *testing.T) {
	store, err := db.Open(filepath.Join(t.TempDir(), "kanban.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	asker := &fakeAsker{
		answers: map[string]systemone.Answer{
			"stuck": {
				Type:       systemone.KindChoice,
				Choice:     "looping",
				Confidence: 0.77,
				Probabilities: map[string]float64{
					"progressing":         0.10,
					"waiting_for_input":   0.05,
					"unsent_prompt_text":  0.03,
					"looping":             0.77,
					"finished_unreported": 0.05,
				},
			},
		},
	}
	d := New(Config{Store: store, Decision: asker, StateDir: t.TempDir()})
	screens := map[int64][]string{1: {"Authorization: Bearer secret-in-pty", "FAIL loop"}}
	c := annotateCheckin(context.Background(), d.checkinDecision, 7, runningCheckin("stuck"), func(id int64) []string { return screens[id] }, 0.8)
	if !c.Running[0].Scored || c.Running[0].Verdict != "looping" {
		t.Fatalf("entry = %+v", c.Running[0])
	}
	rows, err := store.ListDecisionCalls(context.Background(), time.Unix(0, 0), time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("recorded rows = %d; want 1", len(rows))
	}
	row := rows[0]
	if row.CallSite != systemone.SiteCheckinWorkerState || row.BoardID != 7 || row.Subject != "stuck" || !row.Applied || row.Outcome != "looping" {
		t.Fatalf("row = %+v", row)
	}
	if strings.Contains(row.State, "secret-in-pty") || !strings.Contains(row.State, "Bearer [REDACTED]") {
		t.Fatalf("stored check-in state leaked secret: %q", row.State)
	}
	ans := systemone.ParseAnswer(row.Answer)["worker_state"]
	if ans.Choice != "looping" || ans.Probabilities["looping"] != 0.77 || ans.Probabilities["progressing"] != 0.10 {
		t.Fatalf("recorded answer probabilities = %+v", ans)
	}
}

func TestCheckinProgressingThresholdFromConfig(t *testing.T) {
	if got := New(Config{StateDir: t.TempDir()}).checkinProgressing(); got != 0.8 {
		t.Errorf("unset = %v; want the [decision] default 0.8", got)
	}
	set := 0.6
	if got := New(Config{StateDir: t.TempDir(), CheckinProgressing: &set}).checkinProgressing(); got != 0.6 {
		t.Errorf("configured = %v; want 0.6", got)
	}
	bad := 2.0
	if got := New(Config{StateDir: t.TempDir(), CheckinProgressing: &bad}).checkinProgressing(); got != 0.8 {
		t.Errorf("out of range = %v; want 0.8", got)
	}
}

func TestAnnotateCheckinTotalCapAndPerCallLimit(t *testing.T) {
	asker := askFunc(func(ctx context.Context, state string, _ []systemone.Question) (systemone.Result, error) {
		select {
		case <-time.After(60 * time.Millisecond):
			return systemone.Result{"worker_state": choice("progressing", 0.9)}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	in := runningCheckin("w1", "w2", "w3", "w4")
	start := time.Now()
	c := annotateCheckinWithTimeouts(context.Background(), asker, 1, in, nil, 0.8, 100*time.Millisecond, 150*time.Millisecond)
	if elapsed := time.Since(start); elapsed > 400*time.Millisecond {
		t.Fatalf("check-in ran %v; want bounded by total cap", elapsed)
	}
	scored := 0
	for _, e := range c.Running {
		if e.Scored {
			scored++
		}
	}
	if scored == 0 || scored >= len(in.Running) {
		t.Fatalf("scored %d of %d workers; want partial scoring capped by total limit", scored, len(in.Running))
	}
	if c.AllProgressing {
		t.Fatal("AllProgressing must be false when remaining workers went unscored")
	}
}
