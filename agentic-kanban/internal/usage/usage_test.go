package usage

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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

func TestParseOpencodeScreenFooter(t *testing.T) {
	cases := []struct {
		name string
		text string
		want []OpencodeLimit
	}{
		{
			name: "clean",
			text: "1h 21% · 7d 20% · 30d 10%\n",
			want: []OpencodeLimit{
				{Kind: "session", Percent: 21},
				{Kind: "weekly", Percent: 20},
				{Kind: "monthly", Percent: 10},
			},
		},
		{
			name: "spaced and label variants",
			text: "1 hr   21 %  ·\n7 days 20% · 30 DAYS 10.5%",
			want: []OpencodeLimit{
				{Kind: "session", Percent: 21},
				{Kind: "weekly", Percent: 20},
				{Kind: "monthly", Percent: 10.5},
			},
		},
		{
			name: "dirty terminal",
			text: "\x1b[?2026h\x1b[24;46H\x1b[38;2;80;80;80m1h 21%\x1b[0m" +
				"\x1b[24;54H·\x1b[24;58H\x1b[38;2;80;80;80m7d 20%\x1b[0m" +
				"\x1b[24;66H·\x1b[24;70H\x1b[38;2;200;0;0m30d 10%\x1b[0m",
			want: []OpencodeLimit{
				{Kind: "session", Percent: 21},
				{Kind: "weekly", Percent: 20},
				{Kind: "monthly", Percent: 10},
			},
		},
		{
			name: "absent",
			text: "Ask anything\n> \n",
		},
		{
			name: "garbage",
			text: "10h 5% · 1h % · 7d 20 · 30d no% · 1d 50%",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseOpencodeScreen(tc.text)
			if len(got) != len(tc.want) {
				t.Fatalf("ParseOpencodeScreen(%q) = %+v, want %+v", tc.text, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("ParseOpencodeScreen(%q) = %+v, want %+v", tc.text, got, tc.want)
				}
			}
		})
	}
}

func TestMergeOpencodeScreenAndCacheRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage-opencode-screen.json")
	now := time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC)
	limits := ParseOpencodeScreen("1h 21% · 7d 20% · 30d 10%")
	merged := MergeOpencodeScreen(nil, limits, now)
	if merged.Source != "opencode-screen" ||
		merged.SessionPercent == nil || *merged.SessionPercent != 21 ||
		merged.WeeklyPercent == nil || *merged.WeeklyPercent != 20 ||
		merged.MonthlyPercent == nil || *merged.MonthlyPercent != 10 {
		t.Fatalf("merged = %+v", merged)
	}
	if merged.LastSeenAt == nil || !merged.LastSeenAt.Equal(now) || merged.LastSeenAt.Location() != time.UTC {
		t.Fatalf("last seen = %v, want %v UTC", merged.LastSeenAt, now)
	}
	if err := WriteOpencodeScreenCache(path, merged); err != nil {
		t.Fatal(err)
	}
	got := ReadOpencodeScreenCache(path)
	if got == nil || got.WeeklyPercent == nil || *got.WeeklyPercent != 20 ||
		got.SessionPercent == nil || *got.SessionPercent != 21 ||
		got.MonthlyPercent == nil || *got.MonthlyPercent != 10 ||
		got.Source != "opencode-screen" {
		t.Fatalf("cache = %+v", got)
	}
	if got.LastSeenAt == nil || !got.LastSeenAt.Equal(now) {
		t.Fatalf("cached last seen = %v, want %v", got.LastSeenAt, now)
	}

	// A partial reading keeps the other cached window.
	partial := MergeOpencodeScreen(got, []OpencodeLimit{{Kind: "weekly", Percent: 22}}, now.Add(time.Minute))
	if partial.SessionPercent == nil || *partial.SessionPercent != 21 ||
		partial.WeeklyPercent == nil || *partial.WeeklyPercent != 22 ||
		partial.MonthlyPercent == nil || *partial.MonthlyPercent != 10 {
		t.Fatalf("partial merge = %+v", partial)
	}
	// Unchanged reading leaves last_seen_at alone.
	same := MergeOpencodeScreen(partial, []OpencodeLimit{
		{Kind: "session", Percent: 21},
		{Kind: "weekly", Percent: 22},
		{Kind: "monthly", Percent: 10},
	}, now.Add(2*time.Minute))
	if same.LastSeenAt == nil || !same.LastSeenAt.Equal(now.Add(time.Minute)) {
		t.Fatalf("unchanged merge bumped last seen to %v", same.LastSeenAt)
	}
	// The clone helper deep-copies the monthly pointer too.
	monthly := MergeOpencodeScreen(partial, []OpencodeLimit{{Kind: "monthly", Percent: 11}}, now.Add(3*time.Minute))
	if monthly.MonthlyPercent == nil || *monthly.MonthlyPercent != 11 {
		t.Fatalf("monthly merge = %+v", monthly)
	}
	if partial.MonthlyPercent == nil || *partial.MonthlyPercent != 10 {
		t.Fatalf("monthly merge mutated its base: %+v", partial)
	}
}

