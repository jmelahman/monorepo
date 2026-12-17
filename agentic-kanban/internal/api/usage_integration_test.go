package api_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmelahman/kanban/internal/api"
	"github.com/jmelahman/kanban/internal/board"
	"github.com/jmelahman/kanban/internal/db"
	"github.com/jmelahman/kanban/internal/sandbox"
)

func TestUsageEndpointAggregatesHarnessesPlansAndWorkers(t *testing.T) {
	home := t.TempDir()
	dataHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", dataHome)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(`{
	  "cachedUsageUtilization": {
	    "fetchedAtMs": 1797466714485,
	    "utilization": {
	      "limits": [
	        {"kind": "session", "percent": 99, "resets_at": "2026-12-17T01:40:00+00:00"},
	        {"kind": "weekly_all", "percent": 92.5, "resets_at": "2026-12-18T18:00:00+00:00"}
	      ]
	    }
	  }
	}`), 0o644); err != nil {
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

	byID := map[string]api.HarnessUsage{}
	for _, h := range got.Harnesses {
		byID[h.ID] = h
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
	if byID["claude"].Used != 1 || byID["opencode"].Used != 1 || byID["agy"].Used != 0 {
		t.Errorf("used counts = claude %d opencode %d agy %d",
			byID["claude"].Used, byID["opencode"].Used, byID["agy"].Used)
	}
	cp := byID["claude"].Plan
	if cp == nil || cp.Source != "claude-cache" || cp.WeeklyPercent == nil || *cp.WeeklyPercent != 92.5 {
		t.Fatalf("claude plan = %+v", cp)
	}
	if cp.WeeklyResetsAt == nil || cp.WeeklyResetsAt.Format(time.RFC3339) != "2026-12-18T18:00:00Z" {
		t.Fatalf("claude reset = %v", cp.WeeklyResetsAt)
	}
	op := byID["opencode"].Plan
	if op == nil || op.Source != "opencode-db" || op.CostUSD == nil || *op.CostUSD != 0.42 ||
		op.WindowDays != 7 || op.Tokens == nil || op.Tokens.Input != 100 {
		t.Fatalf("opencode plan = %+v", op)
	}
	if byID["agy"].Plan != nil {
		t.Fatalf("agy should expose no local plan, got %+v", byID["agy"].Plan)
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

func TestUsageClaudeScreenFallbackCachesLastSeen(t *testing.T) {
	home := t.TempDir()
	dataHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", dataHome)
	t.Setenv("CLAUDE_CONFIG_DIR", "")

	e := newEnv(t)
	ctx := context.Background()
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
	script := `printf "You've used 91%% of your weekly limit · resets Dec 18, 12pm\n"; sleep 30`
	started, err := m.StartStandalone(sess.ID, sb, "claude", []string{"bash", "-c", script}, e.dir)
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
	var cp api.HarnessUsage
	for _, h := range got.Harnesses {
		if h.ID == "claude" {
			cp = h
		}
	}
	if cp.Plan == nil || cp.Plan.Source != "claude-screen" || cp.Plan.WeeklyPercent == nil || *cp.Plan.WeeklyPercent != 91 {
		t.Fatalf("claude plan = %+v", cp.Plan)
	}
	if cp.Plan.LastSeenAt == nil {
		t.Fatal("screen plan has no last_seen_at")
	}
	if _, err := os.Stat(filepath.Join(e.dir, "usage-claude-screen.json")); err != nil {
		t.Fatalf("screen cache not written: %v", err)
	}

	// Stop the worker: the cached last-seen value remains available.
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
		if h.ID == "claude" && (h.Plan == nil || h.Plan.WeeklyPercent == nil || *h.Plan.WeeklyPercent != 91) {
			t.Fatalf("claude plan after stop = %+v", h.Plan)
		}
	}
}
