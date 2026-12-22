package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/db"
)

func TestWaitWakesWhenAWorkerGoesIdle(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Waits")
	sess := e.seedSession(e.seedTicket(b, "Do it"))
	sess.Status = db.SessionStatusIdle
	if err := e.store.UpsertSession(context.Background(), sess); err != nil {
		t.Fatal(err)
	}

	// A wait with nothing to report times out empty.
	resp := e.get(fmt.Sprintf("/api/boards/%d/wait?consumer=d&timeout=50ms", b.ID))
	var out []map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || len(out) != 0 {
		t.Fatalf("empty wait = %v, %v", out, err)
	}
	resp.Body.Close()

	done := make(chan []map[string]any)
	go func() {
		resp := e.get(fmt.Sprintf("/api/boards/%d/wait?consumer=d&timeout=5s&kinds=session.idle", b.ID))
		defer resp.Body.Close()
		var got []map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&got)
		done <- got
	}()
	time.Sleep(50 * time.Millisecond)
	for _, s := range []string{"working", "idle"} {
		r := e.patch(fmt.Sprintf("/api/sessions/%d/status", sess.ID), map[string]string{"status": s})
		if r.StatusCode != http.StatusOK && r.StatusCode != http.StatusNoContent {
			t.Fatalf("set status %s: %s", s, r.Status)
		}
		r.Body.Close()
	}
	select {
	case got := <-done:
		if len(got) != 1 || got[0]["kind"] != "session.idle" || got[0]["slug"] != "do-it" {
			t.Fatalf("wait = %v, want one session.idle for do-it", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("wait never woke")
	}
}

func TestRunTicketUnknown(t *testing.T) {
	e := newEnv(t)
	b := e.seedBoard("Runs")
	resp := e.post(fmt.Sprintf("/api/boards/%d/run", b.ID), map[string]string{"ticket": "nope", "prompt": "hi"})
	body := string(readBody(t, resp))
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("run unknown ticket = %s, want 404", resp.Status)
	}
	for _, want := range []string{"nope", fmt.Sprintf("board %d", b.ID), "not known yet"} {
		if !strings.Contains(body, want) {
			t.Errorf("run unknown ticket body = %q, want it to mention %q", body, want)
		}
	}

	resp = e.post("/api/boards/9999/run", map[string]string{"ticket": "nope", "prompt": "hi"})
	body = string(readBody(t, resp))
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("run unknown board = %s, want 404", resp.Status)
	}
	for _, want := range []string{"board 9999", "not known yet"} {
		if !strings.Contains(body, want) {
			t.Errorf("run unknown board body = %q, want it to mention %q", body, want)
		}
	}
}

func TestSendToStoppedSession(t *testing.T) {
	e := newEnv(t)
	sess := e.seedSession(e.seedTicket(e.seedBoard("Sends"), "Talk"))
	resp := e.post(fmt.Sprintf("/api/sessions/%d/send", sess.ID), map[string]string{"text": "hello"})
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("send to a stopped agent = %s, want 409", resp.Status)
	}
}