func TestMergeOpencodeScreenMonthlyOnly(t *testing.T) {
	now := time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC)
	limits := ParseOpencodeScreen("30d 10%")
	if len(limits) != 1 || limits[0].Kind != "monthly" {
		t.Fatalf("ParseOpencodeScreen = %+v, want one monthly limit", limits)
	}
	merged, changed := MergeOpencodeScreenTracked(nil, limits, now)
	if merged == nil || !changed || merged.Source != "opencode-screen" ||
		merged.MonthlyPercent == nil || *merged.MonthlyPercent != 10 ||
		merged.LastSeenAt == nil || !merged.LastSeenAt.Equal(now) {
		t.Fatalf("MergeOpencodeScreenTracked(nil, monthly) = %+v, %v", merged, changed)
	}
	path := filepath.Join(t.TempDir(), "usage-opencode-monthly.json")
	if err := WriteOpencodeScreenCache(path, merged); err != nil {
		t.Fatal(err)
	}
	got := ReadOpencodeScreenCache(path)
	if got == nil || got.MonthlyPercent == nil || *got.MonthlyPercent != 10 {
		t.Fatalf("monthly-only cache = %+v", got)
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

func TestParseResetTextUSZonesAndOffsets(t *testing.T) {
	now := time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC)
	got := parseResetText("Dec 18, 12pm CT", now)
	if got == nil {
		t.Fatal("parseResetText(\"Dec 18, 12pm CT\") returned nil")
	}
	wantUTC := time.Date(2026, 12, 18, 18, 0, 0, 0, time.UTC)
	if !got.Equal(wantUTC) {
		t.Fatalf("CT reset = %v, want instant %v", got, wantUTC)
	}
	if off := got.Format("-07:00"); off != "-06:00" {
		t.Fatalf("CT offset = %s, want -06:00 (location %v)", off, got.Location())
	}

	et := parseResetText("Dec 18, 12pm ET", now)
	if et == nil || !et.Equal(time.Date(2026, 12, 18, 17, 0, 0, 0, time.UTC)) {
		t.Fatalf("ET reset = %v", et)
	}
	if off := et.Format("-07:00"); off != "-05:00" {
		t.Fatalf("ET offset = %s, want -05:00", off)
	}
	fixed := parseResetText("Dec 18, 12pm UTC+02:00", now)
	if fixed == nil || !fixed.Equal(time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("UTC+02:00 reset = %v", fixed)
	}
	if off := fixed.Format("-07:00"); off != "+02:00" {
		t.Fatalf("UTC+02:00 offset = %s", off)
	}
	// A plain local/UTC time still parses without a zone suffix.
	plain := parseResetText("Dec 18, 12pm", now)
	if plain == nil || !plain.Equal(time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("plain reset = %v", plain)
	}
}

