package api_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
)

func kpiCard(t *testing.T, r api.InsightsResponse, id string) api.InsightsKPI {
	t.Helper()
	for _, c := range r.KPIs.Cards {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("no %s card in %+v", id, r.KPIs.Cards)
	return api.InsightsKPI{}
}

// TestInsightsKPIsCompareWholePeriods fills this week and the one before with
// tickets of one size, first without and then with a record of an older day.
func TestInsightsKPIsCompareWholePeriods(t *testing.T) {
	b := newTimeBoard(t, nil)
	now := time.Now()
	for i := range 12 {
		b.done(fmt.Sprintf("Now %d", i), "S", now.Add(-time.Duration(30+i)*time.Hour))
		b.done(fmt.Sprintf("Before %d", i), "S", now.Add(-time.Duration(200+i)*time.Hour))
	}
	got := getInsights(t, b.testEnv, "hours=168")
	speed := kpiCard(t, got, "speed")
	if got.KPIs.Period.Compared || speed.Verdict != "too_early" || !strings.Contains(speed.Reason, "no full earlier period") || got.KPIs.Period.ReadyAt == nil {
		t.Errorf("records of 9 days: period %+v, speed %s %q; want too early", got.KPIs.Period, speed.Verdict, speed.Reason)
	}

	b.done("Old", "S", now.AddDate(0, 0, -20))
	// The report is kept: a change to a target makes a new one.
	assertStatus(t, b.patch("/api/insights/targets", map[string]any{"targets": map[string]any{"speed": 6000}}), http.StatusOK)
	got = eventuallyInsights(t, b.testEnv, func(r api.InsightsResponse) bool { return kpiCard(t, r, "speed").Target != nil })
	speed = kpiCard(t, got, "speed")
	if !got.KPIs.Period.Compared || speed.Verdict != "steady" || speed.TargetMet == nil || !*speed.TargetMet || *speed.Value != 6000 || speed.Sample != 12 || speed.PreviousSample != 12 {
		t.Errorf("two whole weeks: period %+v, speed %+v; want steady with the target met", got.KPIs.Period, speed)
	}
	if got.KPIs.Period.DoneTickets != 12 || got.KPIs.Period.PreviousDone != 12 || len(speed.Points) == 0 {
		t.Errorf("period %+v, points %+v", got.KPIs.Period, speed.Points)
	}
	// This server began to record reviews and work hours a moment ago.
	if c := kpiCard(t, got, "friction"); c.Verdict != "too_early" || !strings.Contains(c.Reason, "Work hours are recorded only since") {
		t.Errorf("friction = %+v, want too early because of when recording began", c)
	}

	assertStatus(t, b.patch("/api/insights/targets", map[string]any{"targets": map[string]any{"speed": 60}}), http.StatusOK)
	got = eventuallyInsights(t, b.testEnv, func(r api.InsightsResponse) bool { return *kpiCard(t, r, "speed").Target == 60 })
	if speed = kpiCard(t, got, "speed"); *speed.TargetMet || speed.Verdict != "steady" {
		t.Errorf("harder target: %+v, want it missed and the verdict as it was", speed)
	}
}

func eventuallyInsights(t *testing.T, e *testEnv, ok func(api.InsightsResponse) bool) api.InsightsResponse {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		got := getInsights(t, e, "hours=168")
		if ok(got) {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("the report never changed: %+v", got.KPIs)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestInsightsKPIFollowUpLooksAWeekBack: a two-day report still answers, with
// the tickets that landed nine to seven days ago.
func TestInsightsKPIFollowUpLooksAWeekBack(t *testing.T) {
	r := newQualityRepo(t)
	for i, days := range []float64{8, 8.5, 1} {
		name := fmt.Sprintf("f%d.go", i)
		sha := r.commit(r.daysAgo(days), "feat: "+name, map[string]string{name: goLines(name, 1, 10)})
		r.land("Ticket "+name, r.daysAgo(days), sha)
	}
	fix := r.commit(r.daysAgo(6), "fix: f0", map[string]string{"f0.go": goLines("other", 1, 10)})
	r.land("Fix f0", r.daysAgo(6), fix)

	c := kpiCard(t, getInsights(t, r.testEnv, "hours=48"), "follow_up")
	if c.Sample != 2 || c.Hits == nil || *c.Hits != 1 || c.Verdict != "too_early" {
		t.Errorf("follow_up = %+v, want 1 of 2 tickets fixed", c)
	}
}

func TestKPITargetsAreTheUsersAlone(t *testing.T) {
	e := newEnv(t)
	set := func(targets map[string]any) *http.Response {
		return e.patch("/api/insights/targets", map[string]any{"targets": targets})
	}
	for _, bad := range []map[string]any{{}, {"velocity": 1}, {"speed": 0}, {"first_pass": 70}, {"cost": -1}} {
		assertStatus(t, set(bad), http.StatusBadRequest)
	}
	assertStatus(t, set(map[string]any{"cost": 2.5, "follow_up": 0}), http.StatusOK)
	for header, value := range map[string]string{api.ActorHeader: "director", api.SessionIDHeader: "7"} {
		resp := e.sendAs("PATCH", "/api/insights/targets", map[string]any{"targets": map[string]any{"cost": 99}}, map[string]string{header: value})
		assertStatus(t, resp, http.StatusForbidden)
	}
	assertStatus(t, set(map[string]any{"follow_up": nil}), http.StatusOK)
	got := decodeJSON[struct{ Targets map[string]*float64 }](t, e.get("/api/insights/targets")).Targets
	if len(got) != 5 || got["cost"] == nil || *got["cost"] != 2.5 || got["follow_up"] != nil {
		t.Errorf("targets = %v, want only cost at 2.5", got)
	}
}
