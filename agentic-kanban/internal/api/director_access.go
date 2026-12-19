package api

import (
	"context"
	"fmt"
	"net/http"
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
