package session

import (
	"slices"
	"time"

	"github.com/jmelahman/kanban/internal/db"
)

// idleAtPrompt is stricter than SessionActivity's waiting-for-input
// heuristic: silence alone isn't permission to type into an agent.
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
	// PTY history.
	lines := renderedTailLines(raw, cols, rows)
	lines = lines[:min(len(lines), promptTailLines)]
	if len(lines) == 0 || promptBlockedFor(harnessID, lines) {
		return false
	}
	switch harnessID {
	case "agy":
		if AgyBackgroundTasksRunning(raw, cols, rows) {
			return false
		}
	case "claude":
		if ClaudeBackgroundTasksRunning(raw, cols, rows) {
			return false
		}
	case "codex":
		if codexBusy(lines) {
			return false
		}
	case "opencode":
		if OpenCodeBusyLines(lines) {
			return false
		}
		if opencodeReadyFooter(lines) {
			return true
		}
		if slices.ContainsFunc(lines[:min(renderedPromptLines, len(lines))], isOpencodeTurnCompleteLine) {
			return true
		}
	}
	return looksWaitingForInput(harnessID, lines)
}
