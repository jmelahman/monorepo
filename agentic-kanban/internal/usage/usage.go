// Package usage reads local plan-usage signals for the harnesses kanban runs.
// It never makes network calls: Claude Code's cached utilization slide or a
// worker screen's limit line, and OpenCode's local SQLite history (or the JSON
// from `opencode stats --json`) are all it looks at.
package usage

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Tokens breaks down OpenCode's token usage over a rolling window.
type Tokens struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	Reasoning  int64 `json:"reasoning"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
	Total      int64 `json:"total"`
}

// PlanUsage is what the server can read locally about a harness's plan.
// Numeric fields are pointers so zero (a $0.00 OpenCode window, 0%) is
// distinguishable from "not exposed".
type PlanUsage struct {
	Source           string     `json:"source"`
	LastSeenAt       *time.Time `json:"last_seen_at,omitempty"`
	WeeklyPercent    *float64   `json:"weekly_percent,omitempty"`
	WeeklyResetsAt   *time.Time `json:"weekly_resets_at,omitempty"`
	WeeklyResetText  string     `json:"weekly_reset_text,omitempty"`
	SessionPercent   *float64   `json:"session_percent,omitempty"`
	SessionResetsAt  *time.Time `json:"session_resets_at,omitempty"`
	SessionResetText string     `json:"session_reset_text,omitempty"`
	// OpenCode's rolling window.
	WindowDays int      `json:"window_days,omitempty"`
	CostUSD    *float64 `json:"cost_usd,omitempty"`
	Tokens     *Tokens  `json:"tokens,omitempty"`
}

// ClaudeLimit is one limit line parsed from a Claude worker's screen.
type ClaudeLimit struct {
	Kind      string // "weekly" or "session"
	Percent   float64
	ResetsAt  *time.Time
	ResetText string
}

type claudeCacheFile struct {
	CachedUsageUtilization *claudeUtilization `json:"cachedUsageUtilization"`
}

type claudeUtilization struct {
	FetchedAtMs int64         `json:"fetchedAtMs"`
	Utilization claudeWindows `json:"utilization"`
}

type claudeWindows struct {
	FiveHour *claudeWindow `json:"five_hour"`
	SevenDay *claudeWindow `json:"seven_day"`
	Limits   []claudeLimit `json:"limits"`
}

type claudeWindow struct {
	Utilization        *float64 `json:"utilization"`
	UtilizationPrecise *float64 `json:"utilization_precise"`
	ResetsAt           string   `json:"resets_at"`
}

type claudeLimit struct {
	Kind           string   `json:"kind"`
	Percent        *float64 `json:"percent"`
	PercentPrecise *float64 `json:"percent_precise"`
	ResetsAt       string   `json:"resets_at"`
}

func pct(a, b *float64) *float64 {
	if b != nil {
		v := *b
		return &v
	}
	if a != nil {
		v := *a
		return &v
	}
	return nil
}

func parseRFC3339(s string) *time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil
	}
	t = t.UTC()
	return &t
}

// ReadClaudeCache reads Claude Code's cached rate-limit utilization from the
// newest of the candidate .claude.json files. Returns nil when none has a
// cached utilization block.
func ReadClaudeCache(home string) *PlanUsage {
	configDir := os.Getenv("CLAUDE_CONFIG_DIR")
	var candidates []string
	if configDir != "" {
		candidates = append(candidates, filepath.Join(configDir, ".claude.json"))
	}
	if home != "" {
		candidates = append(candidates,
			filepath.Join(home, ".claude.json"),
			filepath.Join(home, ".claude", ".claude.json"),
		)
	}
	var best *PlanUsage
	var bestMs int64
	seen := map[string]bool{}
	for _, path := range candidates {
		if seen[path] {
			continue
		}
		seen[path] = true
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		p, fetched := ParseClaudeCache(raw)
		if p == nil {
			continue
		}
		if best == nil || fetched > bestMs {
			best = p
			bestMs = fetched
		}
	}
	return best
}

// ParseClaudeCache parses one Claude Code .claude.json document, returning
// the plan usage and the fetchedAtMs timestamp (0 if absent).
func ParseClaudeCache(raw []byte) (*PlanUsage, int64) {
	var doc claudeCacheFile
	if err := json.Unmarshal(raw, &doc); err != nil || doc.CachedUsageUtilization == nil {
		return nil, 0
	}
	cu := doc.CachedUsageUtilization
	u := cu.Utilization
	out := &PlanUsage{Source: "claude-cache"}
	fetched := cu.FetchedAtMs
	if fetched > 0 {
		t := time.UnixMilli(fetched).UTC()
		out.LastSeenAt = &t
	}
	for _, lim := range u.Limits {
		p := pct(lim.Percent, lim.PercentPrecise)
		reset := parseRFC3339(lim.ResetsAt)
		switch strings.ToLower(strings.TrimSpace(lim.Kind)) {
		case "session", "five_hour", "5h":
			out.SessionPercent = p
			out.SessionResetsAt = reset
		case "weekly_all", "weekly", "seven_day", "7d":
			out.WeeklyPercent = p
			out.WeeklyResetsAt = reset
		}
	}
	if out.SessionPercent == nil && u.FiveHour != nil {
		out.SessionPercent = pct(u.FiveHour.Utilization, u.FiveHour.UtilizationPrecise)
		out.SessionResetsAt = parseRFC3339(u.FiveHour.ResetsAt)
	}
	if out.WeeklyPercent == nil && u.SevenDay != nil {
		out.WeeklyPercent = pct(u.SevenDay.Utilization, u.SevenDay.UtilizationPrecise)
		out.WeeklyResetsAt = parseRFC3339(u.SevenDay.ResetsAt)
	}
	if out.WeeklyPercent == nil && out.SessionPercent == nil {
		return nil, 0
	}
	return out, fetched
}

var claudeLimitLine = regexp.MustCompile(
	`(?i)you(?:'|’)?ve\s+used\s+([0-9]+(?:\.[0-9]+)?)%\s+of\s+your\s+(?:(weekly|session|5-hour|five-hour|5-hour)\s+)?limit(?:\s*[·•\-]\s*resets?\s+([^\n]+))?`,
)

