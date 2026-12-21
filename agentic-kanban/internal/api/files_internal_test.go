package api

import (
	"testing"

	"github.com/jmelahman/kanban/internal/db"
)

// TestActiveSessionsByTicketKeepsLiveSessionWithDuplicates covers a ticket
// with more than one session row: history must never hide the live one,
// whatever order the rows arrive in. The schema keeps ticket_id unique today,
// so construct the slice directly rather than through UpsertSession.
func TestActiveSessionsByTicketKeepsLiveSessionWithDuplicates(t *testing.T) {
	h := &handlers{}
	live := db.Session{ID: 11, TicketID: 7, Status: db.SessionStatusStarting}
	exited := db.Session{ID: 12, TicketID: 7, Status: db.SessionStatusStopped}
	errRow := db.Session{ID: 13, TicketID: 7, Status: db.SessionStatusError}
	other := db.Session{ID: 14, TicketID: 8, Status: db.SessionStatusStopped}

	for _, tc := range []struct {
		name     string
		sessions []db.Session
	}{
		{name: "live then exited", sessions: []db.Session{live, exited}},
		{name: "exited then live", sessions: []db.Session{exited, live}},
		{name: "error after live", sessions: []db.Session{live, errRow}},
		{name: "stopped only", sessions: []db.Session{exited, other}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := h.activeSessionsByTicket(tc.sessions)
			sess := got[7]
			if tc.name == "stopped only" {
				if sess != nil {
					t.Fatalf("ticket 7 session = %+v, want none", sess)
				}
				if len(got) != 0 {
					t.Fatalf("active sessions = %+v, want empty", got)
				}
				return
			}
			if sess == nil || sess.ID != live.ID {
				t.Fatalf("ticket 7 session = %+v, want live session %d", sess, live.ID)
			}
		})
	}
}
