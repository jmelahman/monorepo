package api

import (
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/board"
)

func TestCheckWorkerBudget(t *testing.T) {
	limits := board.Director{MaxSessions: 4, HarnessLimits: map[string]int{"claude": 2, "agy": 2}}
	tests := []struct {
		name    string
		limits  board.Director
		running []string
		want    string
		errHas  string // "" means it fits
	}{
		{name: "room for both", limits: limits, running: []string{"claude", "agy"}, want: "claude"},
		{name: "claude full", limits: limits, running: []string{"claude", "claude", "agy"}, want: "claude", errHas: "2 claude workers are running"},
		{name: "claude full leaves room for agy", limits: limits, running: []string{"claude", "claude", "agy"}, want: "agy"},
		{name: "max_sessions full", limits: limits, running: []string{"claude", "agy", "agy", "codex"}, want: "claude", errHas: "director.max_sessions"},
		{name: "unlisted harness only bounded by max_sessions", limits: limits, running: []string{"claude", "claude", "agy"}, want: "codex"},
		{name: "zero disables a harness", limits: board.Director{MaxSessions: 4, HarnessLimits: map[string]int{"agy": 0}}, want: "agy", errHas: "limit for agy"},
		{name: "no harness limits", limits: board.Director{MaxSessions: 2}, running: []string{"claude"}, want: "claude"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := checkWorkerBudget(tc.limits, tc.running, tc.want)
			switch {
			case tc.errHas == "" && err != nil:
				t.Fatalf("err = %v, want it to fit", err)
			case tc.errHas != "" && (err == nil || !strings.Contains(err.Error(), tc.errHas)):
				t.Fatalf("err = %v, want one containing %q", err, tc.errHas)
			}
		})
	}
}