func TestMergeClaudeScreenPreservesCachedLimitsAndTimestamps(t *testing.T) {
	base := &PlanUsage{
		Source:           "claude-screen",
		WeeklyPercent:    new(float64(90)),
		WeeklyResetsAt:   new(time.Date(2026, 12, 18, 18, 0, 0, 0, time.UTC)),
		WeeklyResetText:  "Dec 18, 12pm CT",
		SessionPercent:   new(float64(50)),
		SessionResetsAt:  new(time.Date(2026, 12, 17, 1, 0, 0, 0, time.UTC)),
		SessionResetText: "Dec 17, 1am",
		LastSeenAt:       new(time.Date(2026, 12, 16, 17, 0, 0, 0, time.UTC)),
	}
	now := time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC)
	// Only a weekly line: the cached session limit must survive.
	merged := MergeClaudeScreen(base, []ClaudeLimit{{
		Kind:      "weekly",
		Percent:   92,
		ResetsAt:  new(time.Date(2026, 12, 18, 18, 0, 0, 0, time.UTC)),
		ResetText: "Dec 18, 12pm CT",
	}}, now)
	if merged.SessionPercent == nil || *merged.SessionPercent != 50 || merged.SessionResetsAt == nil {
		t.Fatalf("session limit lost: %+v", merged)
	}
	if merged.WeeklyPercent == nil || *merged.WeeklyPercent != 92 {
		t.Fatalf("weekly not updated: %+v", merged)
	}
	if merged.LastSeenAt == nil || !merged.LastSeenAt.Equal(now) {
		t.Fatalf("last seen = %v, want %v", merged.LastSeenAt, now)
	}
	if merged.LastSeenAt.Location() != time.UTC {
		t.Fatalf("last seen location = %v, want UTC", merged.LastSeenAt.Location())
	}

	// Unchanged reading leaves last_seen_at and source alone.
	same := MergeClaudeScreen(merged, []ClaudeLimit{{
		Kind:      "weekly",
		Percent:   92,
		ResetsAt:  new(time.Date(2026, 12, 18, 18, 0, 0, 0, time.UTC)),
		ResetText: "Dec 18, 12pm CT",
	}}, now.Add(time.Minute))
	if same.LastSeenAt == nil || !same.LastSeenAt.Equal(now) {
		t.Fatalf("unchanged merge bumped last seen to %v", same.LastSeenAt)
	}

	// Missing reset fields must not clear the cached reset.
	partial := MergeClaudeScreen(merged, []ClaudeLimit{{Kind: "weekly", Percent: 93}}, now.Add(2*time.Minute))
	if partial.WeeklyPercent == nil || *partial.WeeklyPercent != 93 {
		t.Fatalf("weekly percent = %v", partial.WeeklyPercent)
	}
	if partial.WeeklyResetText != "Dec 18, 12pm CT" || partial.WeeklyResetsAt == nil || !partial.WeeklyResetsAt.Equal(*merged.WeeklyResetsAt) {
		t.Fatalf("reset fields cleared: %+v", partial)
	}

	// An older reset window must not overwrite a newer cached value.
	newer := &PlanUsage{
		Source:         "claude-screen",
		WeeklyPercent:  new(float64(95)),
		WeeklyResetsAt: new(time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)),
		LastSeenAt:     new(time.Date(2026, 12, 16, 19, 0, 0, 0, time.UTC)),
	}
	older := MergeClaudeScreen(newer, []ClaudeLimit{{
		Kind:     "weekly",
		Percent:  80,
		ResetsAt: new(time.Date(2026, 12, 18, 18, 0, 0, 0, time.UTC)),
	}}, now)
	if older.WeeklyPercent == nil || *older.WeeklyPercent != 95 || !older.LastSeenAt.Equal(*newer.LastSeenAt) {
		t.Fatalf("older limit overwrote newer: %+v", older)
	}
	// An observation timestamp older than the cached last_seen_at is ignored too.
	past := MergeClaudeScreen(newer, []ClaudeLimit{{
		Kind:     "weekly",
		Percent:  70,
		ResetsAt: new(time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)),
	}}, now)
	if past.WeeklyPercent == nil || *past.WeeklyPercent != 95 {
		t.Fatalf("older observation overwrote newer: %+v", past)
	}
}

