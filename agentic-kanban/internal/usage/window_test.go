package usage

import (
	"testing"
	"time"
)

func TestWindowFreshness(t *testing.T) {
	now := time.Date(2026, 12, 19, 4, 49, 0, 0, time.UTC)
	old := now.Add(-93 * time.Minute)
	reset := now.Add(time.Hour)
	for _, tc := range []struct {
		name          string
		asOf, reset   *time.Time
		activity      time.Time
		absent, stale bool
	}{
		{"passed reset", &old, new(now.Add(-time.Minute)), now, true, false},
		{"at reset", &old, &now, now, true, false},
		{"active since sample", &old, &reset, now, false, true},
		{"worker stopped since sample", &old, nil, old.Add(time.Minute), false, true},
		{"idle since sample", &old, nil, old.Add(-time.Minute), false, false},
		{"threshold", new(now.Add(-30 * time.Minute)), nil, now, false, false},
		{"recent", new(now.Add(-time.Minute)), nil, now, false, false},
		{"undated", nil, nil, now, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := &PlanUsage{Source: "claude-cache", WeeklyPercent: new(12.0), WeeklyAsOf: &now}
			base.setWindow("session", Window{Percent: new(100.0), AsOf: tc.asOf, ResetsAt: tc.reset, ResetText: "reset", Source: "claude-cache"})
			got := MergePlans(base, nil, now)
			got.MarkStale(now, tc.activity)
			if (got.SessionPercent == nil) != tc.absent || got.Stale != tc.stale || got.SessionStale != tc.stale || got.WeeklyStale || *got.WeeklyPercent != 12 {
				t.Fatalf("unexpected window state: %+v", got)
			}
			if tc.absent && (got.SessionResetsAt != nil || got.SessionResetText != "" || got.SessionAsOf != nil || got.SessionSource != "") {
				t.Fatalf("expired metadata: %+v", got)
			}
			if base.SessionPercent == nil || base.SessionStale {
				t.Fatal("modified cached reading")
			}
		})
	}
}

func TestWindowPrecedence(t *testing.T) {
	now := time.Date(2026, 12, 19, 4, 49, 0, 0, time.UTC)
	fetched := now.Add(-time.Hour)
	reset := now.Add(time.Hour)
	base := &PlanUsage{Source: "claude-cache", LastSeenAt: &fetched, SessionPercent: new(35.0), SessionResetsAt: &reset, WeeklyPercent: new(17.0)}
	for _, tc := range []struct {
		name             string
		observed, resets time.Time
		want             float64
	}{
		{"newer screen", now, reset, 90},
		{"older screen", fetched.Add(-time.Minute), reset, 35},
		{"equal observation", fetched, reset, 35},
		{"earlier reset", now, reset.Add(-time.Minute), 35},
	} {
		t.Run(tc.name, func(t *testing.T) {
			screen := &PlanUsage{Source: "claude-screen", SessionPercent: new(90.0), SessionAsOf: &tc.observed, SessionResetsAt: &tc.resets}
			got := MergePlans(base, screen, now)
			got.MarkStale(now, now)
			if *got.SessionPercent != tc.want || !got.WeeklyStale || got.WeeklySource != "claude-cache" || !got.WeeklyAsOf.Equal(fetched) || (got.SessionSource == "claude-screen") != (tc.want == 90) {
				t.Fatalf("bad overlay: %+v", got)
			}
		})
	}
}

func TestReachedWindow(t *testing.T) {
	now := time.Date(2026, 12, 19, 4, 49, 0, 0, time.UTC)
	for _, kind := range []string{"session", "weekly", "monthly"} {
		t.Run(kind, func(t *testing.T) {
			observed := now.Add(-time.Hour)
			screen := MergeOpencodeScreen(nil, []OpencodeLimit{
				{Kind: kind, Percent: 70},
				{Kind: kind, Reached: true, ObservedAt: &observed, ResetIn: 2 * time.Hour},
			}, now)
			stats := &PlanUsage{Source: "opencode-db", LastSeenAt: &now, Tokens: &Tokens{Total: 123}}
			got := MergePlans(stats, screen, now)
			got.MarkStale(now, now)
			w := got.window(kind)
			if !w.Stale || *w.Percent != 100 || !w.AsOf.Equal(observed) || w.Source != "opencode-log" || got.Tokens.Total != 123 {
				t.Fatalf("reached window: %+v", got)
			}
			after := MergePlans(stats, screen, now.Add(time.Hour))
			if after.window(kind).Percent != nil || after.Tokens.Total != 123 {
				t.Fatalf("after reset: %+v", after)
			}
		})
	}
}
