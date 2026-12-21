package api_test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/kanbantest"
	"github.com/jmelahman/kanban/internal/usage"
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
	t.Setenv("KANBAN_AGENTS_BIN", home)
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
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())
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

// An Antigravity quota limit detected from a worker screen or `agy usage
// --json` reaches quotasOnly consumers such as board queue slots without
// scanning conversation token totals.
func TestAgyQuotaLimitInQuotasOnlyQueue(t *testing.T) {
	usage.ClearCache()
	t.Cleanup(usage.ClearCache)
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	home := t.TempDir()
	binDir := t.TempDir()
	respFile := filepath.Join(binDir, "usage.json")
	// Initially the CLI reports available quota; the screen banner's reached
	// limit must still drive the queue slot until its reset.
	if err := os.WriteFile(respFile, []byte(`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"buckets":[{"window":"weekly","remaining_fraction":0.8}]}]}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\ncat '" + respFile + "'\n"
	if err := os.WriteFile(filepath.Join(binDir, "agy"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("KANBAN_AGENTS_BIN", binDir)

	e := newEnvWith(t, kanbantest.Options{UsageNow: func() time.Time { return now }})
	b := e.seedBoard("Agy Queue Quota")
	e.initBoardFiles("Agy Queue Quota", &board.Director{HarnessLimits: map[string]int{"agy": 2}})
	path := fmt.Sprintf("/api/boards/%d/queue", b.ID)
	slot := func() api.HarnessSlot {
		return decodeJSON[api.QueueSummary](t, e.get(path)).HarnessSlots["agy"]
	}

	screenReset := now.Add(2 * time.Hour)
	screenPlan, changed := usage.MergeAgyScreenTracked(nil, []usage.AgyLimit{{
		Kind: "weekly", Percent: 100, ResetIn: 2 * time.Hour, ResetText: "2h",
	}}, now)
	if !changed || screenPlan == nil {
		t.Fatalf("screen plan = %+v changed=%v", screenPlan, changed)
	}
	if err := usage.WriteAgyScreenCache(filepath.Join(e.dir, "usage-agy-screen.json"), screenPlan); err != nil {
		t.Fatal(err)
	}
	if s := slot(); s.Limit == nil || *s.Limit != 0 || s.LimitedUntil == nil ||
		!s.LimitedUntil.Equal(screenReset) || !strings.Contains(s.UsageStatus, "(weekly)") {
		t.Fatalf("screen limit missing from quota-only queue slot: %+v", s)
	}

	// After the screen limit resets, the queue must still see a reached
	// limit reported by `agy usage --json` (quota-only excludes token scans).
	cliReset := screenReset.Add(3 * time.Hour)
	now = screenReset.Add(time.Minute)
	if err := os.WriteFile(respFile, []byte(`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"buckets":[{"window":"weekly","remaining_fraction":0,"reset_time":"`+cliReset.Format(time.RFC3339)+`"}]}]}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if s := slot(); s.Limit == nil || *s.Limit != 0 || s.LimitedUntil == nil ||
		!s.LimitedUntil.Equal(cliReset) || !strings.Contains(s.UsageStatus, "(weekly)") {
		t.Fatalf("CLI quota limit missing from quota-only queue slot: %+v", s)
	}
}

