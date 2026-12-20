package api_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/kanbantest"
)

func TestRunUsageReset(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	reset := now.Add(2 * time.Second)
	e := newEnvWith(t, kanbantest.Options{UsageNow: func() time.Time { return now }})
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	day := filepath.Join(home, "sessions", now.Format("2006/01/02"))
	if err := os.MkdirAll(day, 0755); err != nil {
		t.Fatal(err)
	}
	data := fmt.Appendf(nil, `{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"limit_id":"codex","primary":{"used_percent":100,"window_minutes":300,"resets_at":%d}}}}`, now.Format(time.RFC3339), reset.Unix())
	if err := os.WriteFile(filepath.Join(day, "rollout-caps.jsonl"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "codex"), []byte("#!/bin/sh\nexec sleep 60\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", home+":"+os.Getenv("PATH"))
	b := e.seedBoard("Caps")
	e.initBoardFiles("Caps", &board.Director{HarnessLimits: map[string]int{"codex": 2}})
	tk := e.seedTicket(b, "Do it")
	path := fmt.Sprintf("/api/boards/%d/", b.ID)
	run := func() *http.Response {
		return e.post(path+"run", map[string]string{"ticket": tk.Slug, "prompt": "go", "harness": "codex"})
	}
	slot := func() api.HarnessSlot {
		return decodeJSON[api.QueueSummary](t, e.get(path+"queue")).HarnessSlots["codex"]
	}
	resp := run()
	assertStatus(t, resp, 429)
	if body := string(readBody(t, resp)); !strings.Contains(body, "codex limited until "+reset.Format("2006-01-02 15:04:05Z")+" (session)") {
		t.Fatal(body)
	}
	if s := slot(); s.LimitedUntil == nil || !s.LimitedUntil.Equal(reset) || *s.Limit != 0 {
		t.Fatal(s)
	}
	if got := e.boardFile().Director.HarnessLimits["codex"]; got != 2 {
		t.Fatal(got)
	}
	now = reset
	if s := slot(); s.LimitedUntil != nil || *s.Limit != 2 {
		t.Fatal(s)
	}
	t.Cleanup(func() {
		if sess, err := e.store.GetSessionByTicket(t.Context(), tk.ID); err == nil {
			_ = e.sessions.Stop(t.Context(), sess.ID)
		}
	})
	resp = run()
	assertStatus(t, resp, 200)
	if !decodeJSON[struct{ Started bool }](t, resp).Started {
		t.Fatal("worker did not start")
	}
}

func TestManualHarnessLimit(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	e := newEnvWith(t, kanbantest.Options{UsageNow: func() time.Time { return now }})
	b := e.seedBoard("Manual")
	e.initBoardFiles("Manual", &board.Director{HarnessLimits: map[string]int{"agy": 2}})
	tk := e.seedTicket(b, "Do it")
	path := "/api/harness-limits"
	reset := now.Add(time.Hour)
	set := func() { assertStatus(t, e.put(path+"/agy", map[string]time.Time{"until": reset}), 204) }
	list := func() map[string]time.Time { return decodeJSON[map[string]time.Time](t, e.get(path)) }
	slot := func() api.HarnessSlot {
		return decodeJSON[api.QueueSummary](t, e.get(fmt.Sprintf("/api/boards/%d/queue", b.ID))).HarnessSlots["agy"]
	}
	assertStatus(t, e.put(path+"/agy", map[string]time.Time{"until": now}), 400)
	set()
	other := e.seedBoard("Second")
	q := decodeJSON[api.QueueSummary](t, e.get(fmt.Sprintf("/api/boards/%d/queue", other.ID)))
	if s := q.HarnessSlots["agy"]; s.Limit == nil || *s.Limit != 0 {
		t.Fatalf("second board: %+v", s)
	}
	if !list()["agy"].Equal(reset) {
		t.Fatal(list())
	}
	if s := slot(); *s.Limit != 0 || !strings.Contains(s.UsageStatus, "manual") {
		t.Fatal(s)
	}
	assertStatus(t, e.post(fmt.Sprintf("/api/boards/%d/run", b.ID), map[string]string{"ticket": tk.Slug, "prompt": "go", "harness": "agy"}), 429)
	assertStatus(t, e.delete(path+"/agy"), 204)
	if len(list()) != 0 || *slot().Limit != 2 {
		t.Fatal("clear failed")
	}
	set()
	now = reset
	if len(list()) != 0 || *slot().Limit != 2 {
		t.Fatal("expiry failed")
	}
}