// ParseClaudeScreen finds Claude Code's "You've used N% of your weekly limit ·
// resets ..." lines in a worker's plain-text screen. It returns every match, in
// order. now is only used to resolve relative reset times.
func ParseClaudeScreen(text string, now time.Time) []ClaudeLimit {
	type found struct {
		line  ClaudeLimit
		index int
	}
	all := claudeLimitLine.FindAllStringSubmatchIndex(text, -1)
	matches := make([]found, 0, len(all))
	for _, m := range all {
		p, _ := strconv.ParseFloat(text[m[2]:m[3]], 64)
		kindRaw := ""
		if m[4] >= 0 {
			kindRaw = strings.ToLower(text[m[4]:m[5]])
		}
		kind := "weekly"
		switch kindRaw {
		case "session", "5-hour", "five-hour":
			kind = "session"
		}
		resetText := ""
		if m[6] >= 0 {
			resetText = strings.TrimSpace(text[m[6]:m[7]])
			// The line may run into adjacent TUI text; keep it to the first
			// sentence-ish chunk.
			if i := strings.IndexAny(resetText, "\r\n"); i >= 0 {
				resetText = strings.TrimSpace(resetText[:i])
			}
			resetText = strings.TrimRight(resetText, " ·•|")
		}
		lim := ClaudeLimit{Kind: kind, Percent: p, ResetText: resetText}
		if resetText != "" {
			lim.ResetsAt = parseResetText(resetText, now)
		}
		matches = append(matches, found{line: lim, index: m[0]})
	}
	out := make([]ClaudeLimit, 0, len(matches))
	for _, m := range matches {
		out = append(out, m.line)
	}
	return out
}

// MergeClaudeScreen overlays screen-parsed limit lines onto a plan usage,
// keeping the latest weekly/session line and stamping last-seen to now.
func MergeClaudeScreen(base *PlanUsage, limits []ClaudeLimit, now time.Time) *PlanUsage {
	if len(limits) == 0 {
		return base
	}
	if base == nil {
		base = &PlanUsage{}
	}
	for _, lim := range limits {
		switch lim.Kind {
		case "weekly":
			p := lim.Percent
			base.WeeklyPercent = &p
			base.WeeklyResetsAt = lim.ResetsAt
			base.WeeklyResetText = lim.ResetText
		case "session":
			p := lim.Percent
			base.SessionPercent = &p
			base.SessionResetsAt = lim.ResetsAt
			base.SessionResetText = lim.ResetText
		}
	}
	base.Source = "claude-screen"
	t := now.UTC()
	base.LastSeenAt = &t
	return base
}

