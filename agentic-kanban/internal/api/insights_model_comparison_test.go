package api

import (
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
)

func TestComparisonWithDelayedTimingAndModelEvidence(t *testing.T) {
	stamp := func(n int64) *int64 { return &n }
	et := efficiencyTicket{
		firstDispatch: time.Unix(100, 0), landedAt: time.Unix(200, 0),
		dispatchHarness: "codex", dispatchCategory: "bug",
	}
	turns := []db.WorkerTurn{
		{StartedAt: stamp(100), EndedAt: stamp(140), ObservedModel: "a", TotalTokens: stamp(10), Status: "completed"},
		{StartedAt: stamp(130), Status: "running"},
	}

	k, got := comparisonTicket(et, turns)
	if k.model != "" || got.UnknownTurns != 1 || got.Active != nil || got.Waiting != nil || got.Turnaround == nil || *got.Turnaround != 100 {
		t.Fatalf("partial evidence produced an attribution or an active/wait split: key=%+v ticket=%+v", k, got)
	}
	turns[1].EndedAt, turns[1].ObservedModel, turns[1].Status = stamp(210), "a", "completed"
	k, got = comparisonTicket(et, turns)
	if k.model != "a" || got.Active == nil || *got.Active != 100 || got.Waiting == nil || *got.Waiting != 0 || got.TokenTurns != 1 {
		t.Fatalf("delayed evidence should give a complete timing split but partial tokens: key=%+v ticket=%+v", k, got)
	}
	turns[1].ObservedModel = "b"
	k, got = comparisonTicket(et, turns)
	if k.model != "" || !k.mixedModel || len(got.ObservedModels) != 2 {
		t.Fatalf("mixed model work was attributed to a single model: key=%+v ticket=%+v", k, got)
	}
	et.dispatchHarness = "opencode"
	k, got = comparisonTicket(et, turns)
	if !k.mixedHarness || k.driver != "" || got.Active != nil || got.Waiting != nil {
		t.Fatalf("partial mixed-harness timing should be unavailable: key=%+v ticket=%+v", k, got)
	}
}

func TestModelDistributionMedianAndNearestRankP90(t *testing.T) {
	d := distribution([]float64{100, 9, 2, 8, 3, 7, 4, 6, 1, 5})
	if d.N != 10 || d.Median == nil || *d.Median != 5.5 || d.P90 == nil || *d.P90 != 9 {
		t.Fatalf("distribution: %+v", d)
	}
}
