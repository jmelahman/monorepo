package api_test

import (
	"context"
	"database/sql"
	"encoding/json"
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
	"github.com/jmelahman/kanban/internal/usage"
)

// pbVarint encodes v as a protobuf varint.
func pbVarint(v uint64) []byte {
	var enc []byte
	for v >= 0x80 {
		enc = append(enc, byte(v)|0x80)
		v >>= 7
	}
	return append(enc, byte(v))
}

// pbPutInt appends a protobuf varint field to buf.
func pbPutInt(buf []byte, num, v uint64) []byte {
	return append(append(buf, pbVarint(num<<3)...), pbVarint(v)...)
}

// pbPutMsg appends a protobuf length-delimited field to buf.
func pbPutMsg(buf []byte, num uint64, body []byte) []byte {
	return append(append(append(buf, pbVarint(num<<3|2)...), pbVarint(uint64(len(body)))...), body...)
}

// agyGenRecord builds one gen_metadata blob shaped like Antigravity's: the
// generation message (field 1) carrying the usage stats (field 4) and the
// context pair (field 9 → 10). pairs are the usage submessage's (num, value)
// varint fields; ctx pairs the conversation's used/limit context counts.
func agyGenRecord(pairs []uint64, ctx []byte) []byte {
	var stats []byte
	for i := 0; i+1 < len(pairs); i += 2 {
		stats = pbPutInt(stats, pairs[i], pairs[i+1])
	}
	var gen []byte
	gen = pbPutMsg(gen, 4, stats)
	if ctx != nil {
		gen = pbPutMsg(gen, 9, pbPutMsg(nil, 10, ctx))
	}
	return pbPutMsg(nil, 1, gen)
}

