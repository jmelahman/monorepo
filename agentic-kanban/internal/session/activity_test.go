package session

import (
	"testing"
	"time"
)

func TestClassifyActivity(t *testing.T) {
	now := time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC)

	tests := []struct {
		name      string
		running   bool
		dbStatus  string
		harness   string
		startedAt time.Time
		lastOut   time.Time
		screen    string
		wantState string
	}{
		{
			name:      "not running is exited",
			running:   false,
			dbStatus:  "idle",
			wantState: ActivityExited,
		},
		{
			name:      "recent output is working",
			running:   true,
			dbStatus:  "idle",
			harness:   "agy",
			startedAt: now.Add(-5 * time.Minute),
			lastOut:   now.Add(-5 * time.Second),
			screen:    "Building project...\nCompiling main.go",
			wantState: ActivityWorking,
		},
		{
			name:      "startup grace with no output yet is working",
			running:   true,
			dbStatus:  "idle",
			harness:   "agy",
			startedAt: now.Add(-5 * time.Second),
			wantState: ActivityWorking,
		},
		{
			name:      "quiet past working window is waiting-for-input",
			running:   true,
			dbStatus:  "idle",
			harness:   "agy",
			startedAt: now.Add(-5 * time.Minute),
			lastOut:   now.Add(-45 * time.Second),
			screen:    "Done.\n> ",
			wantState: ActivityWaitingForInput,
		},
		{
			name:      "idle hook with ready prompt marker is waiting-for-input immediately",
			running:   true,
			dbStatus:  "idle",
			harness:   "claude",
			startedAt: now.Add(-2 * time.Minute),
			lastOut:   now.Add(-2 * time.Second),
			screen:    "All tests pass.\n❯ ",
			wantState: ActivityWaitingForInput,
		},
		{
			name:      "awaiting_perm db status is prompt-blocked",
			running:   true,
			dbStatus:  "awaiting_perm",
			harness:   "claude",
			startedAt: now.Add(-2 * time.Minute),
			lastOut:   now.Add(-2 * time.Second),
			wantState: ActivityPromptBlocked,
		},
		{
			name:      "permission prompt on screen after grace is prompt-blocked",
			running:   true,
			dbStatus:  "idle",
			harness:   "agy",
			startedAt: now.Add(-3 * time.Minute),
			lastOut:   now.Add(-10 * time.Second),
			screen:    "\x1b[1mDo you want to proceed?\x1b[0m\n[Y/n]",
			wantState: ActivityPromptBlocked,
		},
		{
			name:      "working db status within hook max idle stays working",
			running:   true,
			dbStatus:  "working",
			harness:   "claude",
			startedAt: now.Add(-3 * time.Minute),
			lastOut:   now.Add(-60 * time.Second),
			screen:    "Thinking...",
			wantState: ActivityWorking,
		},
		{
			name:      "working db status silent past 2m becomes waiting-for-input",
			running:   true,
			dbStatus:  "working",
			harness:   "claude",
			startedAt: now.Add(-5 * time.Minute),
			lastOut:   now.Add(-3 * time.Minute),
			screen:    "Thinking...",
			wantState: ActivityWaitingForInput,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyActivity(now, tc.running, tc.dbStatus, tc.harness, tc.startedAt, tc.lastOut, []byte(tc.screen))
			if got.State != tc.wantState {
				t.Fatalf("got state %q, want %q (full=%+v)", got.State, tc.wantState, got)
			}
			if got.AgentRunning != tc.running {
				t.Fatalf("got AgentRunning=%v, want %v", got.AgentRunning, tc.running)
			}
		})
	}
}
