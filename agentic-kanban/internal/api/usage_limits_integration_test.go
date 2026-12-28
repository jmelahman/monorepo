package api_test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/kanbantest"
	"github.com/jmelahman/kanban/internal/sandbox"
	"github.com/jmelahman/kanban/internal/testenv"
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
	var nowMu sync.Mutex
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}
	setNow := func(t time.Time) {
		nowMu.Lock()
		now = t
		nowMu.Unlock()
	}
	home := t.TempDir()
	binDir := t.TempDir()
	respFile := filepath.Join(binDir, "usage.json")
	doneFile := filepath.Join(binDir, "ran")
	// Initially the CLI reports available quota; the screen banner's reached
	// limit must still drive the queue slot until its reset.
	if err := os.WriteFile(respFile, []byte(`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"buckets":[{"window":"weekly","remaining_fraction":0.8}]}]}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\ncat '" + respFile + "'\necho ran >> '" + doneFile + "'\n"
	if err := os.WriteFile(filepath.Join(binDir, "agy"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("KANBAN_AGENTS_BIN", binDir)

	e := newEnvWith(t, kanbantest.Options{UsageNow: getNow})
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
	// Let the initial background CLI sample finish before advancing the clock
	// and rewriting the fixture response.
	waitDeadline := time.Now().Add(5 * time.Second)
	for {
		if data, err := os.ReadFile(doneFile); err == nil && len(data) > 0 {
			break
		}
		if time.Now().After(waitDeadline) {
			t.Fatal("initial background agy usage refresh did not run")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// After the screen limit resets, the queue must still see a reached
	// limit reported by `agy usage --json` (quota-only excludes token scans).
	cliReset := screenReset.Add(3 * time.Hour)
	if err := os.WriteFile(respFile, []byte(`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"buckets":[{"window":"weekly","remaining_fraction":0,"reset_time":"`+cliReset.Format(time.RFC3339)+`"}]}]}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	setNow(screenReset.Add(time.Minute))
	waitDeadline = time.Now().Add(5 * time.Second)
	for {
		s := slot()
		if s.Limit != nil && *s.Limit == 0 && s.LimitedUntil != nil &&
			s.LimitedUntil.Equal(cliReset) && strings.Contains(s.UsageStatus, "(weekly)") {
			break
		}
		if time.Now().After(waitDeadline) {
			t.Fatalf("CLI quota limit missing from quota-only queue slot: %+v", s)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A full reading taken after a banner lifts its limit and frees the slots,
// and the cache on disk records that.
func TestAgyEarlyUsageResetFreesSlots(t *testing.T) {
	usage.ClearCache()
	t.Cleanup(usage.ClearCache)
	now := time.Date(2026, 12, 25, 16, 0, 0, 0, time.UTC)
	binDir := t.TempDir()
	body := `{"status":"SUCCESS","command":{"data":{"groups":[` +
		`{"buckets":[{"id":"gemini-weekly","window":"weekly","remaining_fraction":1},{"id":"gemini-5h","window":"5h","remaining_fraction":1}]},` +
		`{"buckets":[{"id":"3p-weekly","window":"weekly","remaining_fraction":1},{"id":"3p-5h","window":"5h","remaining_fraction":1}]}]}}}`
	if err := os.WriteFile(filepath.Join(binDir, "agy"), []byte("#!/bin/sh\necho '"+body+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("KANBAN_AGENTS_BIN", binDir)

	e := newEnvWith(t, kanbantest.Options{UsageNow: func() time.Time { return now }})
	b := e.seedBoard("Agy Early Reset")
	e.initBoardFiles("Agy Early Reset", &board.Director{HarnessLimits: map[string]int{"agy": 2}})

	plan, _ := usage.MergeAgyScreenTracked(nil, []usage.AgyLimit{{
		Kind: "quota", Percent: 100, ResetIn: 145 * time.Hour, ResetText: "145h",
	}}, now.Add(-48*time.Hour))
	cache := filepath.Join(e.dir, "usage-agy-screen.json")
	if err := usage.WriteAgyScreenCache(cache, plan); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/api/boards/%d/queue", b.ID)
	waitFor(t, 5*time.Second, "agy slots freed", func() bool {
		s := decodeJSON[api.QueueSummary](t, e.get(path)).HarnessSlots["agy"]
		return s.Limit != nil && *s.Limit == 2 && s.LimitedUntil == nil
	})
	if got := usage.ReadAgyScreenCache(cache); got == nil || got.QuotaPercent != nil {
		t.Fatalf("cleared limit not persisted: %+v", got)
	}
}

// A reading is as old as the `agy usage` run that produced it. One that
// started before the clock moved on must not count as fresh because it
// finished afterwards, or a limit reached meanwhile is missed for another TTL.
func TestSlowAgyUsageSampleIsAgedFromItsStart(t *testing.T) {
	usage.ClearCache()
	t.Cleanup(usage.ClearCache)
	var nowMu sync.Mutex
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}
	reset := now.Add(3 * time.Hour)
	bin := t.TempDir()
	answer := filepath.Join(bin, "usage.json")
	started := filepath.Join(bin, "started")
	release := filepath.Join(bin, "release")
	pidFile := filepath.Join(bin, "agy.pids")
	t.Cleanup(func() {
		// Release the fake usage probe and wait for it to exit before t.TempDir removes bin.
		_ = os.WriteFile(release, nil, 0o644)
		testenv.StopPIDsFromFile(t, pidFile, 2*time.Second)
	})
	writeAnswer := func(bucket string) {
		data := `{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"buckets":[` + bucket + `]}]}}}`
		if err := os.WriteFile(answer, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeAnswer(`{"window":"weekly","remaining_fraction":0.8}`)
	// Reads its answer, then holds it until released.
	script := fmt.Sprintf("#!/bin/sh\n%s\nout=$(cat %s)\n: > %s\n%s\nprintf '%%s' \"$out\"\n",
		testenv.RecordPIDShell(pidFile), testenv.ShellQuote(answer), testenv.ShellQuote(started), testenv.WaitForFileShell(release))
	if err := os.WriteFile(filepath.Join(bin, "agy"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("KANBAN_AGENTS_BIN", bin)

	e := newEnvWith(t, kanbantest.Options{UsageNow: getNow})
	b := e.seedBoard("Slow Agy")
	e.initBoardFiles("Slow Agy", &board.Director{HarnessLimits: map[string]int{"agy": 2}})
	slot := func() api.HarnessSlot {
		return decodeJSON[api.QueueSummary](t, e.get(fmt.Sprintf("/api/boards/%d/queue", b.ID))).HarnessSlots["agy"]
	}
	slot() // starts the first sample
	waitFor(t, 10*time.Second, "agy usage to start", func() bool {
		_, err := os.Stat(started)
		return err == nil
	})

	writeAnswer(`{"window":"weekly","remaining_fraction":0,"reset_time":"` + reset.Format(time.RFC3339) + `"}`)
	nowMu.Lock()
	now = now.Add(2 * time.Minute)
	nowMu.Unlock()
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "the reached limit", func() bool {
		s := slot()
		return s.LimitedUntil != nil && s.LimitedUntil.Equal(reset)
	})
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

// When `agy usage --json` hangs for 10s, activity reports, ticket reads,
// queue reads, usage reads, and dispatch all answer in under 100ms using the
// last-known reading (unknown when never sampled, still refusing when known
// limited), and only one background refresh runs at a time.
func TestSlowUsageCommandNeverBlocksRequests(t *testing.T) {
	usage.ClearCache()
	t.Cleanup(usage.ClearCache)

	var nowMu sync.Mutex
	now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}
	setNow := func(next time.Time) {
		nowMu.Lock()
		now = next
		nowMu.Unlock()
	}

	home := t.TempDir()
	binDir := t.TempDir()
	startsFile := filepath.Join(binDir, "starts")
	agyBin := filepath.Join(binDir, "agy")
	writeScript := func(body string) {
		tmp := filepath.Join(binDir, "agy.tmp")
		if err := os.WriteFile(tmp, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, agyBin); err != nil {
			t.Fatal(err)
		}
	}
	slowScript := fmt.Sprintf(`#!/bin/sh
echo start >> '%s'
trap 'kill "$pid" 2>/dev/null; exit 143' TERM INT
sleep 10 &
pid=$!
wait "$pid"
`, startsFile)
	writeScript(slowScript)

	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("KANBAN_AGENTS_BIN", binDir)

	e := newEnvWith(t, kanbantest.Options{UsageNow: getNow})
	b := e.seedBoard("SlowUsage")
	e.initBoardFiles("SlowUsage", &board.Director{HarnessLimits: map[string]int{"agy": 2}})
	tk := e.seedTicket(b, "Do it")
	sess := e.seedSession(tk)
	if err := e.store.UpdateSessionHarness(t.Context(), sess.ID, "agy"); err != nil {
		t.Fatal(err)
	}
	started := getNow().Unix()
	if err := e.store.UpdateSessionLifecycle(t.Context(), sess.ID, db.SessionStatusWorking, nil, &started, nil, nil); err != nil {
		t.Fatal(err)
	}

	timeReq := func(name string, fn func() *http.Response, wantStatus int) []byte {
		t.Helper()
		start := time.Now()
		resp := fn()
		elapsed := time.Since(start)
		body := readBody(t, resp)
		if resp.StatusCode != wantStatus {
			t.Fatalf("%s status = %d, want %d: %s", name, resp.StatusCode, wantStatus, body)
		}
		if elapsed >= 100*time.Millisecond {
			t.Fatalf("%s took %s, want < 100ms", name, elapsed)
		}
		return body
	}
	countStarts := func() int {
		data, err := os.ReadFile(startsFile)
		if err != nil {
			return 0
		}
		return strings.Count(string(data), "start")
	}

	queuePath := fmt.Sprintf("/api/boards/%d/queue", b.ID)
	statePath := fmt.Sprintf("/api/boards/%d/state", b.ID)
	activityPath := fmt.Sprintf("/api/sessions/%d/activity", sess.ID)

	// Cold start: never sampled yet -> unknown (not limited), all endpoints
	// respond immediately while the 10s command runs in the background.
	qResp := timeReq("cold queue", func() *http.Response { return e.get(queuePath) }, http.StatusOK)
	if strings.Contains(string(qResp), `"limited_until"`) {
		t.Fatalf("unsampled agy reported as limited: %s", qResp)
	}
	timeReq("cold activity", func() *http.Response {
		return e.post(activityPath, map[string]string{"state": "working"})
	}, http.StatusNoContent)
	timeReq("cold state", func() *http.Response { return e.get(statePath) }, http.StatusOK)
	timeReq("cold usage", func() *http.Response { return e.get("/api/usage") }, http.StatusOK)

	// Concurrent burst across all paths must stay far below the 10s sleep and
	// leave only a single refresh running. Sequential calls above assert the
	// tight < 100ms bound; under `-race` nine simultaneous SQLite-backed
	// requests can queue briefly on the database lock.
	var wg sync.WaitGroup
	errs := make(chan string, 12)
	for range 3 {
		for _, op := range []struct {
			name string
			fn   func() *http.Response
			want int
		}{
			{"queue", func() *http.Response { return e.get(queuePath) }, http.StatusOK},
			{"state", func() *http.Response { return e.get(statePath) }, http.StatusOK},
			{"activity", func() *http.Response {
				return e.post(activityPath, map[string]string{"state": "working"})
			}, http.StatusNoContent},
		} {
			wg.Add(1)
			go func(name string, fn func() *http.Response, want int) {
				defer wg.Done()
				start := time.Now()
				resp := fn()
				elapsed := time.Since(start)
				body := readBody(t, resp)
				if resp.StatusCode != want {
					errs <- fmt.Sprintf("%s status=%d want=%d: %s", name, resp.StatusCode, want, body)
				} else if elapsed >= 2*time.Second {
					errs <- fmt.Sprintf("%s took %s, want < 2s", name, elapsed)
				}
			}(op.name, op.fn, op.want)
		}
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Error(msg)
	}

	deadline := time.Now().Add(2 * time.Second)
	for countStarts() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	// Give any erroneously spawned second invocation a brief moment to appear.
	time.Sleep(50 * time.Millisecond)
	if got := countStarts(); got != 1 {
		t.Fatalf("agy usage invoked %d times while sleeping 10s, want 1", got)
	}

	// Second phase: a known-limited harness keeps refusing dispatch and keeps
	// showing limited_until while a subsequent refresh hangs for 10s.
	usage.ClearCache()
	binDir2 := t.TempDir()
	startsFile2 := filepath.Join(binDir2, "starts")
	agyBin2 := filepath.Join(binDir2, "agy")
	reset := getNow().Add(2 * time.Hour)
	doneFile2 := filepath.Join(binDir2, "done")
	fastLimited := fmt.Sprintf(`#!/bin/sh
echo start >> '%s'
cat <<'JSON'
{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"buckets":[{"window":"weekly","remaining_fraction":0,"reset_time":"%s"}]}]}}}
JSON
echo done >> '%s'
`, startsFile2, reset.Format(time.RFC3339), doneFile2)
	writeBin2 := func(body string) {
		tmp := filepath.Join(binDir2, "agy.tmp")
		if err := os.WriteFile(tmp, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, agyBin2); err != nil {
			t.Fatal(err)
		}
	}
	writeBin2(fastLimited)
	t.Setenv("KANBAN_AGENTS_BIN", binDir2)

	e2 := newEnvWith(t, kanbantest.Options{UsageNow: getNow})
	b2 := e2.seedBoard("KnownLimited")
	e2.initBoardFiles("KnownLimited", &board.Director{HarnessLimits: map[string]int{"agy": 2}})
	tk2 := e2.seedTicket(b2, "Do it")
	sess2 := e2.seedSession(tk2)
	if err := e2.store.UpdateSessionHarness(t.Context(), sess2.ID, "agy"); err != nil {
		t.Fatal(err)
	}
	if err := e2.store.UpdateSessionLifecycle(t.Context(), sess2.ID, db.SessionStatusWorking, nil, &started, nil, nil); err != nil {
		t.Fatal(err)
	}
	q2 := fmt.Sprintf("/api/boards/%d/queue", b2.ID)
	s2 := fmt.Sprintf("/api/boards/%d/state", b2.ID)
	a2 := fmt.Sprintf("/api/sessions/%d/activity", sess2.ID)
	r2 := fmt.Sprintf("/api/boards/%d/run", b2.ID)
	// Warm the cache with the limited response.
	_ = decodeJSON[api.QueueSummary](t, e2.get(q2))
	deadline = time.Now().Add(5 * time.Second)
	for {
		slot := decodeJSON[api.QueueSummary](t, e2.get(q2)).HarnessSlots["agy"]
		if slot.LimitedUntil != nil && slot.LimitedUntil.Equal(reset) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("known agy limit did not populate: %+v", slot)
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Replace with a 10s sleeping script and expire the 1m refresh TTL.
	slowScript2 := fmt.Sprintf(`#!/bin/sh
echo start >> '%s'
trap 'kill "$pid" 2>/dev/null; exit 143' TERM INT
sleep 10 &
pid=$!
wait "$pid"
`, startsFile2)
	writeBin2(slowScript2)
	setNow(getNow().Add(2 * time.Minute))

	runBody := timeReq("limited dispatch", func() *http.Response {
		return e2.post(r2, map[string]string{"ticket": tk2.Slug, "prompt": "go", "harness": "agy"})
	}, http.StatusTooManyRequests)
	if !strings.Contains(string(runBody), "agy limited until "+reset.Format("2006-01-02 15:04:05Z")) {
		t.Fatalf("dispatch 429 body = %s", runBody)
	}
	qBody2 := timeReq("limited queue", func() *http.Response { return e2.get(q2) }, http.StatusOK)
	if !strings.Contains(string(qBody2), reset.Format(time.RFC3339)) {
		t.Fatalf("queue lost limited_until during slow refresh: %s", qBody2)
	}
	timeReq("limited activity", func() *http.Response {
		return e2.post(a2, map[string]string{"state": "working"})
	}, http.StatusNoContent)
	timeReq("limited state", func() *http.Response { return e2.get(s2) }, http.StatusOK)

	deadline = time.Now().Add(2 * time.Second)
	countStarts2 := func() int {
		data, err := os.ReadFile(startsFile2)
		if err != nil {
			return 0
		}
		return strings.Count(string(data), "start")
	}
	for countStarts2() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if got := countStarts2(); got != 2 {
		t.Fatalf("agy usage invoked %d times (want 1 fast + 1 slow = 2)", got)
	}
}

// Replays the reading behind false "agy limit lifted" notices: a limit from
// `agy usage` holds through later readings and a session stop until its reset.
func TestAgyUsageLimitHoldsUntilReset(t *testing.T) {
	usage.ClearCache()
	t.Cleanup(usage.ClearCache)
	var nowMu sync.Mutex
	now := time.Date(2026, 12, 27, 16, 41, 0, 0, time.UTC)
	reset := time.Date(2026, 12, 28, 22, 7, 53, 0, time.UTC)
	getNow := func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}
	binDir := t.TempDir()
	respFile := filepath.Join(binDir, "usage.json")
	ranFile := filepath.Join(binDir, "ran")
	script := "#!/bin/sh\ncat '" + respFile + "'\necho ran >> '" + ranFile + "'\n"
	if err := os.WriteFile(filepath.Join(binDir, "agy"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	reading := func(gemini string) {
		t.Helper()
		body := `{"status":"SUCCESS","command":{"data":{"groups":[{"buckets":[` + gemini + `]},` +
			`{"buckets":[{"id":"3p-weekly","window":"weekly","remaining_fraction":1},{"id":"3p-5h","window":"5h","remaining_fraction":1}]}]}}}`
		if err := os.WriteFile(respFile+".tmp", []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(respFile+".tmp", respFile); err != nil {
			t.Fatal(err)
		}
	}
	weekly := func(remaining string) string {
		return `{"id":"gemini-weekly","window":"weekly","remaining_fraction":` + remaining + `,"reset_time":"` + reset.Format(time.RFC3339) + `"}`
	}
	const fiveHourOff = `{"id":"gemini-5h","window":"5h","disabled":true,"remaining_fraction":0.46}`
	const fiveHourFull = `{"id":"gemini-5h","window":"5h","remaining_fraction":1}`
	reading(weekly("0") + "," + fiveHourOff)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("KANBAN_AGENTS_BIN", binDir)

	e := newEnvWith(t, kanbantest.Options{UsageNow: getNow})
	b := e.seedBoard("Agy Hold")
	e.initBoardFiles("Agy Hold", &board.Director{HarnessLimits: map[string]int{"agy": 2}})
	queue := func() api.HarnessSlot {
		return decodeJSON[api.QueueSummary](t, e.get(fmt.Sprintf("/api/boards/%d/queue", b.ID))).HarnessSlots["agy"]
	}
	// The director announces "lifted" exactly when this entry goes away.
	announced := func() bool {
		t.Helper()
		notices, err := e.store.HarnessLimitNotices(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		_, ok := notices["agy"]
		return ok
	}
	// Two samples each: the second starting proves the first one is stored.
	runs := 0
	sample := func() {
		t.Helper()
		for range 2 {
			nowMu.Lock()
			now = now.Add(2 * time.Minute)
			nowMu.Unlock()
			runs++
			waitFor(t, 5*time.Second, "agy usage run", func() bool {
				queue()
				data, _ := os.ReadFile(ranFile)
				return strings.Count(string(data), "ran") >= runs
			})
		}
	}
	assertHeld := func(when string) {
		t.Helper()
		if s := queue(); s.LimitedUntil == nil || !s.LimitedUntil.Equal(reset) || !announced() {
			t.Fatalf("%s: limit lifted: %+v, announced %v", when, s, announced())
		}
	}
	sample()
	assertHeld("first reading")

	sess := e.seedSession(e.seedTicket(b, "Agy task"))
	m := e.sessions
	m.SetDirect(true)
	sb := &sandbox.Sandbox{ID: "usage-agy-hold", Spec: sandbox.Spec{Dir: e.dir, Direct: true}}
	if started, err := m.StartStandalone(sess.ID, sb, "agy", []string{"sleep", "30"}, e.dir); err != nil || !started {
		t.Fatalf("StartStandalone = %v, %v", started, err)
	}
	m.StopAgent(context.Background(), sess.ID)
	waitFor(t, 5*time.Second, "agent to end", func() bool { return !m.AgentRunning(sess.ID) })
	assertHeld("session stop")

	for name, gemini := range map[string]string{
		"flicker to 1%":           weekly("0.01") + "," + fiveHourFull,
		"weekly window missing":   fiveHourOff,
		"weekly window disabled":  `{"id":"gemini-weekly","window":"weekly","disabled":true},` + fiveHourFull,
		"quota but 5-hour is off": weekly("0.5") + "," + fiveHourOff,
	} {
		reading(gemini)
		sample()
		assertHeld(name)
	}

	nowMu.Lock()
	now = reset.Add(time.Minute)
	nowMu.Unlock()
	reading(`{"id":"gemini-weekly","window":"weekly","remaining_fraction":1},` + fiveHourFull)
	for range 2 {
		sample()
		if s := queue(); s.LimitedUntil != nil || announced() {
			t.Fatalf("limit not lifted after reset: %+v, announced %v", s, announced())
		}
	}
}

func TestAgyDispatchUsesSelectedQuotaGroup(t *testing.T) {
	now := time.Date(2026, 12, 28, 20, 0, 0, 0, time.UTC)
	const reset = "2027-01-03T20:38:16Z"
	const gemini = "gemini-helium-high"
	const claude = "claude-opus-4-5"
	for _, tc := range []struct {
		name, configured, refused, label string
		geminiLeft, thirdPartyLeft       float64
	}{
		{"gemini available", gemini, claude, "Claude and GPT", 0.99, 0},
		{"third party available", claude, gemini, "Gemini", 0, 0.99},
		{"both exhausted", gemini, claude, "Claude and GPT", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			t.Setenv("HOME", t.TempDir())
			t.Setenv("KANBAN_AGENTS_BIN", bin)
			t.Setenv("CODEX_HOME", t.TempDir())
			t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
			buckets := func(id string, left float64) string {
				return fmt.Sprintf(`{"buckets":[{"id":%q,"window":"weekly","remaining_fraction":%g,"reset_time":%q},{"id":%q,"window":"5h","remaining_fraction":%g,"disabled":%t}]}`,
					id+"-weekly", left, reset, id+"-5h", left, left == 0)
			}
			// The order is deliberate: the third-party group needn't follow Gemini.
			raw := `{"status":"SUCCESS","command":{"data":{"groups":[` +
				buckets("3p", tc.thirdPartyLeft) + "," + buckets("gemini", tc.geminiLeft) + `]}}}`
			script := "#!/bin/sh\nif [ \"$1\" = usage ]; then\n  echo '" + raw + "'\nelse\n  exec sleep 60\nfi\n"
			if err := os.WriteFile(filepath.Join(bin, "agy"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}

			e := newEnvWith(t, kanbantest.Options{UsageNow: func() time.Time { return now }})
			writeKanbanToml(t, e, "[harness]\nagy_worker_model = "+fmt.Sprintf("%q", tc.configured)+"\n")
			b := e.seedBoard("Agy Groups")
			e.initBoardFiles("Agy Groups", &board.Director{WorkerHarness: "agy", HarnessLimits: map[string]int{"agy": 2}})
			ticket := e.seedTicket(b, "Run Agy")
			base := fmt.Sprintf("/api/boards/%d/", b.ID)
			isFull := tc.geminiLeft == 0 && tc.thirdPartyLeft == 0
			waitFor(t, 5*time.Second, "grouped quota from agy usage", func() bool {
				slot := decodeJSON[api.QueueSummary](t, e.get(base+"queue")).HarnessSlots["agy"]
				if slot.Limit == nil || !strings.Contains(slot.UsageStatus, tc.label+" models limited until") {
					return false
				}
				if isFull {
					return *slot.Limit == 0 && slot.LimitedUntil != nil
				}
				return *slot.Limit == 2 && slot.LimitedUntil == nil
			})
			for _, h := range decodeJSON[api.UsageResponse](t, e.get("/api/usage")).Harnesses {
				if h.ID != "agy" {
					continue
				}
				want := 1.0
				if isFull {
					want = 100
				}
				if h.Plan == nil || h.Plan.WeeklyPercent == nil || *h.Plan.WeeklyPercent != want || h.Limit == nil || (*h.Limit == 0) != isFull {
					t.Fatalf("usage widget = %+v, plan = %+v", h, h.Plan)
				}
			}

			run := func(model string) *http.Response {
				return e.post(base+"run", map[string]string{"ticket": ticket.Slug, "prompt": "go", "model": model})
			}
			refuse := func(model, label string) {
				t.Helper()
				resp := run(model)
				assertStatus(t, resp, 429)
				if body := string(readBody(t, resp)); !strings.Contains(body, label+" models limited until 2027-01-03 20:38:16Z (weekly)") {
					t.Fatal(body)
				}
			}
			refuse(tc.refused, tc.label)
			if isFull {
				refuse("", "Gemini")
				return
			}
			sess, err := e.sessions.Ensure(t.Context(), b, ticket)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = e.sessions.Stop(context.Background(), sess.ID) })
			if err := e.store.UpdateSessionHarness(t.Context(), sess.ID, "agy"); err != nil {
				t.Fatal(err)
			}
			if err := e.store.UpdateSessionModel(t.Context(), sess.ID, tc.refused); err != nil {
				t.Fatal(err)
			}
			refuse("", tc.label)   // persisted override outranks the board default
			resp := run("default") // clearing the override falls back to the free pool
			assertStatus(t, resp, 200)
			if !decodeJSON[struct{ Started bool }](t, resp).Started {
				t.Fatal("worker did not start")
			}
			refuse(tc.refused, tc.label) // refused switch leaves the live agent alone
			if model, running := e.sessions.AgentModel(sess.ID); !running || model != tc.configured {
				t.Fatalf("after refused switch: model=%q running=%v", model, running)
			}
		})
	}
}
