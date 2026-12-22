package server

import (
	"testing"

	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/kanbantest"
)

func TestWorkerLimitsCLI(t *testing.T) {
	t.Setenv("KANBAN_SESSION_ID", "")
	t.Setenv("KANBAN_ACTOR", "")
	e := kanbantest.New(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "all workers: 0 running, no limit across all boards\n"},
		{[]string{"set", "--total", "8", "--harness", "claude=4", "--harness", "agy=0"},
			"all workers: 0/8 running across all boards\nagy: 0/0 running across all boards\nclaude: 0/4 running across all boards\n"},
		{[]string{"set", "--total", "none", "--harness", "agy=none"},
			"all workers: 0 running, no limit across all boards\nclaude: 0/4 running across all boards\n"},
	} {
		out, err := runCLICommand(t, workerLimitsCmd(), append(tc.args, "--server", e.Server.URL)...)
		if err != nil || out != tc.want {
			t.Fatalf("%v = %q, %v; want %q", tc.args, out, err, tc.want)
		}
	}
	for _, args := range [][]string{{"set"}, {"set", "--total", "-1"}, {"set", "--harness", "claude"}, {"set", "--harness", "claude=x"}} {
		if out, err := runCLICommand(t, workerLimitsCmd(), append(args, "--server", e.Server.URL)...); err == nil {
			t.Errorf("%v succeeded: %q", args, out)
		}
	}
}

func TestQueueLineShowsBothLimits(t *testing.T) {
	line := formatQueueLine(client.QueueSummary{
		State: "running", RunningWorkers: 1, Slots: 1, GlobalUsed: new(8), GlobalLimit: new(8),
		HarnessSlots: map[string]client.HarnessSlot{"claude": {Used: 1, Limit: new(2), GlobalUsed: new(4), GlobalLimit: new(4)}},
	})
	if want := "RUNNING 1/1 here, 8/8 overall (claude 1/2 here, 4/4 overall) · Queued 0"; line != want {
		t.Fatalf("line = %q, want %q", line, want)
	}
}
