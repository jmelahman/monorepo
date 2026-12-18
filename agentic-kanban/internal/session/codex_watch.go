package session

import (
	"time"

	"github.com/jmelahman/kanban/internal/harness"
)

// codexRolloutPoll is how often the Codex rollout watcher checks for a new
// rollout file and new JSONL records.
const codexRolloutPoll = 250 * time.Millisecond

// watchCodexRollout follows the Codex worker's rollout JSONL and reports its
// turn lifecycle through notify, since Codex has no lifecycle hooks kanban
// wires yet. It stops when the agent's PTY closes. If no rollout file ever
// appears it stays quiet, leaving terminal-output recency and the screen
// permission watcher as the fallback.
func (b *sessionPTY) watchCodexRollout(notify ActivityNotifier, codexHome string, before map[string]bool, since time.Time, workDir string) {
	b.watchCodexRolloutFrom(notify, "", 0, codexHome, before, since, workDir)
}

// watchCodexRolloutFrom is watchCodexRollout with an already-known rollout
// path and offset, used when recovering a detached Codex worker after a
// server restart. When path is empty it discovers a new rollout file.
func (b *sessionPTY) watchCodexRolloutFrom(notify ActivityNotifier, path string, offset int64, codexHome string, before map[string]bool, since time.Time, workDir string) {
	ticker := time.NewTicker(codexRolloutPoll)
	defer ticker.Stop()
	lastState := ""
	for range ticker.C {
		b.mu.Lock()
		closed := b.closed
		b.mu.Unlock()
		if closed {
			return
		}
		if path == "" {
			path = harness.CodexNewRollout(codexHome, before, since, workDir)
			if path == "" {
				continue
			}
		}
		events, next, err := harness.CodexReadEvents(path, offset)
		if err != nil {
			continue
		}
		offset = next
		for _, ev := range events {
			switch ev.State {
			case "working":
				if lastState != "working" {
					lastState = "working"
					notify(b.key.sessionID, "working", "")
				}
			case "finished":
				if lastState == "finished" {
					continue
				}
				lastState = "finished"
				notify(b.key.sessionID, "finished", ev.Summary)
			}
		}
	}
}
