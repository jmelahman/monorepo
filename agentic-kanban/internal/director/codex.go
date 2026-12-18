package director

import (
	"log"
	"time"

	"github.com/jmelahman/kanban/internal/harness"
)

const (
	codexWatchPollMin = 250 * time.Millisecond
	codexWatchPollMax = 2 * time.Second
	codexWatchTimeout = 10 * time.Minute
)

type codexWatchTiming struct {
	min, max, timeout time.Duration
}

var defaultCodexWatchTiming = codexWatchTiming{
	min:     codexWatchPollMin,
	max:     codexWatchPollMax,
	timeout: codexWatchTimeout,
}

func nextCodexWatchDelay(delay, limit time.Duration) time.Duration {
	delay *= 2
	if delay > limit {
		delay = limit
	}
	return delay
}

type codexStart struct {
	home, cwd string
	before    map[string]bool
	since     time.Time
}

func (s *codexStart) find() (string, string) {
	path := harness.CodexNewRollout(s.home, s.before, s.since, s.cwd)
	if path == "" {
		return "", ""
	}
	return harness.CodexSessionID(path, s.cwd), path
}

// Capture even if nobody polls Status. Serialize the read-modify-write with
// Start and Stop, and never let an earlier launch claim a later rollout.
func (d *Director) watchCodex(boardID int64, start *codexStart) {
	d.watchCodexWithTiming(boardID, start, defaultCodexWatchTiming)
}

func (d *Director) watchCodexWithTiming(boardID int64, start *codexStart, timing codexWatchTiming) {
	if timing.min <= 0 {
		timing.min = codexWatchPollMin
	}
	if timing.max < timing.min {
		timing.max = timing.min
	}
	if timing.timeout <= 0 {
		timing.timeout = codexWatchTimeout
	}
	started := time.Now()
	delay := timing.min
	first := min(delay, timing.timeout)
	timer := time.NewTimer(first)
	defer timer.Stop()
	for {
		<-timer.C
		// Walk the sessions directory outside the lock shared by all boards.
		id, path := start.find()
		d.life.Lock()
		if d.codex[boardID] != start {
			d.life.Unlock()
			return
		}
		if id == "" {
			elapsed := time.Since(started)
			if elapsed >= timing.timeout {
				delete(d.codex, boardID)
				d.life.Unlock()
				log.Printf("director: board %d: codex rollout watcher gave up after %s without finding a rollout", boardID, timing.timeout)
				return
			}
		}
		done := !d.cfg.Sessions.AgentRunning(ptyID(boardID))
		if id != "" {
			st := d.load(boardID)
			if st.agent() != "codex" {
				delete(d.codex, boardID)
				d.life.Unlock()
				return
			}
			st.CodexSessionID, st.codexPath = id, path
			if err := d.save(boardID, st); err != nil {
				log.Printf("director: board %d: %v", boardID, err)
			} else {
				done = true
			}
		}
		if done {
			delete(d.codex, boardID)
			d.life.Unlock()
			return
		}
		d.life.Unlock()
		if id != "" {
			delay = timing.min
		} else {
			delay = nextCodexWatchDelay(delay, timing.max)
			if remaining := timing.timeout - time.Since(started); delay > remaining && remaining > 0 {
				delay = remaining
			}
		}
		timer.Reset(delay)
	}
}

// A short session can finish before the first poll. Caller holds life.
func (d *Director) finishCodex(boardID int64, st *State) {
	if start := d.codex[boardID]; start != nil {
		if id, path := start.find(); id != "" {
			st.CodexSessionID, st.codexPath = id, path
		}
		delete(d.codex, boardID)
	}
}
