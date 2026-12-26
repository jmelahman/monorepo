package session

import (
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
		{"opencode busy", "opencode", "", []string{"⠋ esc interrupt"}, time.Second, turnBusy},
		{"opencode question", "opencode", db.SessionStatusWorking, []string{"Which one?", "enter submit  esc dismiss"}, time.Second, turnDialog},
		{"claude prompt quoted above the input box", "claude", db.SessionStatusIdle, []string{"Do you want to proceed?", "❯", "? for shortcuts"}, time.Minute, turnUnknown},
		{"claude dismissed prompt, stale hook", "claude", db.SessionStatusAwaitingPerm, []string{"❯"}, time.Minute, turnUnknown},
		{"opencode prompt quoted above a finished turn", "opencode", db.SessionStatusIdle, []string{"permission required", "Build · Sonnet · 12.1s", "ctrl+p commands"}, time.Minute, turnIdle},
		{"agy running turn", "agy", db.SessionStatusWorking, []string{"⣯  Generating.", "esc to cancel"}, time.Second, turnBusy},
		{"agy background task row", "agy", db.SessionStatusWorking, []string{">", "  ● [08:53:11] bash tests/run.sh running", "  ? for shortcuts · 1 task(s)"}, time.Minute, turnBusy},
		{"agy background task row over stale awaiting_perm", "agy", db.SessionStatusAwaitingPerm, []string{">", "  ● [08:53:11] bash tests/run.sh running", "  ? for shortcuts · 1 task(s)"}, time.Minute, turnBusy},
		{"agy background task row echoing prompt words", "agy", db.SessionStatusWorking, []string{">", `  ● [08:53:11] bash -c 'grep "run this command?" foo' running`, "  ? for shortcuts · 1 task(s)"}, time.Minute, turnBusy},
		{"agy prompt quoted above composer", "agy", db.SessionStatusWorking, []string{"Do you want to proceed?", ">", "  ● [08:53:11] bash tests/run.sh running", "  ? for shortcuts · 1 task(s)"}, time.Second, turnBusy},
		{"agy permission prompt alongside background task", "agy", db.SessionStatusWorking, []string{"Requesting permission for:", "   ls", "Run this command?", "> 1. Yes, run command", "  ● [08:53:11] bash tests/run.sh running", "  esc to cancel · 1 task(s)"}, time.Second, turnDialog},
		{"agy question alongside task count", "agy", db.SessionStatusWorking, []string{"Which one?", "  esc to cancel · 1 task(s)"}, time.Second, turnDialog},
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
