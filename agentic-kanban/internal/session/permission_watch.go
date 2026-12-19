package session

import (
	"time"

	"github.com/jmelahman/kanban/internal/harness"
)

// permissionPoll is how often an agent's screen is checked for a permission
// prompt.
const permissionPoll = time.Second

// PermissionNotifier is told when an agent's screen starts (waiting=true) or
// stops (waiting=false) showing a permission prompt.
type PermissionNotifier func(sessionID int64, waiting bool)

// SetPermissionNotifier registers fn to hear about permission prompts on the
// screens of agents whose harness has no hook for them (see
// harness.Harness.WatchPermissionPrompt). Call it before sessions start.
func (m *Manager) SetPermissionNotifier(fn PermissionNotifier) {
	m.brokers.mu.Lock()
	m.brokers.onPermission = fn
	m.brokers.mu.Unlock()
}

// ActivityNotifier reports turn lifecycle states ("working", "finished") from
// a harness the server observes itself because the CLI has no hooks wired.
type ActivityNotifier func(sessionID int64, state, summary string)

// SetActivityNotifier registers fn to hear rollout-derived turn activity from
// harnesses that need a server-side watcher (currently Codex). Call it before
// sessions start.
func (m *Manager) SetActivityNotifier(fn ActivityNotifier) {
	m.brokers.mu.Lock()
	m.brokers.onActivity = fn
	m.brokers.mu.Unlock()
}

// TurnNotifier receives observed per-turn Codex rollout metadata for a worker
// session. It carries only turn identity, model, timestamps, status and token
// counts, never prompt/response transcript content.
type TurnNotifier func(sessionID int64, turns []harness.CodexTurn)

// SetTurnNotifier replaces the manager's default persisted-turn recorder.
// Tests may use it to observe emitted turns; production leaves the default
// store-backed recorder in place.
func (m *Manager) SetTurnNotifier(fn TurnNotifier) {
	m.brokers.mu.Lock()
	m.brokers.onTurns = fn
	m.brokers.onTurnsSet = true
	m.brokers.mu.Unlock()
}

// watchesPermission reports whether an agent PTY of harnessID gets a
// permission watcher.
func watchesPermission(kind, harnessID string) bool {
	return kind == "agent" && harness.IsKnown(harnessID) && harness.Get(harnessID).WatchPermissionPrompt
}

// watchPermission reports the agent as waiting once a permission prompt has
// stayed on its screen for grace with no new output, and as
// working again once the prompt is gone. It returns when the PTY closes.
// Some agents (agy) fire no hook when they stop to ask before running a
// command, so the screen is the only sign the worker needs someone.
// See REGRESSIONS.md: "Antigravity's permission prompts fire no hook".
func (b *sessionPTY) watchPermission(notify PermissionNotifier, poll, grace time.Duration) {
	waiting := false
	for {
		time.Sleep(poll)
		b.mu.Lock()
		closed := b.closed
		lastOutput := b.lastOutput
		screen := b.buf.Snapshot()
		b.mu.Unlock()
		if closed {
			return
		}
		shown := permissionPromptShown(screen)
		switch {
		case !waiting && shown && time.Since(lastOutput) >= grace:
			waiting = true
			notify(b.key.sessionID, true)
		case waiting && !shown:
			waiting = false
			notify(b.key.sessionID, false)
		}
	}
}
