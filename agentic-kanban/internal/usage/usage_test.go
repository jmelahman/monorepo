package usage

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseClaudeScreenWeeklyLine(t *testing.T) {
	now := time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC)
	screen := "\x1b[2mSome task output\n" +
		"You've used 92.5% of your weekly limit · resets Dec 18, 12pm\n" +
		"? for shortcuts\n"
	got := ParseClaudeScreen(screen, now)
	if len(got) != 1 {
		t.Fatalf("got %d lines, want 1: %+v", len(got), got)
	}
	lim := got[0]
	if lim.Kind != "weekly" || lim.Percent != 92.5 {
		t.Fatalf("limit = %+v, want weekly 92.5%%", lim)
	}
	if lim.ResetText != "Dec 18, 12pm" {
		t.Fatalf("reset text = %q", lim.ResetText)
	}
	want := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	if lim.ResetsAt == nil || !lim.ResetsAt.Equal(want) {
		t.Fatalf("resets at = %v, want %v", lim.ResetsAt, want)
	}
}

func TestParseClaudeScreenSessionAndRelativeReset(t *testing.T) {
	now := time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC)
	got := ParseClaudeScreen("You’ve used 97% of your 5-hour limit · resets in 2h 30m\n", now)
	if len(got) != 1 {
		t.Fatalf("got %+v", got)
	}
	if got[0].Kind != "session" || got[0].Percent != 97 {
		t.Fatalf("limit = %+v", got[0])
	}
	want := now.Add(2*time.Hour + 30*time.Minute)
	if got[0].ResetsAt == nil || !got[0].ResetsAt.Equal(want) {
		t.Fatalf("resets at = %v, want %v", got[0].ResetsAt, want)
	}
}

func TestParseClaudeCache(t *testing.T) {
	raw := []byte(`{
	  "cachedUsageUtilization": {
	    "fetchedAtMs": 1797466714485,
	    "utilization": {
	      "five_hour": {"utilization": 99, "utilization_precise": 98.9, "resets_at": "2026-12-17T01:40:00+00:00"},
	      "seven_day": {"utilization": 93, "utilization_precise": 92.5, "resets_at": "2026-12-18T18:00:00+00:00"},
	      "limits": [
	        {"kind": "session", "percent": 99, "percent_precise": 98.9, "resets_at": "2026-12-17T01:40:00+00:00"},
	        {"kind": "weekly_all", "percent": 93, "percent_precise": 92.5, "resets_at": "2026-12-18T18:00:00+00:00"}
	      ]
	    }
	  }
	}`)
	plan, fetched := ParseClaudeCache(raw)
	if plan == nil || fetched != 1797466714485 {
		t.Fatalf("plan=%+v fetched=%d", plan, fetched)
	}
	if plan.WeeklyPercent == nil || *plan.WeeklyPercent != 92.5 || plan.SessionPercent == nil || *plan.SessionPercent != 98.9 {
		t.Fatalf("plan = %+v", plan)
	}
	if plan.WeeklyResetsAt == nil || plan.WeeklyResetsAt.Format(time.RFC3339) != "2026-12-18T18:00:00Z" {
		t.Fatalf("weekly reset = %v", plan.WeeklyResetsAt)
	}
	if plan.Source != "claude-cache" || plan.LastSeenAt == nil {
		t.Fatalf("source/last seen = %q %v", plan.Source, plan.LastSeenAt)
	}
}

func TestReadClaudeCachePrefersNewestCandidate(t *testing.T) {
	home := t.TempDir()
	configDir := filepath.Join(home, "claude-config")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(path string, fetched int64, weekly float64) {
		t.Helper()
		raw := []byte(fmt.Sprintf(`{"cachedUsageUtilization":{"fetchedAtMs":%d,"utilization":{"limits":[{"kind":"weekly_all","percent":%g,"resets_at":"2026-12-18T18:00:00Z"}]}}}`, fetched, weekly))
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(home, ".claude.json"), 100, 10)
	write(filepath.Join(configDir, ".claude.json"), 200, 90)
	t.Setenv("CLAUDE_CONFIG_DIR", configDir)
	got := ReadClaudeCache(home)
	if got == nil || got.WeeklyPercent == nil || *got.WeeklyPercent != 90 {
		t.Fatalf("got %+v, want newest config-dir value 90", got)
	}
}

func TestClaudeScreenCacheRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage-claude-screen.json")
	now := time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC)
	limits := ParseClaudeScreen("You've used 91% of your weekly limit · resets Dec 18, 12pm", now)
	merged := MergeClaudeScreen(nil, limits, now)
	if err := WriteClaudeScreenCache(path, merged); err != nil {
		t.Fatal(err)
	}
	got := ReadClaudeScreenCache(path)
	if got == nil || got.WeeklyPercent == nil || *got.WeeklyPercent != 91 || got.Source != "claude-screen" {
		t.Fatalf("cache = %+v", got)
	}
	if got.LastSeenAt == nil || !got.LastSeenAt.Equal(now) {
		t.Fatalf("last seen = %v, want %v", got.LastSeenAt, now)
	}
}

func TestParseOpencodeStats(t *testing.T) {
	raw := []byte(`{
	  "range": {"from": 1796882400000, "to": 1797467336875},
	  "sessions": 6,
	  "tokens": {"input": 396713, "output": 33489, "reasoning": 22348, "cache": {"read": 4276096, "write": 0}},
	  "cost": 0.42
	}`)
	now := time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC)
	plan, err := ParseOpencodeStats(raw, now)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Source != "opencode-stats" || plan.WindowDays != 7 {
		t.Fatalf("plan = %+v", plan)
	}
	if plan.CostUSD == nil || *plan.CostUSD != 0.42 {
		t.Fatalf("cost = %v", plan.CostUSD)
	}
	if plan.Tokens == nil || plan.Tokens.Input != 396713 || plan.Tokens.Output != 33489 ||
		plan.Tokens.Reasoning != 22348 || plan.Tokens.CacheRead != 4276096 || plan.Tokens.Total != 4728646 {
		t.Fatalf("tokens = %+v", plan.Tokens)
	}
	if plan.LastSeenAt == nil || plan.LastSeenAt.UnixMilli() != 1797467336875 {
		t.Fatalf("last seen = %v", plan.LastSeenAt)
	}
}

func TestReadOpencodeDB(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "opencode.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE session_v2 (
		id text PRIMARY KEY, cost real DEFAULT 0 NOT NULL,
		tokens_input integer DEFAULT 0 NOT NULL, tokens_output integer DEFAULT 0 NOT NULL,
		tokens_reasoning integer DEFAULT 0 NOT NULL, tokens_cache_read integer DEFAULT 0 NOT NULL,
		tokens_cache_write integer DEFAULT 0 NOT NULL,
		time_created integer NOT NULL, time_updated integer NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC)
	recent := now.Add(-24 * time.Hour).UnixMilli()
	old := now.Add(-10 * 24 * time.Hour).UnixMilli()
	if _, err := db.Exec(`INSERT INTO session_v2 VALUES
		('a', 0.25, 100, 20, 5, 1000, 0, ?, ?),
		('b', 0.17, 50, 10, 1, 500, 0, ?, ?),
		('old', 9.99, 999, 999, 999, 9999, 999, ?, ?)`,
		recent, recent, recent, recent, old, old); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	plan, err := ReadOpencodeDB(path, now, 7)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Source != "opencode-db" || plan.CostUSD == nil || *plan.CostUSD < 0.419 || *plan.CostUSD > 0.421 {
		t.Fatalf("plan = %+v", plan)
	}
	if plan.Tokens == nil || plan.Tokens.Input != 150 || plan.Tokens.Output != 30 || plan.Tokens.Total != 1686 {
		t.Fatalf("tokens = %+v", plan.Tokens)
	}
}