var (
	inDurationRe    = regexp.MustCompile(`(?i)\bin\s+((?:\d+\s*[dhms]\s*)+)`)
	durationPart    = regexp.MustCompile(`(?i)(\d+)\s*([dhms])`)
	dateTimeLayouts = []string{
		"Jan 2, 3pm",
		"Jan 2, 3:04pm",
		"Jan 2 3pm",
		"Jan 2 3:04pm",
		"Jan 2 at 3pm",
		"Jan 2 at 3:04pm",
		"Jan 2, 3pm MST",
		"Jan 2, 3:04pm MST",
		"Jan 2 3pm MST",
		"Jan 2 3:04pm MST",
		"Jan 2 at 3pm MST",
		"Jan 2 at 3:04pm MST",
	}
)

// parseResetText handles the reset fragments Claude prints, such as
// "Dec 18, 12pm", "Dec 18 at 12pm CT", or "in 2h 5m". Unrecognized fragments
// return nil; the raw text is still kept for display.
func parseResetText(text string, now time.Time) *time.Time {
	s := strings.TrimSpace(text)
	if s == "" {
		return nil
	}
	if m := inDurationRe.FindStringSubmatch(s); m != nil {
		var d time.Duration
		for _, part := range durationPart.FindAllStringSubmatch(m[1], -1) {
			n, _ := strconv.Atoi(part[1])
			switch strings.ToLower(part[2]) {
			case "d":
				d += time.Duration(n) * 24 * time.Hour
			case "h":
				d += time.Duration(n) * time.Hour
			case "m":
				d += time.Duration(n) * time.Minute
			case "s":
				d += time.Duration(n) * time.Second
			}
		}
		if d > 0 {
			t := now.Add(d)
			return &t
		}
	}
	// Drop trailing timezone words like "CT" or "UTC" only after trying the
	// layouts that accept an explicit zone; Claude often prints local time
	// with an abbreviation Go can't map reliably.
	cleaned := strings.TrimSpace(s)
	cleaned = strings.TrimRight(cleaned, ".·•|")
	cleaned = strings.ReplaceAll(cleaned, " at ", " ")
	// Normalize "12 p.m."/"12pm" punctuation.
	cleaned = strings.ReplaceAll(cleaned, "p.m.", "pm")
	cleaned = strings.ReplaceAll(cleaned, "a.m.", "am")
	cleaned = strings.ReplaceAll(cleaned, "P.M.", "pm")
	cleaned = strings.ReplaceAll(cleaned, "A.M.", "am")
	fields := strings.Fields(cleaned)
	if len(fields) > 0 {
		last := fields[len(fields)-1]
		if len(last) == 2 || len(last) == 3 || len(last) == 4 {
			if _, err := time.Parse("MST", last); err == nil && !strings.ContainsAny(last, "0123456789") {
				cleaned = strings.Join(fields[:len(fields)-1], " ")
			}
		}
	}
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	for _, layout := range dateTimeLayouts {
		if t, err := time.ParseInLocation(layout, cleaned, loc); err == nil {
			// Claude prints month/day without a year. If that date is far in
			// the past, it means next year.
			cand := time.Date(now.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, loc)
			if cand.Before(now.Add(-24 * time.Hour)) {
				cand = cand.AddDate(1, 0, 0)
			}
			u := cand.UTC()
			return &u
		}
	}
	return nil
}

// claudeScreenCache is the on-disk last-seen value for the screen fallback.
func WriteClaudeScreenCache(path string, plan *PlanUsage) error {
	if plan == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func ReadClaudeScreenCache(path string) *PlanUsage {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var p PlanUsage
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil
	}
	if p.WeeklyPercent == nil && p.SessionPercent == nil {
		return nil
	}
	if p.Source == "" {
		p.Source = "claude-screen"
	}
	return &p
}

