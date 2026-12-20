package api_test

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/jmelahman/kanban/internal/db"
)

// TestFrictionAPI records friction reports through the real handler and
// database: a session's report takes its board, ticket and harness from the
// session; one from outside a session keeps what it was given; bad input is
// refused; the list filters by board and time.
func TestFrictionAPI(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Friction")
	tk := e.seedTicket(b, "Slow build")
	sess := e.seedSession(tk)

	req, err := http.NewRequest(http.MethodPost, e.srv.URL+"/api/friction",
		strings.NewReader(`{"category":"environment","minutes":5,"text":"nix shell forces -mod=vendor"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Kanban-Session-ID", strconv.FormatInt(sess.ID, 10))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	assertStatus(t, resp, http.StatusCreated)
	got := decodeJSON[db.FrictionReport](t, resp)
	if got.ID == 0 || got.SessionID != sess.ID || got.BoardID != b.ID || got.TicketSlug != "slow-build" ||
		got.Harness == "" || got.Category != "environment" || got.Minutes != 5 || got.CreatedAt.IsZero() {
		t.Fatalf("session report = %+v", got)
	}

	resp = e.post("/api/friction", map[string]any{"category": "spec", "text": "ambiguous ask", "board_id": 999, "ticket": "x"})
	assertStatus(t, resp, http.StatusCreated)
	outside := decodeJSON[db.FrictionReport](t, resp)
	if outside.BoardID != 999 || outside.TicketSlug != "x" || outside.SessionID != 0 || outside.Harness != "" {
		t.Fatalf("outside report = %+v", outside)
	}

	for name, body := range map[string]any{
		"category": map[string]any{"category": "vibes", "text": "x"},
		"text":     map[string]any{"category": "tests", "text": "  "},
		"minutes":  map[string]any{"category": "tests", "text": "x", "minutes": -1},
		"session":  map[string]any{"category": "tests", "text": "x", "session_id": 424242},
	} {
		resp := e.post("/api/friction", body)
		if resp.StatusCode < 400 {
			t.Errorf("%s: status %d, want a refusal", name, resp.StatusCode)
		}
		resp.Body.Close()
	}

	resp = e.get("/api/friction?board_id=" + strconv.FormatInt(b.ID, 10))
	assertStatus(t, resp, http.StatusOK)
	if list := decodeJSON[[]db.FrictionReport](t, resp); len(list) != 1 || list[0].ID != got.ID {
		t.Fatalf("board list = %+v", list)
	}
	resp = e.get("/api/friction")
	assertStatus(t, resp, http.StatusOK)
	if list := decodeJSON[[]db.FrictionReport](t, resp); len(list) != 2 || list[0].ID != outside.ID {
		t.Fatalf("all list = %+v, want newest first", list)
	}
	resp = e.get("/api/friction?since=2999-01-01T00:00:00Z")
	assertStatus(t, resp, http.StatusOK)
	if list := decodeJSON[[]db.FrictionReport](t, resp); len(list) != 0 {
		t.Fatalf("future since = %+v", list)
	}
	for _, q := range []string{"?since=yesterday", "?board_id=-1"} {
		resp := e.get("/api/friction" + q)
		assertStatus(t, resp, http.StatusBadRequest)
		resp.Body.Close()
	}
}
