package director

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/session"
	"github.com/jmelahman/kanban/internal/usage"
)

func TestLimitNoticesAndCheckin(t *testing.T) {
	store, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	b, _ := capacityTestBoard(t, store, "limits", t.TempDir(), "", 1)
	pty := newFakePTY()
	d := New(Config{Store: store, AgentIO: pty, StateDir: t.TempDir()})
	t.Cleanup(func() { d.notices.Clear(b.ID) })
	pty.set(b.ID, session.AgentActivity{Running: true, UserTyping: true})
	now := time.Now()
	limits := map[string]usage.Limit{"codex": {Window: "weekly", Until: now.Add(time.Hour)}}
	d.SetUsageReader(func(context.Context) (map[string]usage.Limit, error) { return limits, nil })
	d.ObserveLimits(t.Context(), limits)
	d.ObserveLimits(t.Context(), limits)
	d.checkinTick(t.Context(), now)
	d.checkinTick(t.Context(), now.Add(time.Minute))
	status := "codex " + limits["codex"].Status()
	limits["codex"] = usage.Limit{}
	d.ObserveLimits(t.Context(), limits)
	d.ObserveLimits(t.Context(), limits)
	d.notices.mu.Lock()
	defer d.notices.mu.Unlock()
	var lines []string
	if target := d.notices.targets[ptyID(b.ID)]; target != nil {
		for _, item := range target.items {
			lines = append(lines, item.line)
		}
	}
	if len(lines) != 3 || lines[0] != "[kanban] "+status || !strings.Contains(lines[1], "check-in: "+status) || strings.Contains(lines[1], "idle capacity") || lines[2] != "[kanban] codex limit lifted" {
		t.Fatal(lines)
	}
}

func pendingNoticeLines(d *Director, boardID int64) []string {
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

func TestLimitNoticesPersistAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kanban.db")
	store, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := capacityTestBoard(t, store, "limits", t.TempDir(), "", 1)
	stateDir := t.TempDir()
	now := time.Now().UTC().Truncate(time.Second)
	limits := map[string]usage.Limit{
		"codex": {Window: "weekly", Until: now.Add(2 * time.Hour)},
	}
	newDirector := func() *Director {
		pty := newFakePTY()
		pty.set(b.ID, session.AgentActivity{Running: true, UserTyping: true})
		return New(Config{Store: store, AgentIO: pty, StateDir: stateDir})
	}

	d := newDirector()
	d.ObserveLimits(t.Context(), limits)
	first := "[kanban] codex " + limits["codex"].Status()
	if got := pendingNoticeLines(d, b.ID); !slices.Equal(got, []string{first}) {
		t.Fatalf("first notice = %q, want %q", got, first)
	}
	d.notices.Clear(b.ID)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	store, err = db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	d = newDirector()
	t.Cleanup(func() { d.notices.Clear(b.ID) })
	d.ObserveLimits(t.Context(), limits)
	if got := pendingNoticeLines(d, b.ID); len(got) != 0 {
		t.Fatalf("restart resent unchanged limit notice: %q", got)
	}

	changed := map[string]usage.Limit{
		"claude": {Window: "session", Until: now.Add(time.Hour)},
		"codex":  {Window: "weekly", Until: now.Add(4 * time.Hour)},
	}
	d.ObserveLimits(t.Context(), changed)
	want := make([]string, 0, 3)
	want = append(want,
		"[kanban] claude "+changed["claude"].Status(),
		"[kanban] codex "+changed["codex"].Status(),
	)
	if got := pendingNoticeLines(d, b.ID); !slices.Equal(got, want) {
		t.Fatalf("changed and new notices = %q, want %q", got, want)
	}
	d.ObserveLimits(t.Context(), changed)
	if got := pendingNoticeLines(d, b.ID); !slices.Equal(got, want) {
		t.Fatalf("unchanged limits resent notices: %q, want %q", got, want)
	}

	sourceChanged := map[string]usage.Limit{
		"claude": changed["claude"],
		"codex":  {Window: "manual", Until: changed["codex"].Until},
	}
	d.ObserveLimits(t.Context(), sourceChanged)
	want = append(want, "[kanban] codex "+sourceChanged["codex"].Status())
	if got := pendingNoticeLines(d, b.ID); !slices.Equal(got, want) {
		t.Fatalf("source change notice = %q, want %q", got, want)
	}
}

func TestLimitLiftPersistsAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kanban.db")
	store, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := capacityTestBoard(t, store, "limits", t.TempDir(), "", 1)
	stateDir := t.TempDir()
	now := time.Now().UTC().Truncate(time.Second)
	limits := map[string]usage.Limit{
		"codex": {Window: "weekly", Until: now.Add(2 * time.Hour)},
	}
	newDirector := func() *Director {
		pty := newFakePTY()
		pty.set(b.ID, session.AgentActivity{Running: true, UserTyping: true})
		return New(Config{Store: store, AgentIO: pty, StateDir: stateDir})
	}

	d := newDirector()
	d.ObserveLimits(t.Context(), limits)
	d.notices.Clear(b.ID)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	store, err = db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	d = newDirector()
	t.Cleanup(func() { d.notices.Clear(b.ID) })
	empty := map[string]usage.Limit{}
	d.ObserveLimits(t.Context(), empty)
	if got := pendingNoticeLines(d, b.ID); !slices.Equal(got, []string{"[kanban] codex limit lifted"}) {
		t.Fatalf("lift notice = %q", got)
	}
	d.notices.Clear(b.ID)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	store, err = db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	d = newDirector()
	t.Cleanup(func() { d.notices.Clear(b.ID) })
	d.ObserveLimits(t.Context(), empty)
	if got := pendingNoticeLines(d, b.ID); len(got) != 0 {
		t.Fatalf("restart resent lifted notice: %q", got)
	}
	d.ObserveLimits(t.Context(), limits)
	if got := pendingNoticeLines(d, b.ID); !slices.Equal(got, []string{"[kanban] codex " + limits["codex"].Status()}) {
		t.Fatalf("new limit after lift = %q", got)
	}
}

func TestEffectiveLimits(t *testing.T) {
	now := time.Now()
	reset := now.Add(time.Hour)
	plan := &usage.PlanUsage{SessionPercent: new(100.0), SessionAsOf: &now, SessionResetsAt: &reset}
	configured := board.Director{HarnessLimits: map[string]int{"claude": 2}}
	check := func(q usage.Limit, want int) {
		t.Helper()
		effective := EffectiveLimits(configured, map[string]usage.Limit{"claude": q})
		if effective.HarnessLimits["claude"] != want || configured.HarnessLimits["claude"] != 2 {
			t.Fatalf("quota %+v: effective %v, configured %v", q, effective.HarnessLimits, configured.HarnessLimits)
		}
	}
	check(plan.LimitAt(now), 0)
	check(plan.LimitAt(reset), 2)
	plan.SessionStale = true
	check(plan.LimitAt(now), 2)
	check(plan.LimitAt(now).WithOverride(now, reset), 0)
}
