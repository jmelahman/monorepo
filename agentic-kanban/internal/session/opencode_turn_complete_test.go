package session

import (
	"os"
	"testing"
	"time"
)

func opencodeScreenFixture(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestOpenCodeTurnCompleteScreenIsWaitingForInput(t *testing.T) {
	now := time.Date(2026, 12, 21, 0, 40, 0, 0, time.UTC)
	complete := opencodeScreenFixture(t, "opencode-turn-complete.raw")
	running := opencodeScreenFixture(t, "opencode-turn-running.raw")
	for _, tc := range []struct {
		name      string
		dbStatus  string
		lastOut   time.Time
		screen    string
		wantState string
	}{
		{
			name:      "reported waiting with opencode turn-complete footer is waiting-for-input",
			dbStatus:  "awaiting_perm",
			lastOut:   now.Add(-2 * time.Minute),
			screen:    complete,
			wantState: ActivityWaitingForInput,
		},
		{
			name:      "working status repaint over turn-complete footer is waiting-for-input",
			dbStatus:  "working",
			lastOut:   now.Add(-time.Second),
			screen:    complete,
			wantState: ActivityWaitingForInput,
		},
		{
			name:      "idle hook over turn-complete footer is waiting-for-input",
			dbStatus:  "idle",
			lastOut:   now.Add(-2 * time.Minute),
			screen:    complete,
			wantState: ActivityWaitingForInput,
		},
		{
			name:      "bare completion line is waiting-for-input",
			dbStatus:  "awaiting_perm",
			lastOut:   now.Add(-2 * time.Minute),
			screen:    "Build · DeepSeek V4.1 Flash · 5m 59s · 189.2 tok/s",
			wantState: ActivityWaitingForInput,
		},
		{
			name:      "reported waiting with only OpenCode input footer is waiting-for-input",
			dbStatus:  "awaiting_perm",
			lastOut:   now.Add(-2 * time.Minute),
			screen:    " /workspace  10.8K (1%) · $0  ctrl+p commands",
			wantState: ActivityWaitingForInput,
		},
		{
			name:      "reported waiting with wrapped narrow OpenCode input footer is waiting-for-input",
			dbStatus:  "awaiting_perm",
			lastOut:   now.Add(-2 * time.Minute),
			screen:    " /workspace  10.8K (1%) · $0  ctrl+p\n commands",
			wantState: ActivityWaitingForInput,
		},
		{
			name:      "running turn with old completion line and esc interrupt footer stays working",
			dbStatus:  "working",
			lastOut:   now.Add(-time.Second),
			screen:    running,
			wantState: ActivityWorking,
		},
		{
			name:      "progress bar line without esc interrupt still keeps opencode working",
			dbStatus:  "working",
			lastOut:   now.Add(-time.Second),
			screen:    "Done.\n⬝⬝⬝⬝⬝⬝⬝⬝ 80 1",
			wantState: ActivityWorking,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyActivitySize(now, true, tc.dbStatus, "opencode", now.Add(-10*time.Minute), tc.lastOut, []byte(tc.screen), 120, 40)
			if got.State != tc.wantState {
				t.Fatalf("got state %q, want %q (full=%+v)", got.State, tc.wantState, got)
			}
		})
	}
}

func TestIsSpinnerOrStatusLine(t *testing.T) {
	for _, line := range []string{
		"",
		"   ",
		"⬝⬝⬝⬝⬝⬝⬝⬝ 80 1",
		"⬝⬝⬝⬝⬝⬝⬝⬝  esc interrupt              9.2K (1%) · $0.02  ctrl+p commands",
		"⠋ Thinking...",
		"⣾ Running command",
		"╹▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀",
		"┃",
		"┃ Build · Big Pickle OpenCode",
		"▣ Build · DeepSeek V4.1 Flash · 5m 59s · 189.2 tok/s",
		"/workspace  10.8K (1%) · $0  ctrl+p commands",
		"shift+tab agents",
		"? for shortcuts",
		"esc to cancel",
		"2.5.0",
		"1 task(s)",
		"• Working (12s • esc to interrupt)",
	} {
		if !IsSpinnerOrStatusLine(line) {
			t.Errorf("IsSpinnerOrStatusLine(%q) = false, want true", line)
		}
	}
	for _, line := range []string{
		"Done. Committed the fix and added regression coverage.",
		"all tests pass",
		"Fixed 2 task(s) in the queue",
		"Updated package.json to 2.5.0",
	} {
		if IsSpinnerOrStatusLine(line) {
			t.Errorf("IsSpinnerOrStatusLine(%q) = true, want false", line)
		}
	}
}
