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
	if l := p.LimitAt(now); l.Window != "session" || !l.Until.Equal(soon) {
		t.Fatal(l)
	}
	if l := p.LimitAt(soon); !l.Until.IsZero() || l.Warning != "usage stale" {
		t.Fatal(l)
	}
	p.SessionResetsAt = nil
	if l := p.LimitAt(now); !l.Until.IsZero() || l.Warning == "" {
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
	if l := p.LimitAt(now).WithOverride(now, soon); !l.Until.Equal(later) {
		t.Fatal(l)
	}
}
