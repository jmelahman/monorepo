package session

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
)

func TestClassifyTurn(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name, harness, status string
		lines                 []string // top to bottom
		quiet                 time.Duration
		want                  turnState
	}{
		{"claude idle", "claude", db.SessionStatusIdle, []string{"❯", "? for shortcuts"}, time.Minute, turnIdle},
		{"claude busy footer beats an idle hook", "claude", db.SessionStatusIdle, []string{"❯", "esc to interrupt"}, time.Second, turnBusy},
		{"claude spinner hint", "claude", "", []string{"✻ Cogitating… (12s · esc to interrupt)", "❯"}, time.Second, turnBusy},
		{"claude prose about the key", "claude", db.SessionStatusIdle, []string{"Press esc to interrupt a turn.", "❯"}, time.Minute, turnIdle},
		{"claude working hook, live screen", "claude", db.SessionStatusWorking, []string{"❯"}, time.Second, turnBusy},
		{"claude working hook, silent screen", "claude", db.SessionStatusWorking, []string{"❯"}, time.Minute, turnUnknown},
		{"claude edit dialog", "claude", db.SessionStatusWorking, []string{"Do you want to make this edit?", "❯ 1. Yes", "Esc to cancel"}, time.Second, turnDialog},
		{"codex idle over a stale hook", "codex", db.SessionStatusWorking, []string{"› Ask Codex to do anything"}, time.Second, turnIdle},
		{"codex busy", "codex", db.SessionStatusIdle, []string{"• Working (3s • esc to interrupt)", "› Ask Codex to do anything"}, time.Second, turnBusy},
		{"codex finished turn with approve this one and bare prompt", "codex", db.SessionStatusIdle, []string{
			"› Please review and approve this one.",
			"• Checked the changes",
			"Stopped for your review.",
			"Friction: interrupted shell sessions and a read-only Go cache; resolved and reported.",
			"›",
			"               ? for shortcuts",
		}, time.Minute, turnIdle},
		{"codex finished turn with approve this one and shortcut footer only", "codex", db.SessionStatusIdle, []string{
			"› Please review and approve this one.",
			"• Checked the changes",
			"Stopped for your review.",
			"Friction: interrupted shell sessions and a read-only Go cache; resolved and reported.",
			"               ? for shortcuts",
		}, time.Minute, turnUnknown},
		{"codex finished turn quoting prompt and footer text", "codex", db.SessionStatusIdle, []string{
			"Fixed handling of \"Do you want to proceed?\" and \"Press enter to confirm or esc to cancel\".",
			"Stopped for your review.",
			"› Ask Codex to do anything",
			"? for shortcuts",
		}, time.Minute, turnIdle},
		{"codex real approval dialog above Ask Codex placeholder", "codex", db.SessionStatusWorking, []string{
			"Would you like to run the following command?",
			"$ rm -rf node_modules",
			"1. Yes, proceed (y)",
			"2. No, and tell Codex what to do differently (esc)",
			"Press enter to confirm or esc to cancel",
			"› Ask Codex to do anything",
			"? for shortcuts",
		}, time.Second, turnDialog},
		{"codex real approval dialog ending on numbered option", "codex", db.SessionStatusWorking, []string{
			"Would you like to run the following command?",
			"$ rm -rf node_modules",
			"1. Yes, proceed (y)",
			"2. No, and tell Codex what to do differently (esc)",
			"? for shortcuts",
		}, time.Second, turnDialog},
		{"opencode busy", "opencode", "", []string{"⠋ esc interrupt"}, time.Second, turnBusy},
		{"opencode question", "opencode", db.SessionStatusWorking, []string{"Which one?", "enter submit  esc dismiss"}, time.Second, turnDialog},
		{"claude prompt quoted above the input box", "claude", db.SessionStatusIdle, []string{"Do you want to proceed?", "❯", "? for shortcuts"}, time.Minute, turnUnknown},
		{"claude dismissed prompt, stale hook", "claude", db.SessionStatusAwaitingPerm, []string{"❯"}, time.Minute, turnUnknown},
		{"opencode prompt quoted above a finished turn", "opencode", db.SessionStatusIdle, []string{"permission required", "Build · Sonnet · 12.1s", "ctrl+p commands"}, time.Minute, turnIdle},
		{"agy running turn", "agy", db.SessionStatusWorking, []string{"⣯  Generating.", "esc to cancel"}, time.Second, turnBusy},
		{"agy running turn with bare composer box", "agy", db.SessionStatusWorking, []string{
			"⣟  Working...",
			"────────────────────",
			">",
			"────────────────────",
			"esc to cancel · accept-edits",
		}, time.Second, turnBusy},
		{"agy running command with background tasks and placeholder", "agy", db.SessionStatusWorking, []string{
			"⢿  Running command... 2s",
			"────────────────────",
			"> Accept-edits mode: file edits auto-approved (shift+tab to cycle)",
			"────────────────────",
			"● [19:48:24] sleep 30 running",
			"● [19:48:25] sleep 60 running",
			"────────────────────",
			"esc to cancel · accept-edits · 2 task(s) · /tasks",
		}, time.Second, turnBusy},
		{"agy background task row", "agy", db.SessionStatusWorking, []string{">", "  ● [08:53:11] bash tests/run.sh running", "  ? for shortcuts · 1 task(s)"}, time.Minute, turnBusy},
		{"agy background task row over stale awaiting_perm", "agy", db.SessionStatusAwaitingPerm, []string{">", "  ● [08:53:11] bash tests/run.sh running", "  ? for shortcuts · 1 task(s)"}, time.Minute, turnBusy},
		{"agy background task row echoing prompt words", "agy", db.SessionStatusWorking, []string{">", `  ● [08:53:11] bash -c 'grep "run this command?" foo' running`, "  ? for shortcuts · 1 task(s)"}, time.Minute, turnBusy},
		{"agy prompt quoted above composer", "agy", db.SessionStatusWorking, []string{"Do you want to proceed?", ">", "  ● [08:53:11] bash tests/run.sh running", "  ? for shortcuts · 1 task(s)"}, time.Second, turnBusy},
		{"agy permission prompt alongside background task", "agy", db.SessionStatusWorking, []string{"Requesting permission for:", "   ls", "Run this command?", "> 1. Yes, run command", "  ● [08:53:11] bash tests/run.sh running", "  esc to cancel · 1 task(s)"}, time.Second, turnDialog},
		{"agy question alongside task count", "agy", db.SessionStatusWorking, []string{"Which one?", "  esc to cancel · 1 task(s)"}, time.Second, turnDialog},
		{"agy question after earlier spinner frame", "agy", db.SessionStatusWorking, []string{"⣯  Generating.", "Which one?", "esc to cancel"}, time.Second, turnDialog},
		{"agy unboxed task row with braille glyph does not mask dialog", "agy", db.SessionStatusWorking, []string{"  ● [08:53:11] echo ⣯ running", "  esc to cancel · 1 task(s)"}, time.Second, turnDialog},
		{"agy dialog option inside rules after spinner", "agy", db.SessionStatusWorking, []string{"⣯  Generating.", "────────────────────", "> 1. Option A", "────────────────────", "esc to cancel"}, time.Second, turnDialog},
		{"agy question", "agy", "", []string{"Which one?", "esc to cancel"}, time.Second, turnDialog},
		{"blank screen", "claude", db.SessionStatusIdle, nil, time.Minute, turnUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(strings.Join(tc.lines, "\r\n"))
			v := screenView{raw: raw, cols: 120, rows: 40, lines: renderedTailLines(raw, 120, 40), lastOutput: now.Add(-tc.quiet)}
			if got := classifyTurn(now, tc.harness, tc.status, v); got != tc.want {
				t.Fatalf("classifyTurn = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestClassifyTurnCapturedAgyScreens(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name, file, status string
		want               turnState
	}{
		{"running command with background task (working)", "testdata/agy-running-command-with-bg-task.raw", db.SessionStatusWorking, turnBusy},
		{"running command with background task (stale awaiting_perm)", "testdata/agy-running-command-with-bg-task.raw", db.SessionStatusAwaitingPerm, turnBusy},
		{"running command with background task (standalone)", "testdata/agy-running-command-with-bg-task.raw", "", turnBusy},
		{"running turn with bare composer (working)", "testdata/agy-running-turn-bare-prompt.raw", db.SessionStatusWorking, turnBusy},
		{"running turn with bare composer (stale awaiting_perm)", "testdata/agy-running-turn-bare-prompt.raw", db.SessionStatusAwaitingPerm, turnBusy},
		{"running turn with bare composer (standalone)", "testdata/agy-running-turn-bare-prompt.raw", "", turnBusy},
		{"run command permission prompt", "testdata/agy-run-command-prompt.raw", db.SessionStatusWorking, turnDialog},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := os.ReadFile(tc.file)
			if err != nil {
				t.Fatal(err)
			}
			v := screenView{raw: raw, cols: 120, rows: 40, lines: renderedTailLines(raw, 120, 40), lastOutput: now.Add(-time.Second)}
			if got := classifyTurn(now, "agy", tc.status, v); got != tc.want {
				t.Fatalf("classifyTurn = %d, want %d (lines=%q)", got, tc.want, v.lines[:min(len(v.lines), 8)])
			}
		})
	}
}
