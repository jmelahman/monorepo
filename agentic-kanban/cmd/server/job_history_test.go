package server

import (
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/client"
)

func TestRunHistory(t *testing.T) {
	base := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	past := func(id, session int64, state string, expect, took time.Duration) client.Job {
		start := base.Add(time.Duration(id) * time.Hour)
		end := start.Add(took)
		return client.Job{ID: id, SessionID: session, State: state, ExpectSec: int(expect / time.Second), StartedAt: &start, FinishedAt: &end}
	}
	const m = time.Minute
	next := client.Job{ID: 100, SessionID: 7, Resource: "unreal", State: "queued", ExpectSec: 30 * 60}
	unstated := next
	unstated.ExpectSec = 0
	overran := []client.Job{
		past(1, 7, "succeeded", 10*m, 20*m),
		past(2, 7, "timed_out", 10*m, 30*m),
		past(3, 7, "succeeded", 5*m, 4*m),
		// Another worker's, and an early failure, tell nothing.
		past(4, 8, "succeeded", 1*m, 50*m),
		past(5, 7, "failed", 10*m, 30*time.Second),
		past(6, 7, "succeeded", 10*m, 19*m),
	}
	for _, tc := range []struct {
		name string
		job  client.Job
		past []client.Job
		want string
	}{
		{"no history", next, nil, ""},
		{
			"on time", next,
			[]client.Job{past(1, 7, "succeeded", 10*m, 9*m), past(2, 7, "succeeded", 10*m, 25*m)},
			"Your recent unreal jobs, took/expected (newest first): 25m/10m, 9m/10m\n",
		},
		{
			"often over", next, overran,
			"Your recent unreal jobs, took/expected (newest first): 19m/10m, 4m/5m, 30m/10m, 20m/10m\n" +
				"They often overrun: for a job like this one, --expect 59m is nearer than 30m.\n",
		},
		{
			"often over, none stated now", unstated, overran,
			"Your recent unreal jobs, took/expected (newest first): 19m/10m, 4m/5m, 30m/10m, 20m/10m\n" +
				"They often overrun: typically 1.9x the expected time.\n",
		},
	} {
		if got := runHistory(tc.job, tc.past); got != tc.want {
			t.Errorf("%s: runHistory = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestFormatTimeLeft(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	started := now.Add(-45 * time.Minute)
	for _, tc := range []struct {
		job  client.Job
		want string
	}{
		{client.Job{State: "running", StartedAt: &started, ExpectSec: 3600}, "15m left"},
		{client.Job{State: "running", StartedAt: &started, ExpectSec: 1800}, "15m over"},
		{client.Job{State: "running", StartedAt: &started}, "-"},
		{client.Job{State: "queued", ExpectSec: 1800}, "-"},
		{client.Job{State: "succeeded", StartedAt: &started, ExpectSec: 1800}, "-"},
	} {
		if got := formatTimeLeft(tc.job, now); got != tc.want {
			t.Errorf("formatTimeLeft(%+v) = %q, want %q", tc.job, got, tc.want)
		}
	}
}
