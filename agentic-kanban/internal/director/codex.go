package director

import (
	"log"
	"time"

	"github.com/jmelahman/kanban/internal/harness"
)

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
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for range ticker.C {
		// Walk the sessions directory outside the lock shared by all boards.
		id, path := start.find()
		d.life.Lock()
		if d.codex[boardID] != start {
			d.life.Unlock()
			return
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
