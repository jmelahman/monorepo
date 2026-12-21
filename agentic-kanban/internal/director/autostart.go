package director

import (
	"context"
	"log"
	"strings"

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
)

// autostartInput is everything the autostart decision looks at.
type autostartInput struct {
	// Enabled is the saved state's Enabled: the director was on when the
	// server last stopped.
	Enabled bool
	// Limits are the board.json director settings, defaults filled in.
	Limits board.Director
	// Running reports whether the board's director is already running.
	Running bool
	// Paused reports whether everything is paused.
	Paused bool
}

// autostartDecision decides whether the server starts a board's director on
// launch. Only a director that was on before the server stopped is resumed:
// nothing new is spawned for a board that never had one or whose director was
// stopped by hand. A director already running is never started twice, a
// board that opts out with director.autostart = false is left alone, and
// nothing starts while everything is paused.
func autostartDecision(in autostartInput) autostartAction {
	if in.Paused || in.Running || !in.Enabled || !in.Limits.AutostartEnabled() {
		return autostartSkip
	}
	return autostartResume
}

// Autostart resumes, when the server launches, every board's director that
// was on before a restart or redeploy: its conversation is resumed and the
// resume prompt goes to the director itself. Boards with
// director.autostart = false are skipped, and nothing new is spawned. Errors
// are logged, never returned: a director that can't start must not stop the
// server. It returns the ids of the boards it started.
func (d *Director) Autostart(ctx context.Context) []int64 {
	if d.Paused() {
		log.Printf("director: autostart skipped: everything is paused")
		return nil
	}
	// Build the resumed-state summary once per restart and hand the same text
	// to every director autostarted now. Manual start and a later Autostart
	// call don't pass one, so each director sees it exactly once.
	summary := d.resumedSummaryPrompt(ctx)
	var started []int64
	for _, id := range d.boardIDs() {
		if ctx.Err() != nil {
			return started
		}
		ok, err := d.autostartBoard(ctx, id, summary)
		switch {
		case err != nil:
			log.Printf("director: board %d: autostart: %v", id, err)
		case ok:
			started = append(started, id)
		}
	}
	if len(started) > 0 {
		log.Printf("director: autostarted %d director(s): boards %v", len(started), started)
	}
	return started
}

// resumedSummaryPrompt renders the restart summary for the resume prompt, or
// empty if it can't be built.
func (d *Director) resumedSummaryPrompt(ctx context.Context) string {
	summary, err := d.ResumedSummary(ctx)
	if err != nil {
		log.Printf("director: autostart resumed summary: %v", err)
		return ""
	}
	return strings.TrimSpace(summary.Text())
}

// autostartBoard resumes the board's director when the autostart decision
// says so. The decision is made under the start/stop lock, so a director
// started or attached meanwhile isn't started twice.
func (d *Director) autostartBoard(ctx context.Context, boardID int64, summary string) (bool, error) {
	d.life.Lock()
	defer d.life.Unlock()
	st := d.load(boardID)
	if !st.Enabled {
		return false, nil
	}
	_, _, fb, err := d.open(ctx, boardID)
	if err != nil {
		return false, err
	}
	in := autostartInput{
		Enabled: st.Enabled,
		Limits:  fb.Limits(),
		Running: d.cfg.Sessions.AgentRunning(ptyID(boardID)),
		Paused:  d.Paused(),
	}
	if autostartDecision(in) != autostartResume {
		return false, nil
	}
	if _, err := d.startLockedWithSummary(ctx, boardID, summary); err != nil {
		return false, err
	}
	return true, nil
}