func TestReadOpencodeDBCountsOldSessionUpdatedRecently(t *testing.T) {
	ClearCache()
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
	createdOld := now.Add(-30 * 24 * time.Hour).UnixMilli()
	updatedRecent := now.Add(-2 * time.Hour).UnixMilli()
	// Session-level approximation: this old session was updated recently, so
	// the whole row's lifetime totals count toward the last 7 days.
	if _, err := db.Exec(`INSERT INTO session_v2 VALUES ('old-touched', 1.25, 1000, 200, 50, 5000, 0, ?, ?)`,
		createdOld, updatedRecent); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	plan, err := ReadOpencodeDB(path, now, 7)
	if err != nil {
		t.Fatal(err)
	}
	if plan.CostUSD == nil || *plan.CostUSD != 1.25 {
		t.Fatalf("cost = %v, want 1.25", plan.CostUSD)
	}
	if plan.Tokens == nil || plan.Tokens.Input != 1000 || plan.Tokens.Output != 200 || plan.Tokens.Total != 6250 {
		t.Fatalf("tokens = %+v", plan.Tokens)
	}
	if plan.LastSeenAt == nil || plan.LastSeenAt.UnixMilli() != updatedRecent {
		t.Fatalf("last seen = %v", plan.LastSeenAt)
	}
}

func TestReadClaudeCacheRefreshesAfterTTL(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	path := filepath.Join(home, ".claude.json")
	now := time.Now().Truncate(time.Millisecond)
	write := func(fetched time.Time, percent float64) {
		t.Helper()
		raw := fmt.Appendf(nil, `{"cachedUsageUtilization":{"fetchedAtMs":%d,"utilization":{
			"five_hour":{"utilization":%g},"seven_day":{"utilization":17}
		}}}`, fetched.UnixMilli(), percent)
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	check := func(readAt, asOf time.Time, want float64) {
		t.Helper()
		got := readClaudeCache(home, readAt)
		if got == nil || got.SessionPercent == nil || *got.SessionPercent != want ||
			got.SessionAsOf == nil || !got.SessionAsOf.Equal(asOf) {
			t.Fatalf("Claude plan = %+v, want session %g%% as of %v", got, want, asOf)
		}
	}
	write(now, 12)
	check(now, now, 12)
	newFetch := now.Add(time.Second)
	write(newFetch, 92)
	check(newFetch, now, 12)
	check(now.Add(cacheTTL), newFetch, 92)
}

// opencodeWeeklyReached is OpenCode Go's quota error as its TUI and log print
// it; the footer beside it still carries the last pre-failure reading.
const opencodeWeeklyReached = "OpenCode Go usage limit reached (weekly, resets in 23h 34m). To keep going now, turn on Use balance"

func TestParseOpencodeScreenLimitReached(t *testing.T) {
	cases := []struct {
		name, text string
		kind       string
		resetIn    time.Duration
		resetText  string
	}{
		{"weekly", opencodeWeeklyReached, "weekly", 23*time.Hour + 34*time.Minute, "in 23h 34m"},
		{"monthly days", "GoUsageLimitError: OpenCode Go usage limit reached (monthly, resets in 10d 2h).", "monthly", 242 * time.Hour, "in 10d 2h"},
		{"wrapped and colored", "\x1b[31mOpenCode Go usage limit\n  reached (weekly, resets in\n  23h 34m)\x1b[0m", "weekly", 23*time.Hour + 34*time.Minute, "in 23h 34m"},
		{"rolling window", "usage limit reached (rolling, resets in 42m)", "session", 42 * time.Minute, "in 42m"},
		{"no reset", "usage limit reached (weekly)", "weekly", 0, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseOpencodeScreen(tc.text)
			if len(got) != 1 {
				t.Fatalf("ParseOpencodeScreen(%q) = %+v, want one reached limit", tc.text, got)
			}
			l := got[0]
			if !l.Reached || l.Kind != tc.kind || l.Percent != 100 || l.ResetIn != tc.resetIn || l.ResetText != tc.resetText {
				t.Fatalf("ParseOpencodeScreen(%q) = %+v", tc.text, l)
			}
		})
	}
}

