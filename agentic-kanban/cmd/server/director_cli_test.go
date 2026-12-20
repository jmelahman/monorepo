package server

import (
	"bytes"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/client"
)

func TestFormatQueueLineHarnessSlots(t *testing.T) {
	zero := 0
	two := 2
	three := 3
	four := 4
	q := client.QueueSummary{
		State:          "running",
		RunningWorkers: 2,
		Slots:          6,
		QueuedCount:    &three,
		HarnessSlots: map[string]client.HarnessSlot{
			"claude":   {Used: 0, Limit: &zero, UsageStatus: "limited until 2026-12-21 00:00:00Z (manual)"},
			"agy":      {Used: 1, Limit: &two},
			"opencode": {Used: 0, Limit: &four},
			"codex":    {Used: 1},
		},
	}
	got := formatQueueLine(q)
	want := "RUNNING 2/6 (agy 1/2, claude 0/0 (limited until 2026-12-21 00:00:00Z (manual)), codex 1, opencode 0/4) · Queued 3"
	if got != want {
		t.Fatalf("formatQueueLine = %q, want %q", got, want)
	}
}

func TestPrintDirectorHarnessLimits(t *testing.T) {
	var buf bytes.Buffer
	st := client.DirectorStatus{
		BoardID: 1,
		Running: true,
		Brief:   true,
	}
	st.Limits.MaxSessions = 6
	st.Limits.MaxJobsPerHour = 6
	st.Limits.HarnessLimits = map[string]int{"claude": 0, "agy": 2, "opencode": 4}

	printDirector(&buf, st)
	out := buf.String()
	want := "budgets: 6 sessions (agy 2, claude 0, opencode 4), 6 jobs/hour"
	if !strings.Contains(out, want) {
		t.Fatalf("printDirector output:\n%s\nwant substring %q", out, want)
	}
}
