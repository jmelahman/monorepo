package director

import (
	"context"
	"errors"
	"log"
	"os"
	"slices"

	"github.com/jmelahman/kanban/internal/board"
)

// autostartAction is what the server does with a board's director when it
// launches.
type autostartAction int

const (
	// autostartSkip leaves the director as it is.
	autostartSkip autostartAction = iota
	// autostartResume starts a director that was on before the server
	// stopped, resuming its conversation with the resume prompt.
	autostartResume
	// autostartFresh starts an operator-mode director that has never been
	// started or stopped on this server.
	autostartFresh
)

// autostartInput is everything the autostart decision looks at.
type autostartInput struct {
	// Saved reports whether the server has state for the board's director:
	// it has been started, stopped or configured here before.
	Saved bool
	// Enabled is the saved state's Enabled: it was on when the server
	// last stopped.
	Enabled bool
	// Limits are the board.json director settings, defaults filled in.
	Limits board.Director
	// Running reports whether the board's own director is already running.
	Running bool
	// RootRunning reports whether the repo-root director that runs the
	// board as one of its projects is running; a fresh start then would be
	// a second director for the same board.
	RootRunning bool
	// Paused reports whether everything is paused.
	Paused bool
	// Ordinary is false for boards the server keeps for its own purposes.
	Ordinary bool
}

// autostartDecision decides whether the server starts a board's director on
// launch. A director already running is never started twice; a board that
// opts out with director.autostart = false, or one stopped by hand (saved
// state, not enabled), is left alone; nothing starts while everything is
// paused.
func autostartDecision(in autostartInput) autostartAction {
	switch {
	case in.Paused, in.Running, !in.Limits.AutostartEnabled():
		return autostartSkip
	case in.Saved && in.Enabled:
		return autostartResume
	case !in.Saved && in.Ordinary && !in.RootRunning && in.Limits.Mode == board.ModeOperator:
		return autostartFresh
	default:
		return autostartSkip
	}
}

// Autostart starts the boards' directors when the server launches: every
// director that was on before a restart or redeploy is resumed with its
// conversation and the resume prompt, which goes to the director itself,
// and every operator-mode board that has never had a director here gets
// one. Boards with director.autostart = false are skipped. Errors are
// logged, never returned: a director that can't start must not stop the
// server. It returns the ids of the boards it started.
func (d *Director) Autostart(ctx context.Context) []int64 {
	if d.Paused() {
		log.Printf("director: autostart skipped: everything is paused")
		return nil
	}
	ids := d.boardIDs()
	if d.cfg.Store != nil {
		if boards, err := d.cfg.Store.ListBoards(ctx); err != nil {
			log.Printf("director: autostart: list boards: %v", err)
		} else {
			for _, b := range boards {
				ids = append(ids, b.ID)
			}
		}
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)

	// Resume first, so a repo-root director that comes back is running
	// before its project boards are considered for a fresh start.
	var started []int64
	for _, want := range []autostartAction{autostartResume, autostartFresh} {
		for _, id := range ids {
			if ctx.Err() != nil {
				return started
			}
			ok, err := d.autostartBoard(ctx, id, want)
			switch {
			case err != nil:
				log.Printf("director: board %d: autostart: %v", id, err)
			case ok:
				started = append(started, id)
			}
		}
	}
	if len(started) > 0 {
		log.Printf("director: autostarted %d director(s): boards %v", len(started), started)
	}
	return started
}

// autostartBoard starts the board's director when the autostart decision is
// want. The decision is made under the start/stop lock, so a director
// started or attached meanwhile isn't started twice.
func (d *Director) autostartBoard(ctx context.Context, boardID int64, want autostartAction) (bool, error) {
	d.life.Lock()
	defer d.life.Unlock()
	st, saved := d.loadSaved(boardID)
	b, _, fb, err := d.open(ctx, boardID)
	if err != nil {
		if want == autostartResume && st.Enabled {
			return false, err
		}
		// A board without files has no director to start.
		return false, nil
	}
	in := autostartInput{
		Saved:    saved,
		Enabled:  st.Enabled,
		Limits:   fb.Limits(),
		Running:  d.cfg.Sessions.AgentRunning(ptyID(boardID)),
		Paused:   d.Paused(),
		Ordinary: b.Kind == "",
	}
	if want == autostartFresh && !in.Running {
		in.RootRunning = d.RunningFor(ctx, boardID)
	}
	if autostartDecision(in) != want {
		return false, nil
	}
	if _, err := d.startLocked(ctx, boardID); err != nil {
		return false, err
	}
	return true, nil
}

// loadSaved is load, also reporting whether the board has saved state.
func (d *Director) loadSaved(boardID int64) (State, bool) {
	_, err := os.Stat(d.statePath(boardID))
	return d.load(boardID), !errors.Is(err, os.ErrNotExist)
}
