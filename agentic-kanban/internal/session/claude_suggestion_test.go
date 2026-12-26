package session

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
)

// claudeBox frames Claude Code 2.1.354's input line as it draws it.
func claudeBox(input string) []string {
	rule := strings.Repeat("─", 100)
	return []string{rule, input, rule, "  ⏵⏵ auto mode on · ? for shortcuts"}
}

// claudeSuggested is an input line showing a suggested reply: the cursor
// inverts its first letter and the rest is faint.
func claudeSuggested(text string) string {
	return "❯\u00a0\x1b[7m" + text[:1] + "\x1b[27m\x1b[2m" + text[1:] + "\x1b[22m"
}

func TestClaudeSuggestedReply(t *testing.T) {
	// Captured from Claude Code 2.1.354: a finished turn with a suggested
	// reply, and its Bash permission prompt.
	captured := func(name string) []byte {
		raw, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	screen := func(lines ...string) []byte { return []byte(strings.Join(lines, "\r\n")) }
	// The screen of the session that refused two sends.
	finished := []string{
		"● Want me to fix those six?",
		"",
		"✻ Cooked for 2h 42m 45s · done 11:28 AM",
		strings.Repeat(" ", 96) + "1",
	}
	suggestion := "yes, fix those six under this ticket, backing them up first"

	now := time.Now()
	for _, tc := range []struct {
		name   string
		raw    []byte
		dialog bool
	}{
		{name: "captured suggestion", raw: captured("claude-suggested-reply.raw")},
		{name: "suggestion under a lone number", raw: screen(append(finished, claudeBox(claudeSuggested(suggestion))...)...)},
		{name: "suggestion with the terminal unfocused", raw: screen(claudeBox("❯\u00a0\x1b[2m" + suggestion + "\x1b[22m")...)},
		{name: "wrapped suggestion", raw: screen(claudeBox(claudeSuggested("yes, fix those six") + "\r\n  \x1b[2mbacking them up first\x1b[22m")...)},
		{name: "partial repaint without the box", raw: captured("claude-suggestion-partial-repaint.raw")},
		{name: "no box, plain space after the glyph", raw: screen("Done.", "", strings.Replace(claudeSuggested(suggestion), "\u00a0", " ", 1))},
		{name: "captured permission prompt", raw: captured("claude-permission-dialog.raw"), dialog: true},
		{name: "numbered menu", raw: screen("Do you want to make this edit?", "❯ 1. Yes", "  2. No", "Esc to cancel"), dialog: true},
		{name: "menu between rules", raw: screen(claudeBox("❯ 1. Yes")...), dialog: true},
		{name: "faint menu option", raw: screen(claudeBox("❯ \x1b[2m1. Yes\x1b[22m")...), dialog: true},
		// Not told apart from a dialog, so refused under a stored awaiting_perm.
		{name: "typed text", raw: screen(claudeBox("❯\u00a0yes, fix those\x1b[7m \x1b[27m")...), dialog: true},
		{name: "typed text, cursor on a letter", raw: screen(claudeBox("❯\u00a0\x1b[7my\x1b[27mes")...), dialog: true},
		{name: "true color is not faint", raw: screen(claudeBox("❯\u00a0\x1b[38;2;2;2;2myes\x1b[39m")...), dialog: true},
		{name: "faint option, plain space, no box", raw: screen("Pick one", "❯ \x1b[2m1. Yes\x1b[22m"), dialog: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := screenView{raw: tc.raw, cols: 120, rows: 40, lines: renderedTailLines(tc.raw, 120, 40), lastOutput: now.Add(-time.Minute)}
			wantTurn, wantActivity := turnIdle, ActivityWaitingForInput
			if tc.dialog {
				wantTurn, wantActivity = turnDialog, ActivityPromptBlocked
			}
			// Claude's idle reminder stores awaiting_perm a minute after a turn.
			got := classifyTurn(now, "claude", db.SessionStatusAwaitingPerm, v)
			if (got == turnDialog) != tc.dialog {
				t.Errorf("awaiting_perm: classifyTurn = %d, want dialog %v", got, tc.dialog)
			}
			info := ClassifyActivitySize(now, true, db.SessionStatusAwaitingPerm, "claude", now.Add(-time.Hour), v.lastOutput, tc.raw, 120, 40)
			if info.State != wantActivity {
				t.Errorf("activity = %q, want %q", info.State, wantActivity)
			}
			if !tc.dialog {
				if got := classifyTurn(now, "claude", db.SessionStatusIdle, v); got != wantTurn {
					t.Errorf("idle: classifyTurn = %d, want %d", got, wantTurn)
				}
				if !idlePromptShown("claude", tc.raw, 120, 40) {
					t.Error("idlePromptShown = false")
				}
			}
		})
	}
}
