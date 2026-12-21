package session

import (
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/harness"
	"github.com/jmelahman/kanban/internal/vtscreen"
)

// idleAtPrompt is stricter than SessionActivity's waiting-for-input
// heuristic: silence alone isn't permission to type into an agent.
// See REGRESSIONS.md: "A job finishing does not resume a waiting worker by itself".
// The recent-input guard also covers the gap before a submitted prompt's hook.
func (b *sessionPTY) idleAtPrompt(status string) bool {
	b.mu.Lock()
	if status != db.SessionStatusIdle || b.closed || !b.hasOutput ||
		b.typingLen > 0 || time.Since(b.lastInput) < time.Second {
		b.mu.Unlock()
		return false
	}
	raw, cols, rows := b.buf.Snapshot(), b.cols, b.rows
	b.mu.Unlock()
	return idlePromptShown(b.harness, raw, int(cols), int(rows))
}

func idlePromptShown(harnessID string, raw []byte, cols, rows int) bool {
	// Read the current screen rather than matching a stale footer in raw
	// PTY history. See REGRESSIONS.md: "OpenCode can report finished during a spinner redraw".
	lines := screenTailLines([]byte(vtscreen.Render(raw, cols, rows)))
	if len(lines) == 0 || looksPromptBlocked(lines) {
		return false
	}
	switch harnessID {
	case "agy":
		if AgyBackgroundTasksRunning(raw) {
			return false
		}
	case "opencode":
		if OpenCodeBusyLine(lines[0]) {
			return false
		}
		for _, line := range lines[:min(5, len(lines))] {
			if strings.Contains(line, harness.OpencodeReadyMarker) {
				return true
			}
		}
	}
	return looksWaitingForInput(harnessID, lines)
}