// seedAgyConversation writes one Antigravity conversation database with a
// gen_metadata row per record under home's conversations dir.
func seedAgyConversation(t *testing.T, home, name string, records ...[]byte) {
	t.Helper()
	dir := filepath.Join(home, ".gemini", "antigravity-cli", "conversations")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE gen_metadata (idx integer, data blob, size integer NOT NULL DEFAULT 0, PRIMARY KEY (idx))`); err != nil {
		t.Fatal(err)
	}
	for i, rec := range records {
		if _, err := db.Exec(`INSERT INTO gen_metadata (idx, data) VALUES (?, ?)`, i, rec); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestUsageEndpointAggregatesHarnessesPlansAndWorkers(t *testing.T) {
	home := t.TempDir()
	dataHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", dataHome)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	binDir := t.TempDir()
	agyReset := time.Now().UTC().Truncate(time.Second).Add(6 * time.Hour)
	agyScript := fmt.Sprintf(`#!/bin/sh
cat <<'JSON'
{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[
  {"name":"Gemini Models","buckets":[
    {"id":"gemini-weekly","window":"weekly","remaining_fraction":0.21,"reset_time":%q},
    {"id":"gemini-5h","window":"5h","remaining_fraction":1,"disabled":true}
  ]},
  {"name":"Claude and GPT models","buckets":[
    {"id":"3p-weekly","window":"weekly","remaining_fraction":1},
    {"id":"3p-5h","window":"5h","remaining_fraction":1}
  ]}
]}}}
JSON
`, agyReset.Format(time.RFC3339))
	if err := os.WriteFile(filepath.Join(binDir, "agy"), []byte(agyScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KANBAN_AGENTS_BIN", binDir)
	fetchedAt := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	weeklyReset := fetchedAt.Add(48 * time.Hour)
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), fmt.Appendf(nil, `{
	  "cachedUsageUtilization": {
	    "fetchedAtMs": %d,
	    "utilization": {
	      "limits": [
	        {"kind": "session", "percent": 99, "resets_at": %q},
	        {"kind": "weekly_all", "percent": 92.5, "resets_at": %q}
	      ]
	    }
	  }
	}`, fetchedAt.UnixMilli(), fetchedAt.Add(30*time.Minute).Format(time.RFC3339), weeklyReset.Format(time.RFC3339)), 0o644); err != nil {
		t.Fatal(err)
	}
	opencodeDir := filepath.Join(dataHome, "opencode")
	if err := os.MkdirAll(opencodeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	odb, err := sql.Open("sqlite", "file:"+filepath.Join(opencodeDir, "opencode.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := odb.Exec(`CREATE TABLE session_v2 (
		id text PRIMARY KEY, cost real DEFAULT 0 NOT NULL,
		tokens_input integer DEFAULT 0 NOT NULL, tokens_output integer DEFAULT 0 NOT NULL,
		tokens_reasoning integer DEFAULT 0 NOT NULL, tokens_cache_read integer DEFAULT 0 NOT NULL,
		tokens_cache_write integer DEFAULT 0 NOT NULL,
		time_created integer NOT NULL, time_updated integer NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := odb.Exec(`INSERT INTO session_v2 VALUES ('s1', 0.42, 100, 20, 5, 1000, 0, ?, ?)`,
		now.Add(-time.Hour).UnixMilli(), now.Add(-time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	_ = odb.Close()

	// One recent Antigravity conversation with two generations. The usage
	// stats' field numbers match what the CLI writes today; see
	// usage.ReadAgyDBs for the field map.
	seedAgyConversation(t, home, "a1b2c3d4.db",
		agyGenRecord([]uint64{1, 1533, 2, 1000, 5, 5000, 6, 24, 9, 50, 10, 200}, nil),
		agyGenRecord([]uint64{1, 1533, 2, 800, 5, 9000, 6, 24, 9, 30, 10, 120},
			append(pbPutInt(nil, 1, 10000), pbPutInt(nil, 4, 512000)...)),
	)

	// A Codex rollout whose newest token_count carries rate_limits; the
	// later empty "premium" snapshot must not hide it.
	codexSessionReset := now.Add(2 * time.Hour).Truncate(time.Second).UTC()
	codexWeeklyReset := now.Add(72 * time.Hour).Truncate(time.Second).UTC()
	codexDay := filepath.Join(home, ".codex", "sessions", now.Format("2006"), now.Format("01"), now.Format("02"))
	if err := os.MkdirAll(codexDay, 0o755); err != nil {
		t.Fatal(err)
	}
	ts := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339Nano) }
	rollout := fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":{"id":"x"}}
{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"limit_id":"codex","primary":{"used_percent":40.0,"window_minutes":300,"resets_at":%d},"secondary":{"used_percent":16.0,"window_minutes":10080,"resets_at":%d}}}}
{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"limit_id":"codex","primary":{"used_percent":42.0,"window_minutes":300,"resets_at":%d},"secondary":{"used_percent":17.0,"window_minutes":10080,"resets_at":%d}}}}
{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"limit_id":"premium","primary":null,"secondary":null}}}
`, ts(-10*time.Minute),
		ts(-9*time.Minute), codexSessionReset.Unix(), codexWeeklyReset.Unix(),
		ts(-8*time.Minute), codexSessionReset.Unix(), codexWeeklyReset.Unix(),
		ts(-7*time.Minute))
	if err := os.WriteFile(filepath.Join(codexDay, "rollout-2026-12-18T10-00-00-abc.jsonl"), []byte(rollout), 0o644); err != nil {
		t.Fatal(err)
	}

	e := newEnv(t)
	ctx := context.Background()
	makeBoard := func(name, repo string, limits map[string]int) *db.Board {
		t.Helper()
		if _, err := board.Init(repo, board.Board{
			Name:     name,
			Columns:  []string{"Doing"},
			Director: &board.Director{MaxSessions: 8, HarnessLimits: limits},
		}); err != nil {
			t.Fatal(err)
		}
		b := &db.Board{
			Name: name, Slug: name, RepoPath: repo,
			WorktreeRoot: filepath.Join(e.dir, "wt-"+name), BaseBranch: "main",
		}
		if err := e.store.CreateBoard(ctx, b); err != nil {
			t.Fatal(err)
		}
		return b
	}
	repoA := e.repoPath
	repoB := filepath.Join(t.TempDir(), "repo-b")
	mustGit(t, "", "init", "-q", "-b", "main", repoB)
	mustGit(t, repoB, "config", "user.email", "test@example.com")
	mustGit(t, repoB, "config", "user.name", "Test")
	mustGit(t, repoB, "commit", "--allow-empty", "-q", "-m", "init")
	bA := makeBoard("Alpha", repoA, map[string]int{"claude": 0, "agy": 2, "opencode": 4})
	bB := makeBoard("Beta", repoB, map[string]int{"claude": 0, "agy": 1, "opencode": 2})

	// Two running workers: one claude on Alpha, one opencode on Beta.
	tkA := e.seedTicket(bA, "Claude task")
	sessA := e.seedSession(tkA)
	tkB := e.seedTicket(bB, "OpenCode task")
	sessB := e.seedSession(tkB)

	m := e.sessions
	m.SetDirect(true)
	for _, w := range []struct {
		id      int64
		harness string
	}{
		{sessA.ID, "claude"},
		{sessB.ID, "opencode"},
	} {
		sb := &sandbox.Sandbox{ID: fmt.Sprintf("usage-%d", w.id), Spec: sandbox.Spec{Dir: e.dir, Direct: true}}
		started, err := m.StartStandalone(w.id, sb, w.harness, []string{"bash", "-c", "sleep 30"}, e.dir)
		if err != nil || !started {
			t.Fatalf("StartStandalone(%d) = %v, %v", w.id, started, err)
		}
		id := w.id
		t.Cleanup(func() { m.StopAgent(context.Background(), id) })
	}
	t.Cleanup(func() { _ = e.store.UpdateSessionStatus(context.Background(), sessB.ID, db.SessionStatusIdle) })

	resp := e.get("/api/usage")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/usage status=%d", resp.StatusCode)
	}
	var got api.UsageResponse
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	// `agy usage --json` runs in the background so GET /api/usage never waits
	// for it; poll until the first sample populates agy's weekly quota.
	byID := map[string]api.HarnessUsage{}
	deadline := time.Now().Add(5 * time.Second)
	for {
		clear(byID)
		for _, h := range got.Harnesses {
			byID[h.ID] = h
		}
		if ag := byID["agy"].Plan; ag != nil && ag.WeeklyPercent != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("agy weekly quota did not arrive: %+v", byID["agy"].Plan)
		}
		time.Sleep(10 * time.Millisecond)
		resp = e.get("/api/usage")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/usage status=%d", resp.StatusCode)
		}
		got = api.UsageResponse{}
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	for id, wantCap := range map[string]int{"claude": 0, "agy": 3, "opencode": 6} {
		h, ok := byID[id]
		if !ok {
			t.Fatalf("missing harness %q in %+v", id, got.Harnesses)
		}
		if h.Limit == nil || *h.Limit != wantCap {
			t.Errorf("harness %s limit = %v, want %d", id, h.Limit, wantCap)
		}
	}
	if h, ok := byID["codex"]; !ok || h.Label != "Codex" || h.Used != 0 || h.Limit != nil {
		t.Errorf("codex usage = %+v (ok=%v); want zeroed", h, ok)
	}
	xp := byID["codex"].Plan
	if xp == nil || xp.Source != "codex-rollout" || xp.SessionPercent == nil || *xp.SessionPercent != 42 ||
		xp.WeeklyPercent == nil || *xp.WeeklyPercent != 17 {
		t.Fatalf("codex plan = %+v", xp)
	}
	if xp.SessionResetsAt == nil || !xp.SessionResetsAt.Equal(codexSessionReset) ||
		xp.WeeklyResetsAt == nil || !xp.WeeklyResetsAt.Equal(codexWeeklyReset) {
		t.Fatalf("codex resets = %v / %v", xp.SessionResetsAt, xp.WeeklyResetsAt)
	}
	if byID["claude"].Used != 1 || byID["opencode"].Used != 1 || byID["agy"].Used != 0 {
		t.Errorf("used counts = claude %d opencode %d agy %d",
			byID["claude"].Used, byID["opencode"].Used, byID["agy"].Used)
	}
	cp := byID["claude"].Plan
	if cp == nil || cp.Source != "claude-cache" || cp.WeeklyPercent == nil || *cp.WeeklyPercent != 92.5 {
		t.Fatalf("claude plan = %+v", cp)
	}
	if cp.WeeklyResetsAt == nil || !cp.WeeklyResetsAt.Equal(weeklyReset) || cp.SessionPercent != nil || !cp.Stale || !cp.WeeklyStale || cp.WeeklySource != "claude-cache" {
		t.Fatalf("claude reset = %v", cp.WeeklyResetsAt)
	}
	op := byID["opencode"].Plan
	if op == nil || op.Source != "opencode-db" || op.CostUSD == nil || *op.CostUSD != 0.42 ||
		op.WindowDays != 7 || op.Tokens == nil || op.Tokens.Input != 100 {
		t.Fatalf("opencode plan = %+v", op)
	}
	ag := byID["agy"].Plan
	if ag == nil || ag.Source != "agy-db" || ag.WindowDays != 7 || ag.Tokens == nil {
		t.Fatalf("agy plan = %+v", ag)
	}
	if ag.Tokens.Input != 1800 || ag.Tokens.CacheRead != 14000 ||
		ag.Tokens.Output != 320 || ag.Tokens.Reasoning != 80 {
		t.Fatalf("agy tokens = %+v", ag.Tokens)
	}
	if ag.Tokens.Total != 16200 {
		t.Fatalf("agy token total = %d", ag.Tokens.Total)
	}
	// The plan quota comes from `agy usage --json`, not the conversation's
	// context pair (10000/512000 would be ~1.95%). The binding weekly quota
	// is 79% used with its reset; the enabled 5h bucket is 0% used.
	if ag.WeeklyPercent == nil || *ag.WeeklyPercent != 79 ||
		ag.WeeklyResetsAt == nil || !ag.WeeklyResetsAt.Equal(agyReset) || ag.WeeklySource != "agy-usage" {
		t.Fatalf("agy weekly quota = %+v", ag)
	}
	if ag.SessionPercent == nil || *ag.SessionPercent != 0 {
		t.Fatalf("agy session percent = %v, want 0 from the enabled 5h bucket", ag.SessionPercent)
	}
	if ag.CostUSD != nil {
		t.Fatalf("agy plan should expose no cost, got %+v", ag.CostUSD)
	}
	if ag.LastSeenAt == nil {
		t.Fatal("agy plan has no last_seen_at")
	}
	if len(got.Workers) != 2 {
		t.Fatalf("workers = %+v, want 2", got.Workers)
	}
	seenProjects := map[string]string{}
	for _, w := range got.Workers {
		seenProjects[w.Harness] = w.Project
		if w.Title == "" || w.BoardID == 0 || w.TicketID == 0 || w.Activity == "" {
			t.Errorf("worker missing fields: %+v", w)
		}
	}
	if seenProjects["claude"] != "Alpha" || seenProjects["opencode"] != "Beta" {
		t.Errorf("worker projects = %+v", seenProjects)
	}
}

func seedClaudeUsageCache(t *testing.T, home string, fetched time.Time) {
	t.Helper()
	raw := fmt.Appendf(nil, `{"cachedUsageUtilization":{"fetchedAtMs":%d,"utilization":{
		"five_hour":{"utilization":35},"seven_day":{"utilization":17}
	}}}`, fetched.UnixMilli())
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func readClaudeUsage(t *testing.T, e *testEnv) *usage.PlanUsage {
	t.Helper()
	resp := e.get("/api/usage")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/usage: %s", resp.Status)
	}
	var got api.UsageResponse
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	for _, h := range got.Harnesses {
		if h.ID == "claude" && h.Plan != nil {
			return h.Plan
		}
	}
	t.Fatal("no Claude plan in /api/usage")
	return nil
}

func TestUsageClaudeScreenRefreshCachesLastSeen(t *testing.T) {
	for _, tc := range []struct {
		name   string
		age    time.Duration
		source string
	}{
		{"no_cache", 0, "claude-screen"},
		{"stale_cache", 2 * time.Hour, "claude-mixed"},
		{"fresh_cache", 5 * time.Minute, "claude-mixed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_DATA_HOME", t.TempDir())
			t.Setenv("CLAUDE_CONFIG_DIR", "")
			t.Setenv("CODEX_HOME", "")
			t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())

			now := time.Now()
			fetched := now.Add(-tc.age).Truncate(time.Millisecond)
			if tc.age > 0 {
				seedClaudeUsageCache(t, home, fetched)
			}
			e := newEnv(t)
			if tc.age > 0 {
				initial := readClaudeUsage(t, e)
				if initial.SessionPercent == nil || *initial.SessionPercent != 35 {
					t.Fatalf("initial session plan = %+v", initial)
				}
			}
			b := e.seedBoard("Screen")
			if _, err := board.Init(e.repoPath, board.Board{
				Name: "Screen", Columns: []string{"Doing"},
			}); err != nil {
				t.Fatal(err)
			}
			tk := e.seedTicket(b, "Screen task")
			sess := e.seedSession(tk)
			m := e.sessions
			m.SetDirect(true)
			sb := &sandbox.Sandbox{ID: "usage-screen", Spec: sandbox.Spec{Dir: e.dir, Direct: true}}
			script := `printf "You've used 92%% of your 5-hour limit · resets in 2h\n"; sleep 30`
			started, err := m.StartStandalone(sess.ID, sb, "claude", []string{"bash", "-c", script}, e.dir)
			if err != nil || !started {
				t.Fatalf("StartStandalone = %v, %v", started, err)
			}
			ctx := context.Background()
			t.Cleanup(func() { m.StopAgent(ctx, sess.ID) })

			deadline := time.Now().Add(5 * time.Second)
			for {
				raw, _ := m.AgentScreen(sess.ID)
				if len(raw) > 0 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("no worker screen")
				}
				time.Sleep(50 * time.Millisecond)
			}

			plan := readClaudeUsage(t, e)
			if plan.Source != tc.source || plan.SessionPercent == nil || *plan.SessionPercent != 92 {
				t.Fatalf("Claude plan = %+v, want %s and 92%% session", plan, tc.source)
			}
			if plan.LastSeenAt == nil || plan.SessionAsOf == nil ||
				!plan.LastSeenAt.Equal(*plan.SessionAsOf) || plan.SessionAsOf.Before(now) ||
				plan.SessionResetsAt == nil {
				t.Fatalf("session observation time or reset missing: %+v", plan)
			}
			if tc.age > 0 && (plan.WeeklyPercent == nil || *plan.WeeklyPercent != 17 ||
				plan.WeeklyAsOf == nil || !plan.WeeklyAsOf.Equal(fetched)) {
				t.Fatalf("weekly limit or its JSON fetch time changed: %+v", plan)
			}

			// Repeated polls of the same countdown text don't refresh the timestamp.
			again := readClaudeUsage(t, e)
			if again.SessionAsOf == nil || !again.SessionAsOf.Equal(*plan.SessionAsOf) {
				t.Fatalf("unchanged screen refreshed session_as_of: %v -> %v", plan.SessionAsOf, again.SessionAsOf)
			}

			// After the worker stops, the persisted screen reading still wins
			// without aging the other limit forward.
			m.StopAgent(ctx, sess.ID)
			deadline = time.Now().Add(5 * time.Second)
			for m.AgentRunning(sess.ID) {
				if time.Now().After(deadline) {
					t.Fatal("agent did not stop")
				}
				time.Sleep(50 * time.Millisecond)
			}
			afterStop := readClaudeUsage(t, e)
			if afterStop.Source != plan.Source || afterStop.SessionPercent == nil ||
				*afterStop.SessionPercent != *plan.SessionPercent || afterStop.SessionAsOf == nil ||
				!afterStop.SessionAsOf.Equal(*plan.SessionAsOf) {
				t.Fatalf("screen reading not preserved after stop: %+v", afterStop)
			}
		})
	}
}

func TestUsageClaudeOlderScreenLimitDoesNotOverrideCache(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())

	e := newEnv(t)
	now := time.Now()
	fetched := now.Add(-time.Hour).Truncate(time.Millisecond)
	newer := now.Add(-time.Minute)
	seedClaudeUsageCache(t, home, fetched)
	path := filepath.Join(e.dir, "usage-claude-screen.json")
	if err := usage.WriteClaudeScreenCache(path, &usage.PlanUsage{
		Source:         "claude-screen",
		LastSeenAt:     &newer,
		WeeklyPercent:  new(float64(99)),
		WeeklyAsOf:     new(now.Add(-2 * time.Hour)),
		SessionPercent: new(float64(60)),
		SessionAsOf:    &newer,
	}); err != nil {
		t.Fatal(err)
	}

	got := readClaudeUsage(t, e)
	if got.Source != "claude-mixed" ||
		got.WeeklyPercent == nil || *got.WeeklyPercent != 17 ||
		got.WeeklyAsOf == nil || !got.WeeklyAsOf.Equal(fetched) ||
		got.SessionPercent == nil || *got.SessionPercent != 60 ||
		got.SessionAsOf == nil || !got.SessionAsOf.Equal(newer) {
		t.Fatalf("Claude plan did not merge by limit age: %+v", got)
	}
}

func TestUsageOpencodeScreenFallbackCachesLastSeen(t *testing.T) {
	home := t.TempDir()
	dataHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", dataHome)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	// No opencode.db and no resolved opencode binary: the screen footer is
	// the only local usage signal.
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())

	e := newEnv(t)
	ctx := context.Background()
	b := e.seedBoard("OpenCode Screen Usage")
	if _, err := board.Init(e.repoPath, board.Board{
		Name: "OpenCode Screen Usage", Columns: []string{"Doing"},
	}); err != nil {
		t.Fatal(err)
	}
	tk := e.seedTicket(b, "OpenCode screen usage task")
	sess := e.seedSession(tk)
	m := e.sessions
	m.SetDirect(true)
	sb := &sandbox.Sandbox{ID: "usage-opencode-screen", Spec: sandbox.Spec{Dir: e.dir, Direct: true}}
	script := `printf "1h 21%% · 7d 20%% · 30d 10%%\n"; sleep 30`
	started, err := m.StartStandalone(sess.ID, sb, "opencode", []string{"bash", "-c", script}, e.dir)
	if err != nil || !started {
		t.Fatalf("StartStandalone = %v, %v", started, err)
	}
	t.Cleanup(func() { m.StopAgent(context.Background(), sess.ID) })

	deadline := time.Now().Add(5 * time.Second)
	for {
		raw, _ := m.AgentScreen(sess.ID)
		if len(raw) > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	resp := e.get("/api/usage")
	var got api.UsageResponse
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	var op api.HarnessUsage
	for _, h := range got.Harnesses {
		if h.ID == "opencode" {
			op = h
		}
	}
	if op.Plan == nil || op.Plan.Source != "opencode-screen" ||
		op.Plan.SessionPercent == nil || *op.Plan.SessionPercent != 21 ||
		op.Plan.WeeklyPercent == nil || *op.Plan.WeeklyPercent != 20 ||
		op.Plan.MonthlyPercent == nil || *op.Plan.MonthlyPercent != 10 {
		t.Fatalf("opencode plan = %+v", op.Plan)
	}
	if op.Plan.LastSeenAt == nil {
		t.Fatal("screen plan has no last_seen_at")
	}
	if _, err := os.Stat(filepath.Join(e.dir, "usage-opencode-screen.json")); err != nil {
		t.Fatalf("screen cache not written: %v", err)
	}

	// Stop the worker: the cached last-seen percentages remain available.
	m.StopAgent(ctx, sess.ID)
	deadline = time.Now().Add(5 * time.Second)
	for m.AgentRunning(sess.ID) {
		if time.Now().After(deadline) {
			t.Fatal("agent did not stop")
		}
		time.Sleep(50 * time.Millisecond)
	}
	resp = e.get("/api/usage")
	got = api.UsageResponse{}
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	for _, h := range got.Harnesses {
		if h.ID == "opencode" && (h.Plan == nil || h.Plan.Source != "opencode-screen" ||
			h.Plan.SessionPercent == nil || *h.Plan.SessionPercent != 21 ||
			h.Plan.WeeklyPercent == nil || *h.Plan.WeeklyPercent != 20) {
			t.Fatalf("opencode plan after stop = %+v", h.Plan)
		}
	}
}

func TestUsageOpencodeScreenOverlaysDBPlan(t *testing.T) {
	home := t.TempDir()
	dataHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", dataHome)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())

	opencodeDir := filepath.Join(dataHome, "opencode")
	if err := os.MkdirAll(opencodeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	odb, err := sql.Open("sqlite", "file:"+filepath.Join(opencodeDir, "opencode.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := odb.Exec(`CREATE TABLE session_v2 (
		id text PRIMARY KEY, cost real DEFAULT 0 NOT NULL,
		tokens_input integer DEFAULT 0 NOT NULL, tokens_output integer DEFAULT 0 NOT NULL,
		tokens_reasoning integer DEFAULT 0 NOT NULL, tokens_cache_read integer DEFAULT 0 NOT NULL,
		tokens_cache_write integer DEFAULT 0 NOT NULL,
		time_created integer NOT NULL, time_updated integer NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := odb.Exec(`INSERT INTO session_v2 VALUES ('s1', 0, 123, 45, 6, 700, 0, ?, ?)`,
		now.Add(-time.Hour).UnixMilli(), now.Add(-time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if err := odb.Close(); err != nil {
		t.Fatal(err)
	}

	e := newEnv(t)
	b := e.seedBoard("OpenCode DB Screen")
	if _, err := board.Init(e.repoPath, board.Board{
		Name: "OpenCode DB Screen", Columns: []string{"Doing"},
	}); err != nil {
		t.Fatal(err)
	}
	tk := e.seedTicket(b, "OpenCode DB screen task")
	sess := e.seedSession(tk)
	m := e.sessions
	m.SetDirect(true)
	sb := &sandbox.Sandbox{ID: "usage-opencode-db-screen", Spec: sandbox.Spec{Dir: e.dir, Direct: true}}
	script := `printf "~/repo:main  1h 21%% · 7d 20%% · 30d 10%%\n"; sleep 30`
	started, err := m.StartStandalone(sess.ID, sb, "opencode", []string{"bash", "-c", script}, e.dir)
	if err != nil || !started {
		t.Fatalf("StartStandalone = %v, %v", started, err)
	}
	t.Cleanup(func() { m.StopAgent(context.Background(), sess.ID) })

	deadline := time.Now().Add(5 * time.Second)
	for {
		raw, _ := m.AgentScreen(sess.ID)
		if len(raw) > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	resp := e.get("/api/usage")
	var got api.UsageResponse
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	var op api.HarnessUsage
	for _, h := range got.Harnesses {
		if h.ID == "opencode" {
			op = h
		}
	}
	if op.Plan == nil || op.Plan.Source != "opencode-db" ||
		op.Plan.CostUSD == nil || *op.Plan.CostUSD != 0 ||
		op.Plan.Tokens == nil || op.Plan.Tokens.Input != 123 ||
		op.Plan.SessionPercent == nil || *op.Plan.SessionPercent != 21 ||
		op.Plan.WeeklyPercent == nil || *op.Plan.WeeklyPercent != 20 ||
		op.Plan.MonthlyPercent == nil || *op.Plan.MonthlyPercent != 10 {
		t.Fatalf("opencode plan = %+v", op.Plan)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "usage-opencode-screen.json")); err != nil {
		t.Fatalf("screen cache not written: %v", err)
	}
}

// With no readable OpenCode database, the plan falls back to running the
// resolved `opencode stats --days 7 --json` and parsing its output.
func TestUsageOpencodeStatsFallbackRunsCLI(t *testing.T) {
	home := t.TempDir()
	dataHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", dataHome)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	// No opencode.db under XDG_DATA_HOME, so the database read fails and
	// the CLI runs instead. Pin the agents bin dir so the resolved opencode
	// is the script below, not whatever is on this machine.
	binDir := t.TempDir()
	statsJSON := `{"range":{"from":1796882400000,"to":1797467336875},"sessions":6,"tokens":{"input":396713,"output":33489,"reasoning":22348,"cache":{"read":4276096,"write":0}},"cost":0.42}`
	script := "#!/bin/sh\ncat <<'JSON'\n" + statsJSON + "\nJSON\n"
	if err := os.WriteFile(filepath.Join(binDir, "opencode"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KANBAN_AGENTS_BIN", binDir)

	e := newEnv(t)
	var op *api.HarnessUsage
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp := e.get("/api/usage")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/usage status=%d", resp.StatusCode)
		}
		var got api.UsageResponse
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		op = nil
		for i, h := range got.Harnesses {
			if h.ID == "opencode" {
				op = &got.Harnesses[i]
			}
		}
		if op != nil && op.Plan != nil && op.Plan.Source == "opencode-stats" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("opencode stats fallback did not arrive: %+v", op)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if op.Plan.CostUSD == nil || *op.Plan.CostUSD != 0.42 || op.Plan.WindowDays != 7 {
		t.Fatalf("opencode plan = %+v", op.Plan)
	}
	if op.Plan.Tokens == nil || op.Plan.Tokens.Input != 396713 || op.Plan.Tokens.Output != 33489 {
		t.Fatalf("opencode tokens = %+v", op.Plan.Tokens)
	}
}

// readOpencodeUsage returns the opencode plan /api/usage serves.
func readOpencodeUsage(t *testing.T, e *testEnv) *usage.PlanUsage {
	t.Helper()
	resp := e.get("/api/usage")
	defer resp.Body.Close()
	var got api.UsageResponse
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	for _, h := range got.Harnesses {
		if h.ID == "opencode" {
			return h.Plan
		}
	}
	return nil
}

// A reached weekly limit OpenCode logged outranks the day-old footer reading
// cached before it: the regression where the dial sat at 70%.
func TestUsageOpencodeLoggedLimitReachedShowsFull(t *testing.T) {
	home := t.TempDir()
	dataHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", dataHome)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())

	e := newEnv(t)
	now := time.Now().UTC()
	stale := now.Add(-28 * time.Hour)
	if err := usage.WriteOpencodeScreenCache(filepath.Join(e.dir, "usage-opencode-screen.json"), &usage.PlanUsage{
		Source: "opencode-screen", LastSeenAt: &stale,
		WeeklyPercent: new(float64(70)), SessionPercent: new(float64(15)), MonthlyPercent: new(float64(34)),
	}); err != nil {
		t.Fatal(err)
	}
	logDir := filepath.Join(dataHome, "opencode", "log")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatal(err)
	}
	hit := now.Add(-4 * time.Hour).Truncate(time.Millisecond)
	line := fmt.Sprintf("timestamp=%s level=ERROR run=8225aeda message=\"Failed to drain Session\" "+
		"cause=\"AI.Error: GoUsageLimitError: OpenCode Go usage limit reached (weekly, resets in 23h 33m). "+
		"To keep going now, turn on Use balance\"\n", hit.Format(time.RFC3339Nano))
	if err := os.WriteFile(filepath.Join(logDir, "opencode.log"), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}

	b := e.seedBoard("OpenCode uncapped")
	q := decodeJSON[api.QueueSummary](t, e.get(fmt.Sprintf("/api/boards/%d/queue", b.ID)))
	slot := q.HarnessSlots["opencode"]
	wantReset := hit.Add(23*time.Hour + 33*time.Minute)
	if slot.Limit == nil || *slot.Limit != 0 || slot.LimitedUntil == nil || !slot.LimitedUntil.Equal(wantReset) {
		t.Fatalf("uncapped OpenCode slot after logged limit: %+v", slot)
	}
	plan := readOpencodeUsage(t, e)
	if plan == nil || plan.WeeklyPercent == nil || *plan.WeeklyPercent != 100 ||
		plan.WeeklyResetsAt == nil || !plan.WeeklyResetsAt.Equal(wantReset) ||
		plan.WeeklyAsOf == nil || !plan.WeeklyAsOf.Equal(hit) {
		t.Fatalf("opencode plan = %+v, want weekly 100%% resetting %v", plan, wantReset)
	}
	if plan.SessionAsOf == nil || !plan.SessionAsOf.Equal(stale) {
		t.Fatalf("session as-of = %v, want the stale cache time %v", plan.SessionAsOf, stale)
	}
	raw, err := os.ReadFile(filepath.Join(e.dir, "usage-opencode-screen.json"))
	if err != nil || !strings.Contains(string(raw), `"weekly_percent": 100`) {
		t.Fatalf("screen cache not updated: %s, %v", raw, err)
	}
}

// A worker screen showing the limit-reached message beside its stale footer
// reads as full, with the reset the message gives.
func TestUsageOpencodeScreenLimitReachedShowsFull(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())

	e := newEnv(t)
	b := e.seedBoard("OpenCode Limit Reached")
	if _, err := board.Init(e.repoPath, board.Board{
		Name: "OpenCode Limit Reached", Columns: []string{"Doing"},
	}); err != nil {
		t.Fatal(err)
	}
	tk := e.seedTicket(b, "OpenCode limit reached task")
	sess := e.seedSession(tk)
	m := e.sessions
	m.SetDirect(true)
	sb := &sandbox.Sandbox{ID: "usage-opencode-limit-reached", Spec: sandbox.Spec{Dir: e.dir, Direct: true}}
	script := `printf "OpenCode Go usage limit reached (weekly, resets in 23h 34m).\n1h 15%% · 7d 70%% · 30d 34%%\n"; sleep 30`
	before := time.Now()
	started, err := m.StartStandalone(sess.ID, sb, "opencode", []string{"bash", "-c", script}, e.dir)
	if err != nil || !started {
		t.Fatalf("StartStandalone = %v, %v", started, err)
	}
	t.Cleanup(func() { m.StopAgent(context.Background(), sess.ID) })
	deadline := time.Now().Add(5 * time.Second)
	for {
		raw, _ := m.AgentScreen(sess.ID)
		if strings.Contains(string(raw), "30d") || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	plan := readOpencodeUsage(t, e)
	if plan == nil || plan.WeeklyPercent == nil || *plan.WeeklyPercent != 100 ||
		plan.WeeklyResetText != "in 23h 34m" || plan.WeeklyResetsAt == nil ||
		plan.WeeklyResetsAt.Before(before.Add(23*time.Hour+34*time.Minute)) ||
		plan.SessionPercent == nil || *plan.SessionPercent != 15 {
		t.Fatalf("opencode plan = %+v, want weekly 100%% with its reset", plan)
	}
	if plan.ReachedSeen != nil {
		t.Fatalf("cache-only memo served: %+v", plan.ReachedSeen)
	}
}

// Stopping an idle Codex worker is not new harness activity: an accurate
// rollout reading older than the stale threshold must not be dimmed stale
// just because the session stopped after it.
func TestStoppedIdleWorkerDoesNotMakeCodexUsageStale(t *testing.T) {
	now := time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", home)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())

	asOf := now.Add(-time.Hour)
	sessionReset := now.Add(2 * time.Hour)
	weeklyReset := now.Add(72 * time.Hour)
	day := filepath.Join(home, "sessions", asOf.Format("2006"), asOf.Format("01"), asOf.Format("02"))
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	rollout := fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"limit_id":"codex","primary":{"used_percent":28,"window_minutes":300,"resets_at":%d},"secondary":{"used_percent":79,"window_minutes":10080,"resets_at":%d}}}}`+"\n",
		asOf.Format(time.RFC3339Nano), sessionReset.Unix(), weeklyReset.Unix())
	path := filepath.Join(day, "rollout-idle.jsonl")
	if err := os.WriteFile(path, []byte(rollout), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, asOf, asOf); err != nil {
		t.Fatal(err)
	}

	e := newEnvWith(t, kanbantest.Options{UsageNow: func() time.Time { return now }})
	b := e.seedBoard("Codex Idle")
	e.initBoardFiles("Codex Idle", &board.Director{})
	tk := e.seedTicket(b, "Idle codex task")
	sess := e.seedSession(tk)
	if err := e.store.UpdateSessionHarness(t.Context(), sess.ID, "codex"); err != nil {
		t.Fatal(err)
	}
	started := now.Add(-2 * time.Hour).Unix()
	stopped := now.Add(-5 * time.Minute).Unix()
	if err := e.store.UpdateSessionLifecycle(t.Context(), sess.ID, db.SessionStatusStopped, nil, &started, &stopped, nil); err != nil {
		t.Fatal(err)
	}

	var got api.UsageResponse
	resp := e.get("/api/usage")
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	var codex *api.HarnessUsage
	for i := range got.Harnesses {
		if got.Harnesses[i].ID == "codex" {
			codex = &got.Harnesses[i]
		}
	}
	if codex == nil || codex.Plan == nil {
		t.Fatalf("missing codex plan in %+v", got.Harnesses)
	}
	p := codex.Plan
	if p.WeeklyPercent == nil || *p.WeeklyPercent != 79 || p.SessionPercent == nil || *p.SessionPercent != 28 {
		t.Fatalf("codex percentages = %+v", p)
	}
	if p.WeeklyStale || p.SessionStale || p.Stale {
		t.Fatalf("stopping an idle worker marked fresh codex usage stale: %+v", p)
	}
}

// An Antigravity quota-limit banner on a worker screen blocks dispatch until
// the printed reset, survives the worker stopping, and lifts only once that
// reset passes.
func TestUsageAgyScreenLimitSurvivesStopUntilReset(t *testing.T) {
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
	// The CLI reports an available weekly quota (20% used); the worker screen
	// banner's 100% reached limit must keep winning until its reset passes.
	agyScript := "#!/bin/sh\ncat <<'JSON'\n{\"status\":\"SUCCESS\",\"command\":{\"name\":\"usage\",\"data\":{\"groups\":[{\"buckets\":[{\"window\":\"weekly\",\"remaining_fraction\":0.8}]}]}}}\nJSON\n"
	if err := os.WriteFile(filepath.Join(binDir, "agy"), []byte(agyScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("KANBAN_AGENTS_BIN", binDir)

	e := newEnvWith(t, kanbantest.Options{UsageNow: getNow})
	b := e.seedBoard("Agy Limit")
	if _, err := board.Init(e.repoPath, board.Board{Name: "Agy Limit", Columns: []string{"Doing"}}); err != nil {
		t.Fatal(err)
	}
	tk := e.seedTicket(b, "Agy quota task")
	sess := e.seedSession(tk)
	m := e.sessions
	m.SetDirect(true)
	sb := &sandbox.Sandbox{ID: "usage-agy-limit", Spec: sandbox.Spec{Dir: e.dir, Direct: true}}
	script := `printf "Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 2h 3m.\n"; sleep 30`
	started, err := m.StartStandalone(sess.ID, sb, "agy", []string{"bash", "-c", script}, e.dir)
	if err != nil || !started {
		t.Fatalf("StartStandalone = %v, %v", started, err)
	}
	t.Cleanup(func() { m.StopAgent(context.Background(), sess.ID) })
	deadline := time.Now().Add(5 * time.Second)
	for {
		raw, _ := m.AgentScreen(sess.ID)
		if strings.Contains(string(raw), "quota reached") || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	wantReset := now.Add(2*time.Hour + 3*time.Minute)
	readAgy := func() *usage.PlanUsage {
		t.Helper()
		resp := e.get("/api/usage")
		defer resp.Body.Close()
		var got api.UsageResponse
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		for _, h := range got.Harnesses {
			if h.ID == "agy" {
				return h.Plan
			}
		}
		t.Fatal("missing agy harness")
		return nil
	}
	// `agy usage` runs in the background, so wait for its reading: whether it
	// has landed must not decide what the plan is expected to hold.
	var plan *usage.PlanUsage
	waitFor(t, 5*time.Second, "agy CLI quota", func() bool {
		plan = readAgy()
		return plan != nil && plan.WeeklyPercent != nil
	})
	// The CLI's 20% sits beside the banner's limit, which still blocks.
	assertLimited := func(when string) {
		t.Helper()
		if plan == nil || plan.QuotaPercent == nil || *plan.QuotaPercent != 100 ||
			plan.QuotaResetsAt == nil || !plan.QuotaResetsAt.Equal(wantReset) ||
			plan.QuotaResetText != "2h 3m" ||
			plan.WeeklyPercent == nil || *plan.WeeklyPercent != 20 || plan.WeeklySource != "agy-usage" ||
			!plan.LimitAt(getNow()).Until.Equal(wantReset) {
			t.Fatalf("agy plan %s = %+v", when, plan)
		}
	}
	assertLimited("while limited")
	if _, err := os.Stat(filepath.Join(e.dir, "usage-agy-screen.json")); err != nil {
		t.Fatalf("agy screen cache not written: %v", err)
	}

	m.StopAgent(context.Background(), sess.ID)
	deadline = time.Now().Add(5 * time.Second)
	for m.AgentRunning(sess.ID) {
		if time.Now().After(deadline) {
			t.Fatal("agent did not stop")
		}
		time.Sleep(50 * time.Millisecond)
	}
	plan = readAgy()
	assertLimited("after stop")

	setNow(wantReset.Add(time.Minute))
	deadline = time.Now().Add(5 * time.Second)
	for {
		plan = readAgy()
		if plan != nil && plan.WeeklyPercent != nil && *plan.WeeklyPercent == 20 &&
			plan.WeeklySource == "agy-usage" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("agy limit after reset = %+v, want CLI quota 20%%", plan)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A quota banner no usage sample saw while its worker ran is still recorded
// when the worker ends, so the limit isn't lost with the terminal.
func TestUsageAgyScreenLimitRecordedWhenUnreadWorkerEnds(t *testing.T) {
	for _, tc := range []struct {
		name, tail string
		stop       bool
	}{
		{name: "stopped", tail: "sleep 30", stop: true},
		{name: "exited", tail: "exit 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
			t.Setenv("HOME", t.TempDir())
			t.Setenv("XDG_DATA_HOME", t.TempDir())
			t.Setenv("CLAUDE_CONFIG_DIR", "")
			t.Setenv("CODEX_HOME", "")
			t.Setenv("KANBAN_AGENTS_BIN", t.TempDir())

			e := newEnvWith(t, kanbantest.Options{UsageNow: func() time.Time { return now }})
			b := e.seedBoard("Agy Unread")
			sess := e.seedSession(e.seedTicket(b, "Agy quota task"))
			m := e.sessions
			m.SetDirect(true)
			sb := &sandbox.Sandbox{ID: "usage-agy-unread", Spec: sandbox.Spec{Dir: e.dir, Direct: true}}
			script := `printf "Individual quota reached. Resets in 2h 3m.\n"; ` + tc.tail
			if started, err := m.StartStandalone(sess.ID, sb, "agy", []string{"bash", "-c", script}, e.dir); err != nil || !started {
				t.Fatalf("StartStandalone = %v, %v", started, err)
			}
			t.Cleanup(func() { m.StopAgent(context.Background(), sess.ID) })
			if tc.stop {
				waitFor(t, 5*time.Second, "quota banner", func() bool {
					raw, _ := m.AgentScreen(sess.ID)
					return strings.Contains(string(raw), "quota reached")
				})
				m.StopAgent(context.Background(), sess.ID)
			}
			waitFor(t, 5*time.Second, "agent to end", func() bool { return !m.AgentRunning(sess.ID) })

			resp := e.get("/api/usage")
			defer resp.Body.Close()
			var got api.UsageResponse
			if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
				t.Fatal(err)
			}
			for _, h := range got.Harnesses {
				if h.ID != "agy" {
					continue
				}
				if until := h.Plan.LimitAt(now).Until; !until.Equal(now.Add(2*time.Hour + 3*time.Minute)) {
					t.Fatalf("agy limit lost with the worker: until %v, plan %+v", until, h.Plan)
				}
				return
			}
			t.Fatal("missing agy harness")
		})
	}
}
