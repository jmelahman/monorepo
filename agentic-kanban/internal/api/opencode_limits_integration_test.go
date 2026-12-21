package api_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/kanbantest"
	"github.com/jmelahman/kanban/internal/usage"
)

// realOpencodeLimitsJSON is the shape OpenCode 2.5.0 returns from
// /api/experimental/usage/limits (UsageLimits.Info), which its TUI /usage
// dialog and kanban's worker plugin read. resetsAt values are Unix
// milliseconds.
func realOpencodeLimitsJSON(observed time.Time, rolling, weekly, monthly float64, weeklyLimited bool) []byte {
	return []byte(fmt.Sprintf(`{
	  "workspace": {
	    "id": "org_01j9example",
	    "name": "Example Workspace",
	    "usageURL": "https://opencode.ai/console/org_01j9example/activity/overview"
	  },
	  "go": {
	    "rolling": {"percent": %v, "limited": false, "resetsAt": %d},
	    "weekly": {"percent": %v, "limited": %t, "resetsAt": %d},
	    "monthly": {"percent": %v, "limited": false, "resetsAt": %d}
	  },
	  "budgets": []
	}`,
		rolling, observed.Add(2*time.Hour).UnixMilli(),
		weekly, weeklyLimited, observed.Add(3*24*time.Hour).UnixMilli(),
		monthly, observed.Add(20*24*time.Hour).UnixMilli(),
	))
}

func TestUsageOpencodeLimitsReportOutranksScreenCache(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())

	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	current := now
	e := newEnvWith(t, kanbantest.Options{UsageNow: func() time.Time { return current }})
	b := e.seedBoard("OpenCode Limits Report")
	if _, err := board.Init(e.repoPath, board.Board{
		Name: "OpenCode Limits Report", Columns: []string{"Doing"},
	}); err != nil {
		t.Fatal(err)
	}
	tk := e.seedTicket(b, "OpenCode limits task")
	sess := e.seedSession(tk)

	// The day-old footer cache the old scraper left behind: a newer limits
	// report must replace its 15/70/34 reading.
	stale := now.Add(-28 * time.Hour)
	if err := usage.WriteOpencodeScreenCache(filepath.Join(e.dir, "usage-opencode-screen.json"), &usage.PlanUsage{
		Source: "opencode-screen", LastSeenAt: &stale,
		SessionPercent: new(float64(15)), WeeklyPercent: new(float64(70)), MonthlyPercent: new(float64(34)),
	}); err != nil {
		t.Fatal(err)
	}

	resp := e.post(fmt.Sprintf("/api/sessions/%d/opencode-limits", sess.ID),
		realOpencodeLimitsJSON(now, 15, 34, 12, false))
	assertStatus(t, resp, http.StatusNoContent)
	resp.Body.Close()

	plan := readOpencodeUsage(t, e)
	if plan == nil || plan.Source != "opencode-limits" ||
		plan.SessionPercent == nil || *plan.SessionPercent != 15 ||
		plan.WeeklyPercent == nil || *plan.WeeklyPercent != 34 ||
		plan.MonthlyPercent == nil || *plan.MonthlyPercent != 12 {
		t.Fatalf("opencode plan = %+v, want 15/34/12 from opencode-limits", plan)
	}
	if plan.SessionSource != "opencode-limits" || plan.WeeklySource != "opencode-limits" ||
		plan.MonthlySource != "opencode-limits" {
		t.Fatalf("window sources = %+v", plan)
	}
	if plan.LastSeenAt == nil || !plan.LastSeenAt.Equal(now) ||
		plan.SessionAsOf == nil || !plan.SessionAsOf.Equal(now) ||
		plan.WeeklyResetsAt == nil || !plan.WeeklyResetsAt.Equal(now.Add(3*24*time.Hour)) ||
		plan.MonthlyResetsAt == nil || !plan.MonthlyResetsAt.Equal(now.Add(20*24*time.Hour)) {
		t.Fatalf("timestamps = %+v", plan)
	}
	if plan.Stale {
		t.Fatalf("fresh limits report marked stale: %+v", plan)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "usage-opencode-limits.json")); err != nil {
		t.Fatalf("limits cache not written: %v", err)
	}

	// A limited meter is full and drives the quota-only path (queue slots)
	// too, with the meter's reset deadline.
	current = now.Add(10 * time.Second)
	resp = e.post(fmt.Sprintf("/api/sessions/%d/opencode-limits", sess.ID),
		realOpencodeLimitsJSON(current, 20, 55, 40, true))
	assertStatus(t, resp, http.StatusNoContent)
	resp.Body.Close()
	q := decodeJSON[api.QueueSummary](t, e.get(fmt.Sprintf("/api/boards/%d/queue", b.ID)))
	slot := q.HarnessSlots["opencode"]
	wantReset := current.Add(3 * 24 * time.Hour)
	if slot.Limit == nil || *slot.Limit != 0 || slot.LimitedUntil == nil || !slot.LimitedUntil.Equal(wantReset) {
		t.Fatalf("opencode slot after limited report = %+v, want zero limit until %v", slot, wantReset)
	}

	assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/opencode-limits", sess.ID),
		[]byte(`{"go":`)), http.StatusBadRequest)
	assertStatus(t, e.post("/api/sessions/99999/opencode-limits",
		realOpencodeLimitsJSON(current, 1, 1, 1, false)), http.StatusNotFound)
}