// OpencodeStats is the subset of `opencode stats --json` we read.
type OpencodeStats struct {
	Range struct {
		From int64 `json:"from"`
		To   int64 `json:"to"`
	} `json:"range"`
	Sessions int `json:"sessions"`
	Tokens   struct {
		Input     int64 `json:"input"`
		Output    int64 `json:"output"`
		Reasoning int64 `json:"reasoning"`
		Cache     struct {
			Read  int64 `json:"read"`
			Write int64 `json:"write"`
		} `json:"cache"`
	} `json:"tokens"`
	Cost float64 `json:"cost"`
}

// ParseOpencodeStats parses the JSON printed by `opencode stats --days 7
// --json`.
func ParseOpencodeStats(raw []byte, now time.Time) (*PlanUsage, error) {
	var st OpencodeStats
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, fmt.Errorf("parse opencode stats: %w", err)
	}
	if st.Range.From == 0 && st.Range.To == 0 && st.Sessions == 0 && st.Cost == 0 &&
		st.Tokens.Input == 0 && st.Tokens.Output == 0 {
		return nil, errors.New("parse opencode stats: empty stats")
	}
	t := now.UTC()
	if st.Range.To > 0 {
		t = time.UnixMilli(st.Range.To).UTC()
	}
	cost := st.Cost
	tokens := &Tokens{
		Input:      st.Tokens.Input,
		Output:     st.Tokens.Output,
		Reasoning:  st.Tokens.Reasoning,
		CacheRead:  st.Tokens.Cache.Read,
		CacheWrite: st.Tokens.Cache.Write,
	}
	tokens.Total = tokens.Input + tokens.Output + tokens.Reasoning + tokens.CacheRead + tokens.CacheWrite
	days := 7
	if st.Range.From > 0 && st.Range.To > st.Range.From {
		d := int((time.Duration(st.Range.To-st.Range.From)*time.Millisecond).Hours()/24 + 0.5)
		if d > 0 {
			days = d
		}
	}
	return &PlanUsage{
		Source:     "opencode-stats",
		LastSeenAt: &t,
		WindowDays: days,
		CostUSD:    &cost,
		Tokens:     tokens,
	}, nil
}

// ReadOpencodeDB reads OpenCode's local SQLite database for sessions updated
// in the last days days, summing their cost and tokens.
func ReadOpencodeDB(path string, now time.Time, days int) (*PlanUsage, error) {
	if days <= 0 {
		days = 7
	}
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	dsn := fmt.Sprintf("file:%s?mode=ro&_pragma=busy_timeout(2000)", filepath.ToSlash(path))
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	cutoff := now.Add(-time.Duration(days) * 24 * time.Hour).UnixMilli()
	row := db.QueryRow(`
		SELECT COALESCE(SUM(cost), 0),
		       COALESCE(SUM(tokens_input), 0),
		       COALESCE(SUM(tokens_output), 0),
		       COALESCE(SUM(tokens_reasoning), 0),
		       COALESCE(SUM(tokens_cache_read), 0),
		       COALESCE(SUM(tokens_cache_write), 0),
		       COALESCE(MAX(time_updated), 0)
		FROM session_v2
		WHERE time_updated >= ?`, cutoff)
	var cost float64
	var tok Tokens
	var updated int64
	if err := row.Scan(&cost, &tok.Input, &tok.Output, &tok.Reasoning, &tok.CacheRead, &tok.CacheWrite, &updated); err != nil {
		return nil, fmt.Errorf("query opencode db: %w", err)
	}
	tok.Total = tok.Input + tok.Output + tok.Reasoning + tok.CacheRead + tok.CacheWrite
	seen := now.UTC()
	if updated > 0 {
		seen = time.UnixMilli(updated).UTC()
	}
	return &PlanUsage{
		Source:     "opencode-db",
		LastSeenAt: &seen,
		WindowDays: days,
		CostUSD:    &cost,
		Tokens:     &tok,
	}, nil
}

// OpencodeDBPath returns OpenCode's local SQLite database path for home,
// honoring XDG_DATA_HOME.
func OpencodeDBPath(home string) string {
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		if home == "" {
			home, _ = os.UserHomeDir()
		}
		dataHome = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(dataHome, "opencode", "opencode.db")
}
