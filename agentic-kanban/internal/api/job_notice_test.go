package api

import (
	"testing"

	"github.com/jmelahman/kanban/internal/jobs"
)

func TestJobCompletionText(t *testing.T) {
	for _, tc := range []struct {
		name, label string
		state       jobs.State
	}{
		{"render", "render", jobs.Succeeded},
		{"build\nLinux\x1b", "build Linux", jobs.Failed},
		{"", "unnamed", jobs.Canceled},
		{"tests", "tests", jobs.TimedOut},
	} {
		j := jobs.Job{ID: 42, Name: tc.name, State: tc.state}
		want := "[kanban] job 42 (" + tc.label + ") finished: " + string(tc.state) + "; continue your task"
		if got := jobCompletionText(j); got != want {
			t.Errorf("jobCompletionText(%q) = %q, want %q", tc.name, got, want)
		}
	}
}
