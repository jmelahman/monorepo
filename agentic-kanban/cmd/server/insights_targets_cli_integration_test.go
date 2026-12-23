package server

import (
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/kanbantest"
)

func TestInsightsTargetsCLI(t *testing.T) {
	t.Setenv("KANBAN_SESSION_ID", "")
	t.Setenv("KANBAN_ACTOR", "")
	e := kanbantest.New(t)
	run := func(args ...string) (string, error) {
		return runCLICommand(t, insightsCmd(), append(args, "--server", e.Server.URL)...)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"targets"}, "Cost per done ticket, at most: no target\nDoing to Done, at most: no target\nPassed review first time, at least: no target\nNeeded a later fix, at most: no target\nLost per hour worked, at most: no target\n"},
		{
			[]string{"targets", "set", "--cost", "2.40", "--speed", "35m", "--first-pass", "70%", "--follow-up", "10%", "--friction", "5"},
			"Cost per done ticket, at most: $2.40\nDoing to Done, at most: 35m0s\nPassed review first time, at least: 70%\nNeeded a later fix, at most: 10%\nLost per hour worked, at most: 5m\n",
		},
		{[]string{"targets", "set", "--cost", "none"}, "Cost per done ticket, at most: no target\nDoing to Done, at most: 35m0s\nPassed review first time, at least: 70%\nNeeded a later fix, at most: 10%\nLost per hour worked, at most: 5m\n"},
	} {
		if out, err := run(tc.args...); err != nil || out != tc.want {
			t.Fatalf("%v = %q, %v; want %q", tc.args, out, err, tc.want)
		}
	}
	for _, args := range [][]string{{"set"}, {"set", "--speed", "35"}, {"set", "--first-pass", "0.7"}, {"set", "--first-pass", "170%"}, {"set", "--cost", "-1"}} {
		if out, err := run(append([]string{"targets"}, args...)...); err == nil {
			t.Errorf("%v succeeded: %q", args, out)
		}
	}
	out, err := run()
	if err != nil || !strings.Contains(out, "Too early to tell: no tickets done in this period.") || !strings.Contains(out, "target 35m0s: too early to tell. 0 of the 10 tickets needed.") {
		t.Errorf("insights = %v\n%s", err, out)
	}
	t.Setenv("KANBAN_SESSION_ID", "7")
	if out, err := run("targets", "set", "--cost", "9"); err == nil || !strings.Contains(err.Error(), "worker sessions may not change the Insights targets") {
		t.Errorf("a worker's change = %q, %v; want a refusal", out, err)
	}
}
