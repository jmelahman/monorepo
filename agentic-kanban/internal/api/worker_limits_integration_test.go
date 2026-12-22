package api_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gorilla/websocket"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/client"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/director"
)

// workerLimitsEnv is a server with two boards whose own caps leave plenty of
// room, and agents that just sleep.
func workerLimitsEnv(t *testing.T) (*testEnv, *db.Board, *db.Board) {
	t.Helper()
	bin := t.TempDir()
	for _, name := range []string{"codex", "agy"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexec sleep 60\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("KANBAN_AGENTS_BIN", bin)
	t.Setenv("CODEX_HOME", t.TempDir())
	e := newEnv(t)
	first, second := e.seedBoard("First"), e.seedBoard("Second")
	e.initBoardFiles("First", &board.Director{MaxSessions: 6, HarnessLimits: map[string]int{"codex": 5}})
	return e, first, second
}

func (e *testEnv) runWorker(b *db.Board, tk *db.Ticket, harnessID string) *http.Response {
	e.t.Helper()
	e.t.Cleanup(func() { e.stopWorker(tk) })
	return e.post(fmt.Sprintf("/api/boards/%d/run", b.ID),
		map[string]string{"ticket": tk.Slug, "prompt": "go", "harness": harnessID})
}

func (e *testEnv) stopWorker(tk *db.Ticket) {
	if sess, err := e.store.GetSessionByTicket(e.t.Context(), tk.ID); err == nil {
		_ = e.sessions.Stop(e.t.Context(), sess.ID)
	}
}

func (e *testEnv) setWorkerLimits(body map[string]any) client.WorkerLimits {
	e.t.Helper()
	resp := e.patch("/api/worker-limits", body)
	assertStatus(e.t, resp, http.StatusOK)
	return decodeJSON[client.WorkerLimits](e.t, resp)
}

func (e *testEnv) queueOf(b *db.Board) api.QueueSummary {
	e.t.Helper()
	return decodeJSON[api.QueueSummary](e.t, e.get(fmt.Sprintf("/api/boards/%d/queue", b.ID)))
}

func assertRefused(t *testing.T, resp *http.Response, want string) {
	t.Helper()
	assertStatus(t, resp, http.StatusTooManyRequests)
	if body := string(readBody(t, resp)); !strings.Contains(body, want) {
		t.Fatalf("refusal = %q, want %q", body, want)
	}
}

func TestWorkerLimitsAcrossBoards(t *testing.T) {
	e, first, second := workerLimitsEnv(t)
	a, b, c := e.seedTicket(first, "One"), e.seedTicket(second, "Two"), e.seedTicket(second, "Three")

	// Unset: only the boards' own caps apply, and the queue shows nothing new.
	assertStatus(t, e.runWorker(first, a, "codex"), http.StatusOK)
	if q := e.queueOf(second); q.Slots != 6 || q.GlobalLimit != nil || q.HarnessSlots["codex"].GlobalLimit != nil {
		t.Fatalf("queue without global limits = %+v", q)
	}

	limits := e.setWorkerLimits(map[string]any{"harnesses": map[string]any{"codex": 1}})
	if got := limits.Harnesses["codex"]; got.Used != 1 || got.Limit == nil || *got.Limit != 1 || limits.Total.Limit != nil {
		t.Fatalf("limits = %+v", limits)
	}
	assertRefused(t, e.runWorker(second, b, "codex"), "codex is at its global limit (1/1 across all boards)")
	assertStatus(t, e.runWorker(second, b, "agy"), http.StatusOK)
	if got := e.queueOf(second).HarnessSlots["codex"].Count(); got != "0/5 here, 1/1 overall" {
		t.Fatalf("codex slots = %q", got)
	}

	// A total cap counts every harness, and narrows the slots a board reports.
	e.setWorkerLimits(map[string]any{"total": 2})
	assertRefused(t, e.runWorker(second, c, "agy"), "workers are at their global limit (2/2 across all boards)")
	if q := e.queueOf(second); q.Slots != 1 || *q.GlobalUsed != 2 || *q.GlobalLimit != 2 {
		t.Fatalf("queue at the total cap = %+v", q)
	}
	st := decodeJSON[client.DirectorStatus](t, e.get(fmt.Sprintf("/api/boards/%d/director", second.ID)))
	if ws := st.WorkerSlots; ws == nil || ws.Used != 1 || ws.Limit != 1 || *ws.GlobalUsed != 2 {
		t.Fatalf("director status slots = %+v", ws)
	}

	// Lowering a cap below what runs stops nothing, and a running worker can
	// still be sent its next prompt.
	limits = e.setWorkerLimits(map[string]any{"total": 0, "harnesses": map[string]any{"codex": 0}})
	if limits.Total.Used != 2 || limits.Harnesses["codex"].Used != 1 {
		t.Fatalf("lowering the caps stopped a worker: %+v", limits)
	}
	if resp := e.runWorker(first, a, "codex"); resp.StatusCode == http.StatusTooManyRequests {
		t.Fatalf("follow-up prompt was refused: %s", readBody(t, resp))
	}
	assertRefused(t, e.runWorker(second, c, "codex"), "it allows no workers")

	// Removing the caps lets it start again.
	e.setWorkerLimits(map[string]any{"total": nil, "harnesses": map[string]any{"codex": nil}})
	assertStatus(t, e.runWorker(second, c, "codex"), http.StatusOK)
}

// Two boards starting at the same moment can't both take the last slot.
func TestWorkerLimitsLastSlotRace(t *testing.T) {
	e, first, second := workerLimitsEnv(t)
	e.setWorkerLimits(map[string]any{"harnesses": map[string]any{"codex": 1}})
	a, b := e.seedTicket(first, "One"), e.seedTicket(second, "Two")
	t.Cleanup(func() { e.stopWorker(a); e.stopWorker(b) })
	// The second starts by the terminal socket, which the web and CLI use.
	sess, err := e.sessions.Ensure(t.Context(), second, b)
	if err != nil {
		t.Fatal(err)
	}
	assertStatus(t, e.put(fmt.Sprintf("/api/sessions/%d/harness", sess.ID), map[string]string{"harness": "codex"}), http.StatusOK)
	assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/start", sess.ID), nil), http.StatusOK)

	check := fmt.Sprintf("/api/sessions/%d/agent-start", sess.ID)
	assertStatus(t, e.get(check), http.StatusNoContent)

	var wg sync.WaitGroup
	codes := make([]int, 2)
	wg.Go(func() {
		resp := e.post(fmt.Sprintf("/api/boards/%d/run", first.ID),
			map[string]string{"ticket": a.Slug, "prompt": "go", "harness": "codex"})
		codes[0] = resp.StatusCode
		resp.Body.Close()
	})
	wg.Go(func() {
		conn, resp, err := websocket.DefaultDialer.Dial(
			"ws"+strings.TrimPrefix(e.srv.URL, "http")+fmt.Sprintf("/ws/sessions/%d/pty", sess.ID),
			http.Header{"Origin": {e.srv.URL}})
		if resp != nil {
			codes[1] = resp.StatusCode
		}
		if err == nil {
			conn.Close()
		}
	})
	wg.Wait()
	started := 0
	for _, code := range codes {
		switch code {
		case http.StatusOK, http.StatusSwitchingProtocols:
			started++
		case http.StatusTooManyRequests:
		default:
			t.Fatalf("codes = %v", codes)
		}
	}
	if running := len(e.sessions.WorkersElsewhere(nil)); started != 1 || running != 1 {
		t.Fatalf("codes = %v with %d workers running, want exactly one start", codes, running)
	}
	// The web asks first, since a browser can't read why a socket was refused.
	if codes[0] == http.StatusOK {
		assertRefused(t, e.get(check), "codex is at its global limit (1/1 across all boards)")
	} else {
		assertStatus(t, e.get(check), http.StatusNoContent)
	}
}

func TestWorkerLimitsUserOnly(t *testing.T) {
	e := newEnv(t)
	e.setWorkerLimits(map[string]any{"harnesses": map[string]any{"claude": 4}})
	body := map[string]any{"total": 8, "harnesses": map[string]any{"claude": 9, "agy": nil}}
	for role, headers := range map[string]map[string]string{
		"the director's session": {api.ActorHeader: director.Actor},
		"a worker session":       {api.SessionIDHeader: "7"},
	} {
		resp := e.sendAs("PATCH", "/api/worker-limits", body, headers)
		assertStatus(t, resp, http.StatusForbidden)
		got := string(readBody(t, resp))
		for _, want := range []string{role, "own terminal", "kanban worker-limits set --total 8 --harness agy=none --harness claude=9"} {
			if !strings.Contains(got, want) {
				t.Errorf("refusal = %q, want %q", got, want)
			}
		}
		// Reading them is allowed.
		resp = e.sendAs("GET", "/api/worker-limits", nil, headers)
		assertStatus(t, resp, http.StatusOK)
		if l := decodeJSON[client.WorkerLimits](t, resp); *l.Harnesses["claude"].Limit != 4 || l.Total.Limit != nil {
			t.Fatalf("refused request changed the limits: %+v", l)
		}
	}
	for _, bad := range []map[string]any{
		{}, {"total": -1}, {"total": "many"},
		{"harnesses": map[string]any{"nope": 1}}, {"harnesses": map[string]any{"agy": -1}},
	} {
		assertStatus(t, e.patch("/api/worker-limits", bad), http.StatusBadRequest)
	}
}
