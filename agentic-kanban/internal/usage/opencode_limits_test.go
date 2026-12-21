package usage

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

// opencodeLimitsSample is OpenCode 2.5.0's /api/experimental/usage/limits
// response shape (UsageLimits.Info): the workspace, Go rolling/weekly/monthly
// meters with resetsAt in Unix milliseconds, and Console budgets.
func opencodeLimitsSample(observed time.Time) []byte {
	return []byte(fmt.Sprintf(`{
	  "workspace": {
	    "id": "org_01j9example",
	    "name": "Example Workspace",
	    "usageURL": "https://opencode.ai/console/org_01j9example/activity/overview"
	  },
	  "go": {
	    "rolling": {"percent": 15, "limited": false, "resetsAt": %d},
	    "weekly": {"percent": 34, "limited": false, "resetsAt": %d},
	    "monthly": {"percent": 12, "limited": false, "resetsAt": %d}
	  },
	  "budgets": [
	    {
	      "id": "rule_daily",
	      "limit": 25,
	      "spent": 5,
	      "scope": "each",
	      "per": "set",
	      "coverage": "all",
	      "models": [],
	      "vendors": [],
	      "picked": false,
	      "shared": false,
	      "resetsAt": %d
	    }
	  ]
	}`,
		observed.Add(2*time.Hour).UnixMilli(),
		observed.Add(3*24*time.Hour).UnixMilli(),
		observed.Add(20*24*time.Hour).UnixMilli(),
		observed.Add(24*time.Hour).UnixMilli(),
	))
}

func TestParseOpencodeLimitsV250(t *testing.T) {
	observed := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	limits, err := ParseOpencodeLimits(opencodeLimitsSample(observed), observed)
	if err != nil {
		t.Fatal(err)
	}
	if len(limits) != 3 {
		t.Fatalf("ParseOpencodeLimits = %+v, want 3 Go meters", limits)
	}
	want := []struct {
		kind    string
		percent float64
		reset   time.Time
	}{
		{"session", 15, observed.Add(2 * time.Hour)},
		{"weekly", 34, observed.Add(3 * 24 * time.Hour)},
		{"monthly", 12, observed.Add(20 * 24 * time.Hour)},
	}
	for i, w := range want {
		l := limits[i]
		if l.Kind != w.kind || l.Percent != w.percent || l.Reached ||
			l.ResetsAt == nil || !l.ResetsAt.Equal(w.reset) ||
			l.ObservedAt == nil || !l.ObservedAt.Equal(observed) {
			t.Fatalf("limit[%d] = %+v, want kind=%s percent=%v reset=%v", i, l, w.kind, w.percent, w.reset)
		}
	}
}

func TestParseOpencodeLimitsLimitedAndAbsentGo(t *testing.T) {
	observed := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	reset := observed.Add(time.Hour)
	raw := []byte(fmt.Sprintf(`{
	  "workspace": {"id": "wrk_1", "name": "Solo", "usageURL": "https://opencode.ai/console/wrk_1/go"},
	  "go": {"weekly": {"percent": 55, "limited": true, "resetsAt": %d}},
	  "budgets": []
	}`, reset.UnixMilli()))
	limits, err := ParseOpencodeLimits(raw, observed)
	if err != nil {
		t.Fatal(err)
	}
	if len(limits) != 1 || limits[0].Kind != "weekly" || limits[0].Percent != 100 ||
		!limits[0].Reached || limits[0].ResetsAt == nil || !limits[0].ResetsAt.Equal(reset) {
		t.Fatalf("limited = %+v, want weekly 100%% reached resetting %v", limits, reset)
	}

	noGo := []byte(`{"workspace":{"id":"wrk_2","usageURL":"https://opencode.ai/console/wrk_2"},"budgets":[]}`)
	if got, err := ParseOpencodeLimits(noGo, observed); err != nil || len(got) != 0 {
		t.Fatalf("no go = %+v, %v; want none, nil", got, err)
	}
	if _, err := ParseOpencodeLimits([]byte(`{"go":`), observed); err == nil {
		t.Fatal("malformed JSON parsed without an error")
	}
}

func TestMergeOpencodeLimitsCacheRoundTrip(t *testing.T) {
	observed := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	limits, err := ParseOpencodeLimits(opencodeLimitsSample(observed), observed)
	if err != nil {
		t.Fatal(err)
	}
	merged := MergeOpencodeLimits(nil, limits, observed)
	if merged == nil || merged.Source != "opencode-limits" ||
		merged.SessionSource != "opencode-limits" || merged.WeeklySource != "opencode-limits" ||
		merged.MonthlySource != "opencode-limits" {
		t.Fatalf("merged = %+v", merged)
	}
	if merged.LastSeenAt == nil || !merged.LastSeenAt.Equal(observed) ||
		merged.WeeklyAsOf == nil || !merged.WeeklyAsOf.Equal(observed) ||
		merged.WeeklyResetsAt == nil || !merged.WeeklyResetsAt.Equal(observed.Add(3*24*time.Hour)) {
		t.Fatalf("timestamps = %+v", merged)
	}

	path := filepath.Join(t.TempDir(), "usage-opencode-limits.json")
	if err := WriteOpencodeLimitsCache(path, merged); err != nil {
		t.Fatal(err)
	}
	got := ReadOpencodeLimitsCache(path)
	if got == nil || got.Source != "opencode-limits" ||
		got.WeeklyPercent == nil || *got.WeeklyPercent != 34 ||
		got.SessionPercent == nil || *got.SessionPercent != 15 ||
		got.MonthlyPercent == nil || *got.MonthlyPercent != 12 {
		t.Fatalf("cache = %+v", got)
	}

	// A fresh report with the same percentages still advances as-of, so an
	// active worker's reading doesn't look stale while the plugin refreshes.
	later := observed.Add(5 * time.Minute)
	refreshed := MergeOpencodeLimits(got, limits, later)
	if refreshed.WeeklyAsOf == nil || !refreshed.WeeklyAsOf.Equal(later) ||
		refreshed.LastSeenAt == nil || !refreshed.LastSeenAt.Equal(later) ||
		refreshed.WeeklyPercent == nil || *refreshed.WeeklyPercent != 34 {
		t.Fatalf("refreshed = %+v", refreshed)
	}
	// An older report from another worker cannot move timestamps backwards.
	older := MergeOpencodeLimits(refreshed, limits, observed.Add(time.Minute))
	if older.WeeklyAsOf == nil || !older.WeeklyAsOf.Equal(later) {
		t.Fatalf("older report moved as-of: %+v", older)
	}

	// Once a window's reset passes MergePlans drops just that window.
	active := MergePlans(refreshed, nil, observed.Add(3*24*time.Hour+time.Minute))
	if active == nil || active.WeeklyPercent != nil || active.MonthlyPercent == nil || *active.MonthlyPercent != 12 {
		t.Fatalf("after weekly reset = %+v", active)
	}
}
