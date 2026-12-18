package api_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
)

// A run that asks for a harness whose cap in board.json is full is refused
// with 429 naming that harness, before any session is made.
func TestRunTicketHarnessCap(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Caps")
	if _, err := board.Init(e.repoPath, board.Board{
		Name:    "Caps",
		Columns: []string{"Doing"},
		Director: &board.Director{
			MaxSessions:   4,
			HarnessLimits: map[string]int{"claude": 0, "agy": 2},
		},
	}); err != nil {
		t.Fatal(err)
	}
	tk := e.seedTicket(b, "Do it")
	run := fmt.Sprintf("/api/boards/%d/run", b.ID)

	resp := e.post(run, map[string]string{"ticket": tk.Slug, "prompt": "go", "harness": "claude"})
	assertStatus(t, resp, http.StatusTooManyRequests)
	if body := string(readBody(t, resp)); !strings.Contains(body, "claude") || !strings.Contains(body, "harness_limits") {
		t.Errorf("429 body = %q, want it to name claude and harness_limits", body)
	}
	if _, err := e.store.GetSessionByTicket(t.Context(), tk.ID); err == nil {
		t.Error("a refused run made a session")
	}

	assertStatus(t, e.post(run, map[string]string{"ticket": tk.Slug, "prompt": "go", "harness": "nope"}), http.StatusBadRequest)

	// The session's own harness counts when the run names none.
	sess := e.seedSession(tk)
	if err := e.store.UpdateSessionHarness(t.Context(), sess.ID, "claude"); err != nil {
		t.Fatal(err)
	}
	assertStatus(t, e.post(run, map[string]string{"ticket": tk.Slug, "prompt": "go"}), http.StatusTooManyRequests)
}

// Ensuring a session by slug on a board can set its harness, which the
// session list then reports.
func TestEnsureSessionHarness(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Harnesses")
	tk := e.seedTicket(b, "Pick one")

	resp := e.post(fmt.Sprintf("/api/boards/%d/session", b.ID), map[string]string{"ticket": tk.Slug, "harness": "claude"})
	assertStatus(t, resp, http.StatusCreated)
	if sess := decodeJSON[db.Session](t, resp); sess.Harness != "claude" || sess.TicketID != tk.ID {
		t.Fatalf("ensured session = %+v, want ticket %d on claude", sess, tk.ID)
	}

	rows := decodeJSON[[]map[string]any](t, e.get(fmt.Sprintf("/api/boards/%d/sessions", b.ID)))
	if len(rows) != 1 || rows[0]["agent_harness"] != "claude" || rows[0]["agent_running"] != false {
		t.Fatalf("sessions = %v, want one idle claude session", rows)
	}

	// Ensuring by id with no body keeps the pick; with one it changes it.
	ensure := fmt.Sprintf("/api/tickets/%d/session", tk.ID)
	resp = e.post(ensure, nil)
	assertStatus(t, resp, http.StatusCreated)
	if sess := decodeJSON[db.Session](t, resp); sess.Harness != "claude" {
		t.Fatalf("harness after a bare ensure = %q, want claude", sess.Harness)
	}
	resp = e.post(ensure, map[string]string{"harness": "agy"})
	assertStatus(t, resp, http.StatusCreated)
	if sess := decodeJSON[db.Session](t, resp); sess.Harness != "agy" {
		t.Fatalf("harness = %q, want agy", sess.Harness)
	}

	assertStatus(t, e.post(ensure, map[string]string{"harness": "bogus"}), http.StatusBadRequest)
	assertStatus(t, e.post(fmt.Sprintf("/api/boards/%d/session", b.ID), map[string]string{"ticket": "nope"}), http.StatusNotFound)

	state := decodeJSON[map[string]any](t, e.get(fmt.Sprintf("/api/boards/%d/state", b.ID)))
	if h, _ := state["default_harness"].(string); h == "" {
		t.Errorf("board state default_harness = %v, want a harness id", state["default_harness"])
	}
}
