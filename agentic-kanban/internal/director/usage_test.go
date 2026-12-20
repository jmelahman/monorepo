package director

import (
	"context"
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
