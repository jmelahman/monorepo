package session

import (
	"os"
	"strings"
	"testing"
	"time"
)

func agyTestScreen(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func activityTestFixture(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestClassifyActivity(t *testing.T) {
	now := time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC)
	bgScreen := agyTestScreen(t, "agy-background-task.raw")
	settledScreen := agyTestScreen(t, "agy-settled.raw")
	opencodeIdle := activityTestFixture(t, "../vtscreen/testdata/opencode-home.raw")
	codexIdle := agyTestScreen(t, "codex-idle.raw")
	codexInterruptHelpIdle := agyTestScreen(t, "codex-idle-interrupt-help.raw")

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
			name:      "agy background task screen stays working past idle",
			running:   true,
			dbStatus:  "idle",
			harness:   "agy",
			startedAt: now.Add(-5 * time.Minute),
			lastOut:   now.Add(-2 * time.Minute),
			screen:    bgScreen,
			wantState: ActivityWorking,
		},
		{
			name:      "agy settled screen is waiting-for-input",
			running:   true,
			dbStatus:  "idle",
			harness:   "agy",
			startedAt: now.Add(-5 * time.Minute),
			lastOut:   now.Add(-2 * time.Minute),
			screen:    settledScreen,
			wantState: ActivityWaitingForInput,
		},
		{
			name:      "agy settled screen after background frames is waiting-for-input",
			running:   true,
			dbStatus:  "idle",
			harness:   "agy",
			startedAt: now.Add(-5 * time.Minute),
			lastOut:   now.Add(-2 * time.Minute),
			screen:    bgScreen + "\r\n" + settledScreen,
			wantState: ActivityWaitingForInput,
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
		{
			name:      "captured OpenCode idle prompt overrides stale working and repaint",
			running:   true,
			dbStatus:  "working",
			harness:   "opencode",
			startedAt: now.Add(-2 * time.Hour),
			lastOut:   now.Add(-1 * time.Second),
			screen:    opencodeIdle,
			wantState: ActivityWaitingForInput,
		},
		{
			name:      "captured OpenCode idle prompt with idle hook is waiting-for-input",
			running:   true,
			dbStatus:  "idle",
			harness:   "opencode",
			startedAt: now.Add(-2 * time.Hour),
			lastOut:   now.Add(-2 * time.Second),
			screen:    opencodeIdle,
			wantState: ActivityWaitingForInput,
		},
		{
			name:      "idle Codex prompt overrides stale working and status-line repaint",
			running:   true,
			dbStatus:  "working",
			harness:   "codex",
			startedAt: now.Add(-2 * time.Hour),
			lastOut:   now.Add(-1 * time.Second),
			screen:    codexIdle,
			wantState: ActivityWaitingForInput,
		},
		{
			name:      "working Claude screen with composer prompt and recent output stays working",
			running:   true,
			dbStatus:  "working",
			harness:   "claude",
			startedAt: now.Add(-2 * time.Minute),
			lastOut:   now.Add(-1 * time.Second),
			screen:    "Compiling main.go\r\n\r\n❯ Type your message\r\n",
			wantState: ActivityWorking,
		},
		{
			name:      "working agy screen with bare prompt and recent output stays working",
			running:   true,
			dbStatus:  "working",
			harness:   "agy",
			startedAt: now.Add(-2 * time.Minute),
			lastOut:   now.Add(-1 * time.Second),
			screen:    "Building project...\r\n\r\n>\r\n? for shortcuts\r\n",
			wantState: ActivityWorking,
		},
		{
			name:      "Codex working status above Ask Codex placeholder stays working",
			running:   true,
			dbStatus:  "working",
			harness:   "codex",
			startedAt: now.Add(-2 * time.Hour),
			lastOut:   now.Add(-1 * time.Minute),
			screen:    "\x1b[1m› Ask Codex to do anything\x1b[0m\r\n\r\n  \x1b[2m? for shortcuts\x1b[0m\r\n  • Working (12s • esc to interrupt)\r\n",
			wantState: ActivityWorking,
		},
		{
			name:      "permission dialog above Codex shortcut footer is prompt-blocked",
			running:   true,
			dbStatus:  "working",
			harness:   "codex",
			startedAt: now.Add(-2 * time.Minute),
			lastOut:   now.Add(-10 * time.Second),
			screen: "Would you like to run the following command?\r\n$ rm -rf node_modules\r\n\r\n" +
				"1. Yes, proceed (y)\r\n2. No, and tell Codex what to do differently (esc)\r\n\r\n" +
				"Press enter to confirm or esc to cancel\r\n\r\n  \x1b[2m? for shortcuts\x1b[0m\r\n",
			wantState: ActivityPromptBlocked,
		},
		{
			name:      "permission dialog above real Codex Ask Codex prompt is prompt-blocked before grace",
			running:   true,
			dbStatus:  "working",
			harness:   "codex",
			startedAt: now.Add(-2 * time.Minute),
			lastOut:   now.Add(-1 * time.Second),
			screen: "Would you like to run the following command?\r\n$ rm -rf node_modules\r\n\r\n" +
				"1. Yes, proceed (y)\r\n2. No, and tell Codex what to do differently (esc)\r\n\r\n" +
				"Press enter to confirm or esc to cancel\r\n\r\n" +
				"  \x1b[1m› Ask Codex to do anything\x1b[0m\r\n\r\n" +
				"  \x1b[2m? for shortcuts\x1b[0m\r\n",
			wantState: ActivityPromptBlocked,
		},
		{
			name:      "idle Codex screen whose transcript says Press Ctrl+C to interrupt is waiting-for-input",
			running:   true,
			dbStatus:  "working",
			harness:   "codex",
			startedAt: now.Add(-2 * time.Hour),
			lastOut:   now.Add(-1 * time.Second),
			screen:    codexInterruptHelpIdle,
			wantState: ActivityWaitingForInput,
		},
		{
			name:      "idle Codex screen whose transcript says working (tests pass) is waiting-for-input",
			running:   true,
			dbStatus:  "working",
			harness:   "codex",
			startedAt: now.Add(-2 * time.Hour),
			lastOut:   now.Add(-1 * time.Second),
			screen: "The fix is working (tests pass).\r\n\r\n" +
				"  \x1b[1m› Ask Codex to do anything\x1b[0m\r\n\r\n" +
				"  \x1b[2m? for shortcuts                                         5h limit resets in 2h 3m\x1b[0m\r\n",
			wantState: ActivityWaitingForInput,
		},
		{
			name:      "idle Codex finished turn mentioning approve this one and review is waiting-for-input",
			running:   true,
			dbStatus:  "idle",
			harness:   "codex",
			startedAt: now.Add(-2 * time.Hour),
			lastOut:   now.Add(-2 * time.Minute),
			screen: "› Please review the changes and approve this one if it looks good.\r\n\r\n" +
				"• Updated the parser\r\n" +
				"• Added tests for review\r\n\r\n" +
				"Stopped for your review.\r\n\r\n" +
				"Friction: interrupted shell sessions and a read-only Go cache; resolved and reported.\r\n\r\n" +
				"               \x1b[2m? for shortcuts\x1b[0m\r\n",
			wantState: ActivityWaitingForInput,
		},
		{
			name:      "idle Codex finished turn quoting permission prompts above bare prompt is waiting-for-input",
			running:   true,
			dbStatus:  "working",
			harness:   "codex",
			startedAt: now.Add(-2 * time.Hour),
			lastOut:   now.Add(-10 * time.Second),
			screen: "› Check whether \"Do you want to proceed?\", \"permission required\", \"approve this one\", and \"Press enter to confirm or esc to cancel\" match.\r\n\r\n" +
				"• Checked Would you like to run the following command?\r\n\r\n" +
				"Stopped for your review.\r\n\r\n" +
				"›\r\n\r\n" +
				"               \x1b[2m? for shortcuts\x1b[0m\r\n",
			wantState: ActivityWaitingForInput,
		},
		{
			name:      "Codex approval dialog ending on numbered option above shortcut footer is prompt-blocked",
			running:   true,
			dbStatus:  "working",
			harness:   "codex",
			startedAt: now.Add(-2 * time.Minute),
			lastOut:   now.Add(-10 * time.Second),
			screen: "Would you like to make the following edits?\r\n\r\n" +
				"1. Yes, proceed (y)\r\n" +
				"2. No, and tell Codex what to do differently (esc)\r\n\r\n" +
				"  \x1b[2m? for shortcuts\x1b[0m\r\n",
			wantState: ActivityPromptBlocked,
		},
		{
			name:      "Codex approval dialog with wrapped confirmation footer is prompt-blocked",
			running:   true,
			dbStatus:  "working",
			harness:   "codex",
			startedAt: now.Add(-2 * time.Minute),
			lastOut:   now.Add(-1 * time.Second),
			screen: "Would you like to grant these permissions?\r\n\r\n" +
				"1. Yes, grant these permissions for this session\r\n\r\n" +
				"Press enter to confirm or\r\nesc to cancel\r\n\r\n" +
				"  \x1b[1m› Ask Codex to do anything\x1b[0m\r\n\r\n" +
				"  \x1b[2m? for shortcuts\x1b[0m\r\n",
			wantState: ActivityPromptBlocked,
		},
		{
			name:      "stale awaiting_perm with idle Codex prompt becomes waiting-for-input",
			running:   true,
			dbStatus:  "awaiting_perm",
			harness:   "codex",
			startedAt: now.Add(-2 * time.Hour),
			lastOut:   now.Add(-1 * time.Second),
			screen:    codexIdle,
			wantState: ActivityWaitingForInput,
		},
		{
			name:      "stale awaiting_perm with recent unrecognized output stays prompt-blocked",
			running:   true,
			dbStatus:  "awaiting_perm",
			harness:   "claude",
			startedAt: now.Add(-2 * time.Hour),
			lastOut:   now.Add(-1 * time.Second),
			screen:    "Compiling main.go\r\n",
			wantState: ActivityPromptBlocked,
		},
		{
			name:      "stale awaiting_perm with recent output and non-matching dialog stays prompt-blocked",
			running:   true,
			dbStatus:  "awaiting_perm",
			harness:   "claude",
			startedAt: now.Add(-2 * time.Hour),
			lastOut:   now.Add(-1 * time.Second),
			screen:    "Allow Codex to apply this patch?\r\nsrc/main.go\r\n\r\nContinue\r\nCancel\r\n",
			wantState: ActivityPromptBlocked,
		},
		{
			name:      "stale awaiting_perm with OpenCode spinner becomes working",
			running:   true,
			dbStatus:  "awaiting_perm",
			harness:   "opencode",
			startedAt: now.Add(-2 * time.Hour),
			lastOut:   now.Add(-1 * time.Second),
			screen:    "\x1b[33m\u280b\x1b[0m\r\n",
			wantState: ActivityWorking,
		},
		{
			name:      "stale awaiting_perm with Codex working status becomes working",
			running:   true,
			dbStatus:  "awaiting_perm",
			harness:   "codex",
			startedAt: now.Add(-2 * time.Hour),
			lastOut:   now.Add(-1 * time.Minute),
			screen:    "\x1b[1m› Ask Codex to do anything\x1b[0m\r\n\r\n  \x1b[2m? for shortcuts\x1b[0m\r\n  • Working (12s • esc to interrupt)\r\n",
			wantState: ActivityWorking,
		},
		{
			name:      "awaiting_perm with visible permission dialog stays prompt-blocked",
			running:   true,
			dbStatus:  "awaiting_perm",
			harness:   "codex",
			startedAt: now.Add(-2 * time.Hour),
			lastOut:   now.Add(-1 * time.Second),
			screen: "Would you like to run the following command?\r\n$ ls\r\n\r\n" +
				"1. Yes, proceed (y)\r\n2. No, and tell Codex what to do differently (esc)\r\n\r\n" +
				"Press enter to confirm or esc to cancel\r\n",
			wantState: ActivityPromptBlocked,
		},
		{
			name:      "agy background task row echoing prompt words stays working",
			running:   true,
			dbStatus:  "working",
			harness:   "agy",
			startedAt: now.Add(-5 * time.Minute),
			lastOut:   now.Add(-10 * time.Second),
			screen: "────────────────────────────────────────────────────────────\r\n" +
				"> \r\n" +
				"────────────────────────────────────────────────────────────\r\n" +
				"  ● [08:53:11] bash -c 'grep \"do you want to proceed\" foo' running\r\n" +
				"────────────────────────────────────────────────────────────\r\n" +
				"  ? for shortcuts · accept-edits · Gemini Helium · high · 1 task(s) · /tasks\r\n",
			wantState: ActivityWorking,
		},
		{
			name:      "agy permission prompt alongside background task row stays prompt-blocked",
			running:   true,
			dbStatus:  "working",
			harness:   "agy",
			startedAt: now.Add(-5 * time.Minute),
			lastOut:   now.Add(-10 * time.Second),
			screen: "Requesting permission for:\r\n   ls\r\n\r\n" +
				"Run this command?\r\n> 1. Yes, run command\r\n  2. No, cancel\r\n" +
				"  ● [08:53:11] bash tests/run.sh running\r\n" +
				"  esc to cancel · accept-edits · 1 task(s)\r\n",
			wantState: ActivityPromptBlocked,
		},
		{
			name:      "stale awaiting_perm with agy background task row becomes working",
			running:   true,
			dbStatus:  "awaiting_perm",
			harness:   "agy",
			startedAt: now.Add(-5 * time.Minute),
			lastOut:   now.Add(-10 * time.Second),
			screen: "────────────────────────────────────────────────────────────\r\n" +
				"> \r\n" +
				"────────────────────────────────────────────────────────────\r\n" +
				"  ● [08:53:11] bash tests/run.sh running\r\n" +
				"────────────────────────────────────────────────────────────\r\n" +
				"  ? for shortcuts · accept-edits · Gemini Helium · high · 1 task(s) · /tasks\r\n",
			wantState: ActivityWorking,
		},
		{
			name:      "Codex interim image-review table with long parenthesized status stays working",
			running:   true,
			dbStatus:  "working",
			harness:   "codex",
			startedAt: now.Add(-10 * time.Minute),
			lastOut:   now.Add(-1 * time.Second),
			screen: "| Frame       | Sky | Notes |\r\n" +
				"| f_00000.png | ok  | warm  |\r\n" +
				"| Avenue4.png | ok  | crisp |\r\n\r\n" +
				"• Reviewing rendered frames (f_00000.png, Avenue4.png) (18s • esc to interrupt)\r\n" +
				"› Ask Codex to do anything\r\n" +
				"? for shortcuts · 84% context left\r\n",
			wantState: ActivityWorking,
		},
		{
			name:      "Codex long job-wait command status above Ask Codex stays working",
			running:   true,
			dbStatus:  "working",
			harness:   "codex",
			startedAt: now.Add(-10 * time.Minute),
			lastOut:   now.Add(-1 * time.Second),
			screen: "• Running kanban job wait 962 --timeout 15m (4m 12s • esc to interrupt)\r\n" +
				"› Ask Codex to do anything\r\n" +
				"? for shortcuts · 91% context left\r\n",
			wantState: ActivityWorking,
		},
		{
			name:      "Codex wrapped interrupt status line during job wait stays working",
			running:   true,
			dbStatus:  "working",
			harness:   "codex",
			startedAt: now.Add(-10 * time.Minute),
			lastOut:   now.Add(-1 * time.Second),
			screen: "• Waiting for background terminal (kanban job wait 962)\r\n" +
				"(4m 12s • esc to interrupt)\r\n" +
				"› Ask Codex to do anything\r\n" +
				"? for shortcuts · 91% context left\r\n",
			wantState: ActivityWorking,
		},
		{
			name:      "Codex elapsed status header without esc hint stays working",
			running:   true,
			dbStatus:  "working",
			harness:   "codex",
			startedAt: now.Add(-10 * time.Minute),
			lastOut:   now.Add(-1 * time.Second),
			screen: "• Waiting for background terminal (4m 12s)\r\n" +
				"› Ask Codex to do anything\r\n" +
				"? for shortcuts · 91% context left\r\n",
			wantState: ActivityWorking,
		},
		{
			name:      "Codex background terminal footer count stays working",
			running:   true,
			dbStatus:  "working",
			harness:   "codex",
			startedAt: now.Add(-10 * time.Minute),
			lastOut:   now.Add(-1 * time.Second),
			screen: "• Waited for background terminal\r\n" +
				"› Ask Codex to do anything\r\n" +
				"? for shortcuts · 1 background terminal running\r\n",
			wantState: ActivityWorking,
		},
		{
			name:      "Codex active queue hint below composer stays working",
			running:   true,
			dbStatus:  "working",
			harness:   "codex",
			startedAt: now.Add(-10 * time.Minute),
			lastOut:   now.Add(-1 * time.Second),
			screen: "| Avenue4.png | ok |\r\n" +
				"› Ask Codex to do anything\r\n" +
				"tab to queue message · 82% context left\r\n",
			wantState: ActivityWorking,
		},
		{
			name:      "Codex spinner above bordered composer stays working",
			running:   true,
			dbStatus:  "working",
			harness:   "codex",
			startedAt: now.Add(-10 * time.Minute),
			lastOut:   now.Add(-1 * time.Second),
			screen: "⠹ Waiting for job 962\r\n" +
				"────────────────────\r\n" +
				"› Ask Codex to do anything\r\n" +
				"────────────────────\r\n" +
				"? for shortcuts · 91% context left\r\n",
			wantState: ActivityWorking,
		},
		{
			name:      "idle Codex turn quoting background terminal and queue hint is waiting-for-input",
			running:   true,
			dbStatus:  "working",
			harness:   "codex",
			startedAt: now.Add(-10 * time.Minute),
			lastOut:   now.Add(-1 * time.Second),
			screen: "Fixed handling of \"1 background terminal running\" and \"tab to queue message\".\r\n" +
				"› Ask Codex to do anything\r\n" +
				"? for shortcuts · 84% context left\r\n",
			wantState: ActivityWaitingForInput,
		},
		{
			name:      "idle Codex turn with usage limit banner is waiting-for-input",
			running:   true,
			dbStatus:  "working",
			harness:   "codex",
			startedAt: now.Add(-10 * time.Minute),
			lastOut:   now.Add(-1 * time.Second),
			screen: "You've hit your usage limit. Upgrade to Pro or try again at 3:32 PM.\r\n" +
				"› Ask Codex to do anything\r\n" +
				"? for shortcuts · 84% context left\r\n",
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

func TestAgyBackgroundTasksRunning(t *testing.T) {
	for _, tc := range []struct {
		name   string
		screen string
		want   bool
	}{
		{"captured background task screen", agyTestScreen(t, "agy-background-task.raw"), true},
		{"captured settled screen", agyTestScreen(t, "agy-settled.raw"), false},
		{
			"settled screen after earlier background frames",
			agyTestScreen(t, "agy-background-task.raw") + "\r\n" + agyTestScreen(t, "agy-settled.raw"),
			false,
		},
		{
			"settled prompt after earlier background frames",
			agyTestScreen(t, "agy-background-task.raw") +
				"\r\n\x1b[94m>\x1b[m \r\n\x1b[2m?\x1b[1Cfor\x1b[1Cshortcuts\x1b[m\r\n",
			false,
		},
		{"task count split by cursor moves", "\x1b[2m1 \x1b[1Ctask(s)\x1b[0m", true},
		{"multiple tasks", "12 task(s)\r\n", true},
		{"zero tasks", "0 task(s)\r\n", false},
		{"spinner alone", "> \x1b[33m⠹\x1b[0m\r\n", true},
		{
			"partial redraw of task line leaves footer out of raw tail",
			"────────────────────────────────────────────────────────────\r\n" +
				"> \r\n" +
				"────────────────────────────────────────────────────────────\r\n" +
				"  ● [08:53:11] bash tests/run.sh running\r\n" +
				"  ● [08:50:23] timeout 1560 kanban job wait 291 --timeout 25m running\r\n" +
				"────────────────────────────────────────────────────────────\r\n" +
				"  ? for shortcuts · accept-edits · Gemini Helium · high · 2 task(s) · /tasks" +
				strings.Repeat("\x1b[2A\r\x1b[2K  ● [08:50:23] timeout 1560 kanban job wait 291 --timeout 25m running\x1b[2B", 80),
			true,
		},
		{
			"partial redraw of prompt line hides footer below it",
			"────────────────────────────────────────────────────────────\r\n" +
				"> \r\n" +
				"────────────────────────────────────────────────────────────\r\n" +
				"  ● [08:53:11] bash tests/run.sh running\r\n" +
				"  ● [08:50:23] timeout 1560 kanban job wait 291 --timeout 25m running\r\n" +
				"────────────────────────────────────────────────────────────\r\n" +
				"  ? for shortcuts · accept-edits · Gemini Helium · high · 2 task(s) · /tasks" +
				"\x1b[5A\r\x1b[2K> ",
			true,
		},
		{"empty", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := AgyBackgroundTasksRunning([]byte(tc.screen), 120, 40); got != tc.want {
				t.Fatalf("AgyBackgroundTasksRunning = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestClaudeBackgroundTasksRunning(t *testing.T) {
	for _, tc := range []struct {
		name   string
		screen string
		want   bool
	}{
		{
			name:   "footer below prompt says 1 shell still running",
			screen: "Waiting for tests.\r\n────────────────────\r\n❯\r\n────────────────────\r\n  ? for shortcuts · 1 shell still running\r\n",
			want:   true,
		},
		{
			name:   "footer below prompt says 2 background tasks running",
			screen: "Done launching.\r\n❯\r\n2 background tasks running · /tasks to view\r\n",
			want:   true,
		},
		{
			name:   "anchored status line above prompt",
			screen: "Done.\r\n· 1 shell still running · /tasks to view\r\n❯\r\n",
			want:   true,
		},
		{
			name:   "zero shells running is false",
			screen: "Done.\r\n❯\r\n0 shells still running\r\n",
			want:   false,
		},
		{
			name:   "prose quoting the phrase above prompt is false",
			screen: "The ticket said \"1 shell still running\" while waiting.\r\n────────────────────\r\n❯\r\n  ? for shortcuts\r\n",
			want:   false,
		},
		{
			name:   "settled screen with no footer count",
			screen: "All tests pass.\r\n❯\r\n  ? for shortcuts\r\n",
			want:   false,
		},
		{
			name:   "empty",
			screen: "",
			want:   false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClaudeBackgroundTasksRunning([]byte(tc.screen), 120, 40); got != tc.want {
				t.Fatalf("ClaudeBackgroundTasksRunning = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestIsSpinnerOrStatusLineRejectsPromptsAndBoxes(t *testing.T) {
	for _, line := range []string{
		">",
		"❯",
		"›",
		"│ > │",
		"╭─── Claude Code v2.1 ───╮",
		"╰────────────────────────╯",
		"> Type your message",
		"❯ Ask anything",
		"· 1 shell still running · /tasks to view",
		"  ● [08:53:11] bash tests/run.sh running",
		"  ● [08:50:23] timeout 1560 kanban job wait 291 --timeout 25m running",
		"  ? for shortcuts · accept-edits · Gemini Helium · high · 2 task(s) · /tasks",
		"• Running kanban job wait 962 --timeout 15m (4m 12s • esc to interrupt)",
		"(4m 12s • esc to interrupt)",
		"• Waiting for background terminal (4m 12s)",
		"? for shortcuts · 1 background terminal running",
		"tab to queue message · 82% context left",
	} {
		if !IsSpinnerOrStatusLine(line) {
			t.Errorf("IsSpinnerOrStatusLine(%q) = false, want true", line)
		}
	}
	for _, line := range []string{
		"Committed the fix.",
		"● All done.",
		"> Real blockquote summary",
		"Fixed the bug where the ticket said \"1 shell still running\".",
		"Saw ● [08:50:23] task running earlier, now finished.",
	} {
		if IsSpinnerOrStatusLine(line) {
			t.Errorf("IsSpinnerOrStatusLine(%q) = true, want false", line)
		}
	}
}

func TestOpenCodeSpinnerOverridesIdle(t *testing.T) {
	now := time.Now()
	for _, frame := range "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏" {
		screen := []byte("Ask anything\r\n\x1b[33m" + string(frame) + "\x1b[0m\r\n")
		got := ClassifyActivity(now, true, "idle", "opencode", now.Add(-time.Hour), now.Add(-time.Minute), screen)
		if got.State != ActivityWorking {
			t.Errorf("frame %c: got %s, want working", frame, got.State)
		}
	}
}

func TestScreenTail(t *testing.T) {
	raw := []byte("old\r\n\x1b[32mone\x1b[0m\r\n\r\n  two  \r\nthree\x1b[2K")
	if got := ScreenTail(raw, 3); strings.Join(got, "|") != "one|two|three" {
		t.Errorf("ScreenTail = %q", got)
	}
	if got := ScreenTail(raw, 10); strings.Join(got, "|") != "old|one|two|three" {
		t.Errorf("ScreenTail all = %q", got)
	}
	if ScreenTail(nil, 3) != nil || ScreenTail(raw, 0) != nil {
		t.Error("empty input or n should return nil")
	}
}
