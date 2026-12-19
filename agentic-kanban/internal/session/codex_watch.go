package session

import (
	"log"
	"time"

	"github.com/jmelahman/kanban/internal/harness"
)

// Codex rollout watchers poll quickly right after start, back off while
// nothing appears or changes, and stop looking for a rollout after the
// timeout so a missing rollout does not leave a goroutine polling forever.
const (
	codexRolloutPollMin = 250 * time.Millisecond
	codexRolloutPollMax = 2 * time.Second
	codexRolloutTimeout = 10 * time.Minute
)

type codexWatchTiming struct {
	min, max, timeout time.Duration
}

var defaultCodexWatchTiming = codexWatchTiming{
	min:     codexRolloutPollMin,
	max:     codexRolloutPollMax,
	timeout: codexRolloutTimeout,
}

func nextCodexDelay(delay, limit time.Duration) time.Duration {
	delay *= 2
	if delay > limit {
		delay = limit
	}
	return delay
}

// watchCodexRollout follows the Codex worker's rollout JSONL and reports its
// turn lifecycle through notify, since Codex has no lifecycle hooks kanban
// wires yet. It stops when the agent's PTY closes. If no rollout file ever
// appears it stays quiet until the discovery timeout, leaving terminal-output
// recency and the screen permission watcher as the fallback.
func (b *sessionPTY) watchCodexRollout(notify ActivityNotifier, record TurnNotifier, codexHome string, before map[string]bool, since time.Time, workDir string) {
	b.watchCodexRolloutFrom(notify, record, "", 0, codexHome, before, since, workDir)
}

// watchCodexRolloutFrom is watchCodexRollout with an already-known rollout
// path and offset, used when recovering a detached Codex worker after a
// server restart. When path is empty it discovers a new rollout file.
func (b *sessionPTY) watchCodexRolloutFrom(notify ActivityNotifier, record TurnNotifier, path string, offset int64, codexHome string, before map[string]bool, since time.Time, workDir string) {
	b.watchCodexRolloutWithTiming(notify, record, path, offset, codexHome, before, since, workDir, defaultCodexWatchTiming)
}

func (b *sessionPTY) watchCodexRolloutWithTiming(notify ActivityNotifier, record TurnNotifier, path string, offset int64, codexHome string, before map[string]bool, since time.Time, workDir string, timing codexWatchTiming) {
	if timing.min <= 0 {
		timing.min = codexRolloutPollMin
	}
	if timing.max < timing.min {
		timing.max = timing.min
	}
	if timing.timeout <= 0 {
		timing.timeout = codexRolloutTimeout
	}
	start := time.Now()
	delay := timing.min
	first := delay
	if path == "" && first > timing.timeout {
		first = timing.timeout
	}
	timer := time.NewTimer(first)
	defer timer.Stop()
	lastState := ""
	var (
		turnReader     *harness.CodexRolloutReader
		lastTurnOffset int64 = -1
	)
	for {
		<-timer.C
		b.mu.Lock()
		closed := b.closed
		b.mu.Unlock()
		if closed {
			return
		}
		discovered := path != ""
		if !discovered {
			path = harness.CodexNewRollout(codexHome, before, since, workDir)
			if path == "" {
				elapsed := time.Since(start)
				if elapsed >= timing.timeout {
					log.Printf("session %d: codex rollout watcher gave up after %s without finding a rollout", b.key.sessionID, timing.timeout)
					return
				}
				delay = nextCodexDelay(delay, timing.max)
				wait := delay
				if remaining := timing.timeout - elapsed; wait > remaining {
					wait = remaining
				}
				timer.Reset(wait)
				continue
			}
			delay = timing.min
		}
		// The turn reader starts at the beginning of the discovered rollout
		// even when recovery skipped to the latest offset for activity: turn
		// persistence is idempotent by (session, turn), so re-reading old
		// turns after a restart updates them in place instead of duplicating
		// evidence or replaying activity notifications.
		if turnReader == nil && record != nil {
			turnReader = harness.NewCodexRolloutReader(path)
		}
		if turnReader != nil {
			if turns, err := turnReader.Read(); err == nil {
				if off := turnReader.Offset(); off != lastTurnOffset && len(turns) > 0 {
					lastTurnOffset = off
					record(b.key.sessionID, turns)
					if len(turns) > 0 && discovered {
						delay = timing.min
					}
				}
			}
		}
		events, next, err := harness.CodexReadEvents(path, offset)
		if err != nil {
			delay = nextCodexDelay(delay, timing.max)
			timer.Reset(delay)
			continue
		}
		offset = next
		if len(events) > 0 {
			delay = timing.min
		} else if discovered {
			delay = nextCodexDelay(delay, timing.max)
		}
		for _, ev := range events {
			switch ev.State {
			case "working":
				if lastState != "working" {
					lastState = "working"
					if notify != nil {
						notify(b.key.sessionID, "working", "")
					}
				}
			case "finished":
				if lastState == "finished" {
					continue
				}
				lastState = "finished"
				if notify != nil {
					notify(b.key.sessionID, "finished", ev.Summary)
				}
			}
		}
		timer.Reset(delay)
	}
}
