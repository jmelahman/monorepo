package session

import (
	"os"
	"strings"
	"testing"
	"time"
)

// agyRunCommandPrompt is the tail of a real agy 1.5.21 terminal, captured
// from a PTY after asking it (in accept-edits mode, without
// --dangerously-skip-permissions) to run `ls`: it ends on agy's
// "Requesting permission for: ls / Run this command?" dialog.
func agyRunCommandPrompt(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile("testdata/agy-run-command-prompt.raw")
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestAgyRunCommandPromptIsPromptBlocked(t *testing.T) {
	screen := agyRunCommandPrompt(t)
	if !permissionPromptShown(screen) {
		t.Errorf("permissionPromptShown = false; tail lines: %q", screenTailLines(screen))
	}

	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	got := ClassifyActivity(now, true, "working", "agy", now.Add(-time.Minute), now.Add(-10*time.Second), screen)
	if got.State != ActivityPromptBlocked {
		t.Errorf("ClassifyActivity = %q; want %q", got.State, ActivityPromptBlocked)
	}
	// Still drawing it: not yet blocked.
	got = ClassifyActivity(now, true, "working", "agy", now.Add(-time.Minute), now.Add(-time.Second), screen)
	if got.State != ActivityWorking {
		t.Errorf("ClassifyActivity right after output = %q; want %q", got.State, ActivityWorking)
	}
}

func TestCodexApprovalPromptIsPromptBlocked(t *testing.T) {
	screen := []byte("Would you like to run the following command?\r\n$ rm -rf node_modules\r\n\r\n" +
		"1. Yes, proceed (y)\r\n2. Yes, and don't ask again for commands that start with `rm` (p)\r\n" +
		"3. No, and tell Codex what to do differently (esc)\r\n\r\nPress enter to confirm or esc to cancel\r\n")
	if !permissionPromptShown(screen) {
		t.Fatalf("permissionPromptShown = false for Codex approval dialog; tail: %q", screenTailLines(screen))
	}
	if prompt := PermissionPromptText(screen, 120, 40); !strings.Contains(prompt, "$ rm -rf node_modules") {
		t.Errorf("visible dialog lacks requested command: %q", prompt)
	}
	if !permissionPromptShownFor("codex", screen, 120, 40) {
		t.Error("permissionPromptShownFor(codex) = false for Codex approval dialog")
	}
	withFooter := append(append([]byte(nil), screen...), []byte("\r\n  \x1b[1m› Ask Codex to do anything\x1b[0m\r\n\r\n  \x1b[2m? for shortcuts\x1b[0m\r\n")...)
	if !permissionPromptShownFor("codex", withFooter, 120, 40) {
		t.Error("permissionPromptShownFor(codex) = false when Ask Codex placeholder sits below dialog")
	}
}

func TestCodexPermissionPromptIgnoresFinishedTurnText(t *testing.T) {
	screen := []byte("› Review the diff and approve this one.\r\n\r\n" +
		"• Checked Do you want to proceed? and permission required\r\n" +
		"• Verified review notes\r\n\r\n" +
		"Stopped for your review.\r\n\r\n" +
		"Friction: interrupted shell sessions and a read-only Go cache; resolved and reported.\r\n\r\n" +
		"               \x1b[2m? for shortcuts\x1b[0m\r\n")
	if permissionPromptShownFor("codex", screen, 120, 40) {
		t.Error("permissionPromptShownFor(codex) = true for finished turn containing approve this one")
	}
}

func TestPermissionPromptShownIgnoresAnsweredPrompt(t *testing.T) {
	// The prompt was answered and agy is back at its input: the dialog's text
	// is still in the scrollback, but the ready footer is the screen's end.
	screen := append(agyRunCommandPrompt(t), []byte("\r\n\x1b[94m●\x1b[m Ran ls\r\n\x1b[94m>\x1b[m \r\n\x1b[2m?\x1b[1Cfor\x1b[1Cshortcuts\x1b[m\r\n")...)
	if permissionPromptShown(screen) {
		t.Errorf("permissionPromptShown = true at the input prompt; tail lines: %q", screenTailLines(screen))
	}
	if prompt := PermissionPromptText(screen, 120, 40); prompt != "" {
		t.Errorf("answered prompt was captured for scoring: %q", prompt)
	}
}

func TestPermissionPromptShownIgnoresAgyBackgroundTaskRow(t *testing.T) {
	// The bullet is wrapped in ANSI color, so screenTailLines splits it from
	// "[HH:MM:SS] ... running".
	screen := []byte("\x1b[94m●\x1b[m [08:53:11] bash -c 'grep \"run this command?\" foo' running\r\n" +
		"  \x1b[2m?\x1b[1Cfor\x1b[1Cshortcuts · 1 task(s)\x1b[m\r\n")
	if permissionPromptShown(screen) {
		t.Errorf("permissionPromptShown = true for agy task row; tail lines: %q", screenTailLines(screen))
	}
	if prompt := PermissionPromptText(screen, 120, 40); prompt != "" {
		t.Errorf("task row was captured as permission prompt: %q", prompt)
	}
}

func TestPermissionPromptShownKeepsAgyPromptWithBackgroundTask(t *testing.T) {
	screen := append(agyRunCommandPrompt(t), []byte("\r\n\x1b[94m●\x1b[m [08:53:11] bash tests/run.sh running\r\n1 task(s)\r\n")...)
	if !permissionPromptShown(screen) {
		t.Errorf("permissionPromptShown = false with real agy prompt and task row; tail lines: %q", screenTailLines(screen))
	}
	if prompt := PermissionPromptText(screen, 120, 40); !strings.Contains(prompt, "Run this command?") {
		t.Errorf("PermissionPromptText = %q, want real prompt text", prompt)
	}
}