// TestMergeOpencodeLimitReachedOutranksStaleFooter is the user's report: the
// weekly limit was hit while the cached footer still said 70%.
func TestMergeOpencodeLimitReachedOutranksStaleFooter(t *testing.T) {
	cachedAt := time.Date(2026, 12, 18, 23, 37, 0, 0, time.UTC)
	// A cache written before per-window times were tracked.
	cache := &PlanUsage{
		Source: "opencode-screen", LastSeenAt: &cachedAt,
		WeeklyPercent: new(float64(70)), SessionPercent: new(float64(15)), MonthlyPercent: new(float64(34)),
	}
	now := time.Date(2026, 12, 20, 0, 30, 0, 0, time.UTC)
	screen := "1h 15% · 7d 70% · 30d 34%\n" + opencodeWeeklyReached
	merged, changed := MergeOpencodeScreenTracked(cache, ParseOpencodeScreen(screen), now)
	wantReset := now.Add(23*time.Hour + 34*time.Minute)
	if !changed || merged.WeeklyPercent == nil || *merged.WeeklyPercent != 100 ||
		merged.WeeklyResetsAt == nil || !merged.WeeklyResetsAt.Equal(wantReset) ||
		merged.WeeklyResetText != "in 23h 34m" || merged.WeeklyAsOf == nil || !merged.WeeklyAsOf.Equal(now) {
		t.Fatalf("reached weekly = %+v (changed %v), want 100%% resetting %v", merged, changed, wantReset)
	}
	if merged.SessionAsOf == nil || !merged.SessionAsOf.Equal(cachedAt) {
		t.Fatalf("session reading lost its own as-of time: %+v", merged.SessionAsOf)
	}
	if !merged.LastSeenAt.Equal(now) {
		t.Fatalf("last seen = %v, want %v", merged.LastSeenAt, now)
	}

	// The same screen on the next poll is the same observation.
	same, changed := MergeOpencodeScreenTracked(merged, ParseOpencodeScreen(screen), now.Add(time.Minute))
	if changed || !same.WeeklyResetsAt.Equal(wantReset) {
		t.Fatalf("repeat poll changed the plan: %+v", same)
	}
	// Another worker's footer can't pull a blocked window below full.
	other, _ := MergeOpencodeScreenTracked(same, ParseOpencodeScreen("1h 15% · 7d 70% · 30d 34%"), now.Add(2*time.Minute))
	if *other.WeeklyPercent != 100 {
		t.Fatalf("footer overrode a reached limit: weekly %v", *other.WeeklyPercent)
	}
	if active := ActiveOpencodePlan(other, now.Add(time.Hour)); active.ReachedSeen != nil || *active.WeeklyPercent != 100 {
		t.Fatalf("active plan before reset = %+v", active)
	}

	// After the reset the reading no longer stands, a fresh footer replaces
	// it, and the idle screen still showing the old message can't revive it.
	afterReset := wantReset.Add(time.Minute)
	active := ActiveOpencodePlan(other, afterReset)
	if active.WeeklyPercent != nil || active.WeeklyResetsAt != nil || *active.SessionPercent != 15 {
		t.Fatalf("active plan after reset = %+v, want weekly cleared", active)
	}
	fresh, _ := MergeOpencodeScreenTracked(other, ParseOpencodeScreen("1h 2% · 7d 1% · 30d 35%"), afterReset)
	if *fresh.WeeklyPercent != 1 || fresh.WeeklyResetsAt != nil || fresh.WeeklyResetText != "" {
		t.Fatalf("fresh footer after reset = %+v", fresh)
	}
	revived, changed := MergeOpencodeScreenTracked(fresh, ParseOpencodeScreen(opencodeWeeklyReached), afterReset.Add(time.Minute))
	if changed || *revived.WeeklyPercent != 1 {
		t.Fatalf("stale screen line revived the limit: %+v", revived)
	}
}

