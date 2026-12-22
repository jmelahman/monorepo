package api

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/director"
)

// userOnly refuses a request from a worker session or the director: the
// settings that steer the director are the user's to change.
func userOnly(r *http.Request, what string) error {
	if strings.TrimSpace(r.Header.Get(SessionIDHeader)) != "" {
		return fmt.Errorf("worker sessions may not %s", what)
	}
	if actor := strings.TrimSpace(r.Header.Get(ActorHeader)); actor != "" && actor != "user" {
		return fmt.Errorf("%s may not %s; only the user may", actor, what)
	}
	return nil
}

// memoryGuardChangeAllowed refuses a change to the job memory guard from
// anyone but the user and the director. The guard is a safety setting rather
// than a worker limit, so the director may set it.
func memoryGuardChangeAllowed(r *http.Request) error {
	if strings.TrimSpace(r.Header.Get(SessionIDHeader)) == "" && strings.TrimSpace(r.Header.Get(ActorHeader)) == director.Actor {
		return nil
	}
	return userOnly(r, "change the job memory guard")
}

// limitChangeUserOnly refuses a request from a worker session or the director
// that changes worker limits. Changing them is the user's decision; the error
// names the CLI command for the user to run.
func limitChangeUserOnly(r *http.Request, boardID int64, s director.Settings) error {
	if err := userOnly(r, "change worker limits"); err == nil {
		return nil
	}
	parts := make([]string, 0, 3)
	if s.MaxSessions != nil {
		parts = append(parts, "--max-sessions "+strconv.Itoa(*s.MaxSessions))
	}
	for _, limits := range []*map[string]int{s.HarnessLimits, s.HarnessLimitChanges} {
		if limits == nil {
			continue
		}
		for _, id := range slices.Sorted(maps.Keys(*limits)) {
			parts = append(parts, "--harness-limit "+id+"="+strconv.Itoa((*limits)[id]))
		}
	}
	if len(parts) == 0 {
		parts = append(parts, "--max-sessions N")
	}
	return limitChangeRefusal(r, "kanban board update "+strconv.FormatInt(boardID, 10)+" "+strings.Join(parts, " "))
}

// limitChangeRefusal is the refusal of a worker-limit change by an agent,
// naming the command for the user to run instead.
func limitChangeRefusal(r *http.Request, cmd string) error {
	who := "a worker session"
	if strings.TrimSpace(r.Header.Get(SessionIDHeader)) == "" {
		if actor := strings.TrimSpace(r.Header.Get(ActorHeader)); actor == director.Actor {
			who = "the director's session"
		} else if actor != "" {
			who = actor + "'s session"
		}
	}
	return fmt.Errorf("changing worker limits is the user's decision: this is %s; ask the user to run `%s` in their own terminal, not with `!` in the agent's terminal", who, cmd)
}

// actWords says in words what each board.Act is, for refusals.
var actWords = map[string]string{
	board.ActWorkers: "start or stop workers",
	board.ActJobs:    "submit jobs",
	board.ActLand:    "land tickets",
}

// directorMay refuses act when the request is the board's director's own
// (X-Kanban-Actor: director, no worker session) and the board's
// director.forbid lists it. The user, and worker sessions, aren't affected.
// paused reports whether the server-wide pause switch is on.
func (h *handlers) paused() bool { return h.director != nil && h.director.Paused() }

func (h *handlers) directorMay(r *http.Request, boardID int64, act string) error {
	if strings.TrimSpace(r.Header.Get(ActorHeader)) != director.Actor || strings.TrimSpace(r.Header.Get(SessionIDHeader)) != "" {
		return nil
	}
	if h.directorLimits(r.Context(), boardID).May(act) {
		return nil
	}
	return fmt.Errorf("the director may not %s on this board (director.forbid in board.json): ask the user to", actWords[act])
}

// sessionBoard returns the id of the board a session's ticket is on.
func (h *handlers) sessionBoard(ctx context.Context, sessionID int64) (int64, error) {
	sess, err := h.store.GetSession(ctx, sessionID)
	if err != nil {
		return 0, err
	}
	t, err := h.store.GetTicket(ctx, sess.TicketID)
	if err != nil {
		return 0, err
	}
	return t.BoardID, nil
}

// directorMaySession is directorMay for a route on a session.
func (h *handlers) directorMaySession(r *http.Request, act string) error {
	if strings.TrimSpace(r.Header.Get(ActorHeader)) != director.Actor {
		return nil
	}
	boardID, err := h.sessionBoard(r.Context(), pathID(r))
	if err != nil {
		return nil //nolint:nilerr // the route itself reports a missing session
	}
	return h.directorMay(r, boardID, act)
}
