package usage

import (
	"testing"
	"time"
)

func TestLimitAt(t *testing.T) {
	now := time.Now()
	soon, later := now.Add(time.Hour), now.Add(24*time.Hour)
	p := &PlanUsage{SessionPercent: new(100.0), SessionResetsAt: &soon, SessionAsOf: &now, WeeklyPercent: new(100.0), WeeklyResetsAt: &later, WeeklyAsOf: &now}
	if l := p.LimitAt(now); l.Window != "weekly" || !l.Until.Equal(later) {
		t.Fatal(l)
	}
	p.WeeklyStale = true
	// Both windows are blocked: the longer reset still wins, stale or not.
	if l := p.LimitAt(now); l.Window != "weekly" || !l.Until.Equal(later) {
		t.Fatal(l)
	}
	// A stale blocked window still holds until its reset; the session
	// window expired at soon, but the stale weekly limit does not lift.
	p.SessionStale = true
	if l := p.LimitAt(soon); l.Window != "weekly" || !l.Until.Equal(later) {
		t.Fatal(l)
	}
	// Stale data below 100% is only a warning, not a block.
	below := &PlanUsage{SessionPercent: new(40.0), SessionResetsAt: &soon, SessionAsOf: &now, SessionStale: true}
	if l := below.LimitAt(now); !l.Until.IsZero() || l.Warning != "usage stale" {
		t.Fatal(l)
	}
	p = &PlanUsage{SessionPercent: new(100.0), SessionResetsAt: &soon, SessionAsOf: &now, WeeklyPercent: new(100.0), WeeklyResetsAt: &later, WeeklyAsOf: &now, WeeklyStale: true}
	p.SessionResetsAt = nil
	if l := p.LimitAt(now); l.Window != "weekly" || !l.Until.Equal(later) || l.Warning == "" {
		t.Fatal(l)
	}
	if l := (*PlanUsage)(nil).LimitAt(now); !l.Until.IsZero() || l.Warning != "usage unknown" {
		t.Fatal(l)
	}
	if l := (Limit{}).WithOverride(now, soon); l.Window != "manual" || !l.Until.Equal(soon) {
		t.Fatal(l)
	}
	if l := (Limit{}).WithOverride(soon, soon); !l.Until.IsZero() {
		t.Fatal(l)
	}
	p.WeeklyStale = false
	if l := p.LimitAt(now).WithOverride(now, later.Add(time.Hour)); !l.Until.Equal(later.Add(time.Hour)) {
		t.Fatal(l)
	}
	// Fresher usage showing quota available clears the limit before reset.
	fresh := &PlanUsage{SessionPercent: new(5.0), SessionResetsAt: &soon, SessionAsOf: new(now.Add(time.Minute))}
	merged := MergePlans(&PlanUsage{SessionPercent: new(100.0), SessionResetsAt: &soon, SessionAsOf: &now}, fresh, now.Add(time.Minute))
	if l := merged.LimitAt(now.Add(time.Minute)); !l.Until.IsZero() {
		t.Fatal(l)
	}
}
