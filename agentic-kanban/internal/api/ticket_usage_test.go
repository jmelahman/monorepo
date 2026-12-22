package api

import (
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
)

func TestFindUsageGaps(t *testing.T) {
	start := time.Unix(1_790_000_000, 0)
	ended := func(run string, d time.Duration) db.Attempt {
		return db.Attempt{RunID: run, StartedAt: start, EndedAt: start.Add(d)}
	}
	work := func(run string) db.TokenUsage { return db.TokenUsage{Role: db.UsageWorker, RunID: run} }
	review := func(id string) db.TokenUsage { return db.TokenUsage{Role: db.UsageReview, Conversation: id} }
	auto := func(verdict string) db.Verdict {
		return db.Verdict{Source: db.VerdictFromAutoReview, Verdict: verdict}
	}
	for name, tc := range map[string]struct {
		attempts []db.Attempt
		verdicts []db.Verdict
		usage    []db.TokenUsage
		want     usageGaps
	}{
		"no work": {want: usageGaps{known: usageUnknown}},
		"no logs": {
			attempts: []db.Attempt{ended("a", time.Hour)},
			want:     usageGaps{known: usageUnknown, attempts: 1},
		},
		"all there": {
			attempts: []db.Attempt{ended("a", time.Hour), ended("b", time.Hour)},
			verdicts: []db.Verdict{auto(db.VerdictApproved), auto(db.VerdictError), {Source: db.VerdictFromDirector, Verdict: db.VerdictChanges}},
			usage:    []db.TokenUsage{work("a"), work("b"), review("r")},
			want:     usageGaps{known: usageFull},
		},
		"an attempt is missing": {
			attempts: []db.Attempt{ended("a", time.Hour), ended("b", time.Hour)},
			usage:    []db.TokenUsage{work("a")},
			want:     usageGaps{known: usagePartial, attempts: 1},
		},
		"one review on two models doesn't stand for two": {
			attempts: []db.Attempt{ended("a", time.Hour)},
			verdicts: []db.Verdict{auto(db.VerdictChanges), auto(db.VerdictApproved)},
			usage:    []db.TokenUsage{work("a"), review("r"), review("r")},
			want:     usageGaps{known: usagePartial, reviews: 1},
		},
		"stopped before it did anything, and still running": {
			attempts: []db.Attempt{ended("a", time.Hour), ended("b", 20*time.Second), {RunID: "c", StartedAt: start}},
			usage:    []db.TokenUsage{work("a")},
			want:     usageGaps{known: usageFull, running: true, pending: 1},
		},
		"a past attempt whose end isn't known isn't running": {
			attempts: []db.Attempt{ended("a", time.Hour), {RunID: "b", StartedAt: start, Backfilled: true}},
			usage:    []db.TokenUsage{work("a")},
			want:     usageGaps{known: usagePartial, attempts: 1},
		},
	} {
		if got := findUsageGaps(tc.attempts, tc.verdicts, tc.usage); got != tc.want {
			t.Errorf("%s: %+v, want %+v", name, got, tc.want)
		}
	}
}