func TestParseOpencodeLogAndMerge(t *testing.T) {
	log := `timestamp=2026-12-20T00:20:00.000Z level=INFO run=a message="cli starting"
timestamp=2026-12-20T00:26:43.970Z level=ERROR run=b message="Failed to drain Session" cause="AI.Error: OpenCode Go usage limit reached (weekly, resets in 23h 34m). To keep going now"
timestamp=2026-12-20T00:27:16.761Z level=ERROR run=c message="Failed to drain Session" cause="AI.Error: GoUsageLimitError: OpenCode Go usage limit reached (weekly, resets in 23h 33m). To keep going now"
level=ERROR cause="usage limit reached (monthly, resets in 10d)"
`
	limits := ParseOpencodeLog(log)
	observed := time.Date(2026, 12, 20, 0, 27, 16, 761000000, time.UTC)
	if len(limits) != 1 || limits[0].Kind != "weekly" || !limits[0].Reached ||
		limits[0].ObservedAt == nil || !limits[0].ObservedAt.Equal(observed) || limits[0].ResetText != "in 23h 33m" {
		t.Fatalf("ParseOpencodeLog = %+v, want the latest timestamped weekly line", limits)
	}

	cachedAt := time.Date(2026, 12, 18, 23, 37, 0, 0, time.UTC)
	cache := &PlanUsage{Source: "opencode-screen", LastSeenAt: &cachedAt, WeeklyPercent: new(float64(70))}
	now := time.Date(2026, 12, 20, 4, 16, 0, 0, time.UTC)
	merged, changed := MergeOpencodeScreenTracked(cache, limits, now)
	wantReset := observed.Add(23*time.Hour + 33*time.Minute)
	if !changed || *merged.WeeklyPercent != 100 || !merged.WeeklyResetsAt.Equal(wantReset) || !merged.WeeklyAsOf.Equal(observed) {
		t.Fatalf("merged log reading = %+v, want 100%% resetting %v", merged, wantReset)
	}
	if _, changed := MergeOpencodeScreenTracked(merged, limits, now.Add(time.Minute)); changed {
		t.Fatal("re-reading the same log line changed the plan")
	}
	// The screen line for the same message is already placed by the log.
	shadowed, _ := MergeOpencodeScreenTracked(merged, ParseOpencodeScreen("usage limit reached (weekly, resets in 23h 33m)"), now)
	if !shadowed.WeeklyResetsAt.Equal(wantReset) {
		t.Fatalf("screen line moved the logged reset to %v", shadowed.WeeklyResetsAt)
	}
	// A logged limit whose reset already passed says nothing.
	late := wantReset.Add(time.Second)
	if stale, changed := MergeOpencodeScreenTracked(cache, limits, late); changed || *stale.WeeklyPercent != 70 {
		t.Fatalf("expired log line applied: %+v", stale)
	}
	// Nor does it hold back a fresh footer once the window has reset.
	reset := append(slices.Clone(limits), ParseOpencodeScreen("1h 1% · 7d 3% · 30d 35%")...)
	if after, _ := MergeOpencodeScreenTracked(merged, reset, late); *after.WeeklyPercent != 3 || after.WeeklyResetsAt != nil {
		t.Fatalf("fresh footer after reset = %+v", after)
	}
}

func TestReadOpencodeLogLimitsFollowsAppends(t *testing.T) {
	ClearCache()
	dir := t.TempDir()
	path := filepath.Join(dir, "opencode.log")
	write := func(content string, flag int) {
		t.Helper()
		f, err := os.OpenFile(path, flag|os.O_WRONLY|os.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString(content); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	write("timestamp=2026-12-20T00:00:00Z level=INFO message=\"cli starting\"\n", os.O_TRUNC)
	if got := ReadOpencodeLogLimits(dir); len(got) != 0 {
		t.Fatalf("limits before any error = %+v", got)
	}
	// A line still being written is not read until it ends.
	write("timestamp=2026-12-20T00:26:43Z level=ERROR cause=\"OpenCode Go usage limit reached (weekly, resets in 23h 34m)", os.O_APPEND)
	if got := ReadOpencodeLogLimits(dir); len(got) != 0 {
		t.Fatalf("partial line read: %+v", got)
	}
	write(".\"\ntimestamp=2026-12-20T00:30:00Z level=INFO message=\"cli starting\"\n", os.O_APPEND)
	got := ReadOpencodeLogLimits(dir)
	if len(got) != 1 || got[0].Kind != "weekly" || got[0].ResetText != "in 23h 34m" {
		t.Fatalf("limits after append = %+v", got)
	}
	// Later noise keeps the reading; a truncated log is rescanned.
	write("timestamp=2026-12-20T00:31:00Z level=INFO message=\"cli starting\"\n", os.O_APPEND)
	if got := ReadOpencodeLogLimits(dir); len(got) != 1 {
		t.Fatalf("limits after noise = %+v", got)
	}
	write("timestamp=2026-12-21T00:00:00Z level=ERROR cause=\"usage limit reached (monthly, resets in 9d)\"\n", os.O_TRUNC)
	got = ReadOpencodeLogLimits(dir)
	if len(got) != 1 || got[0].Kind != "monthly" {
		t.Fatalf("limits after truncation = %+v", got)
	}
}