func TestStaleUsageDoesNotClearDetectedLimit(t *testing.T) {
	now := time.Date(2026, 12, 20, 18, 35, 0, 0, time.UTC)
	reset := now.Add(3 * time.Hour)
	snapshot := now.Add(-2 * time.Hour)
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	e := newEnvWith(t, kanbantest.Options{UsageNow: func() time.Time { return now }})
	day := filepath.Join(home, "sessions", snapshot.Format("2006/01/02"))
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	data := fmt.Appendf(nil, `{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"limit_id":"codex","primary":{"used_percent":100,"window_minutes":300,"resets_at":%d}}}}`, snapshot.Format(time.RFC3339), reset.Unix())
	if err := os.WriteFile(filepath.Join(day, "rollout-stale.jsonl"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	b := e.seedBoard("Stale")
	e.initBoardFiles("Stale", &board.Director{HarnessLimits: map[string]int{"codex": 2}})
	tk := e.seedTicket(b, "Do it")
	sess := e.seedSession(tk)
	started := now.Add(-3 * time.Hour).Unix()
	stopped := now.Add(-time.Hour).Unix()
	if err := e.store.UpdateSessionLifecycle(t.Context(), sess.ID, db.SessionStatusStopped, nil, &started, &stopped, nil); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/boards/%d/queue", b.ID)
	slot := func() api.HarnessSlot {
		return decodeJSON[api.QueueSummary](t, e.get(path)).HarnessSlots["codex"]
	}
	if s := slot(); s.LimitedUntil == nil || !s.LimitedUntil.Equal(reset) || s.Limit == nil || *s.Limit != 0 || !strings.Contains(s.UsageStatus, "(session)") {
		t.Fatalf("stale limit cleared early: %+v", s)
	}
	if body := string(readBody(t, e.post(fmt.Sprintf("/api/boards/%d/run", b.ID), map[string]string{"ticket": tk.Slug, "prompt": "go", "harness": "codex"}))); !strings.Contains(body, "codex limited until "+reset.Format("2006-01-02 15:04:05Z")+" (session)") {
		t.Fatal(body)
	}
	now = reset
	if s := slot(); s.LimitedUntil != nil || s.Limit == nil || *s.Limit != 2 {
		t.Fatalf("limit did not lift at reset: %+v", s)
	}
}

func TestCodexScreenLimitSurvivesRestart(t *testing.T) {
	loc, err := time.LoadLocation("America/Chicago")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 20, 12, 35, 0, 0, loc)
	want := time.Date(2026, 12, 20, 21, 32, 0, 0, time.UTC)
	home := t.TempDir()
	bin := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", "")
	marker := filepath.Join(bin, "banner-shown")
	script := fmt.Sprintf("#!/bin/sh\nif [ ! -e '%s' ]; then\n  : > '%s'\n  printf \"You've hit your usage limit. Upgrade to Plus to continue using Codex, or try again at 3:32 PM.\\n\"\nfi\nexec sleep 30\n", marker, marker)
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))

	e := newEnvWith(t, kanbantest.Options{UsageNow: func() time.Time { return now }})
	b := e.seedBoard("CodexScreen")
	e.initBoardFiles("CodexScreen", &board.Director{HarnessLimits: map[string]int{"codex": 2}})
	tk := e.seedTicket(b, "Do it")
	path := fmt.Sprintf("/api/boards/%d/", b.ID)
	resp := e.post(path+"run", map[string]string{"ticket": tk.Slug, "prompt": "go", "harness": "codex"})
	assertStatus(t, resp, http.StatusOK)
	sess, err := e.store.GetSessionByTicket(t.Context(), tk.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sess, err := e.store.GetSessionByTicket(context.Background(), tk.ID); err == nil {
			_ = e.sessions.Stop(context.Background(), sess.ID)
		}
	})
	slot := func() api.HarnessSlot {
		return decodeJSON[api.QueueSummary](t, e.get(path+"queue")).HarnessSlots["codex"]
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if s := slot(); s.LimitedUntil != nil && s.LimitedUntil.Equal(want) && s.Limit != nil && *s.Limit == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("banner not detected: %+v", slot())
		}
		now = now.Add(6 * time.Second)
		time.Sleep(50 * time.Millisecond)
	}

	// A session restart tears down the worker screen; the cached banner
	// still blocks until the parsed reset.
	assertStatus(t, e.post(fmt.Sprintf("/api/sessions/%d/restart", sess.ID), nil), http.StatusOK)
	now = now.Add(6 * time.Second)
	if s := slot(); s.LimitedUntil == nil || !s.LimitedUntil.Equal(want) || s.Limit == nil || *s.Limit != 0 {
		t.Fatalf("restart cleared the detected limit: %+v", s)
	}

	now = want
	if s := slot(); s.LimitedUntil != nil || s.Limit == nil || *s.Limit != 2 {
		t.Fatalf("limit did not lift at reset: %+v", s)
	}
}

func TestFreshCodexRolloutClearsCachedScreenLimit(t *testing.T) {
	loc, err := time.LoadLocation("America/Chicago")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 20, 12, 35, 0, 0, loc)
	want := time.Date(2026, 12, 20, 21, 32, 0, 0, time.UTC)
	home := t.TempDir()
	bin := t.TempDir()
	codexHome := filepath.Join(home, ".codex")
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", codexHome)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", "")
	script := "#!/bin/sh\nprintf \"You've hit your usage limit. Upgrade to Plus to continue using Codex, or try again at 3:32 PM.\\n\"\nexec sleep 30\n"
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))

	e := newEnvWith(t, kanbantest.Options{UsageNow: func() time.Time { return now }})
	b := e.seedBoard("CodexFresh")
	e.initBoardFiles("CodexFresh", &board.Director{HarnessLimits: map[string]int{"codex": 2}})
	tk := e.seedTicket(b, "Do it")
	path := fmt.Sprintf("/api/boards/%d/", b.ID)
	resp := e.post(path+"run", map[string]string{"ticket": tk.Slug, "prompt": "go", "harness": "codex"})
	assertStatus(t, resp, http.StatusOK)
	t.Cleanup(func() {
		if sess, err := e.store.GetSessionByTicket(context.Background(), tk.ID); err == nil {
			_ = e.sessions.Stop(context.Background(), sess.ID)
		}
	})
	slot := func() api.HarnessSlot {
		return decodeJSON[api.QueueSummary](t, e.get(path+"queue")).HarnessSlots["codex"]
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if s := slot(); s.LimitedUntil != nil && s.LimitedUntil.Equal(want) && s.Limit != nil && *s.Limit == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("banner not detected: %+v", slot())
		}
		now = now.Add(6 * time.Second)
		time.Sleep(50 * time.Millisecond)
	}

	// A fresher rollout reading with quota available clears the cached screen
	// limit, and it must stay cleared when rollout data then goes away.
	rolloutAt := now.Add(6 * time.Second)
	day := filepath.Join(codexHome, "sessions", rolloutAt.UTC().Format("2006/01/02"))
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	data := fmt.Appendf(nil, `{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"limit_id":"codex","primary":{"used_percent":20,"window_minutes":300,"resets_at":%d}}}}`,
		rolloutAt.UTC().Format(time.RFC3339), want.Unix())
	rolloutPath := filepath.Join(day, "rollout-fresh.jsonl")
	if err := os.WriteFile(rolloutPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	now = rolloutAt
	if s := slot(); s.LimitedUntil != nil || s.Limit == nil || *s.Limit != 2 {
		t.Fatalf("fresh available rollout did not clear limit: %+v", s)
	}

	if err := os.Remove(rolloutPath); err != nil {
		t.Fatal(err)
	}
	now = rolloutAt.Add(6 * time.Second)
	if s := slot(); s.LimitedUntil != nil || s.Limit == nil || *s.Limit != 2 {
		t.Fatalf("old screen limit resurrected without rollout data: %+v", s)
	}
}
