package usage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var (
	opencodeAnsiSeq = regexp.MustCompile(`\x1b(\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)|[@-Z\\-_])`)
	opencodeLimitRe = regexp.MustCompile(`(?i)\b(1|7|30)\s*(h|d)(?:rs?|ours?|ays?)?\s*:?\s*([0-9]+(?:\.[0-9]+)?)\s*%`)
)

// ParseOpencodeScreen finds OpenCode's rolling subscription percentages in a
// worker's screen text. It tolerates terminal escape sequences, spacing
// around labels/numbers and label forms like "1 hr" or "7 days"; a screen
// without a labeled percentage returns nothing.
func ParseOpencodeScreen(text string) []OpencodeLimit {
	cleaned := opencodeAnsiSeq.ReplaceAllString(text, "")
	all := opencodeLimitRe.FindAllStringSubmatch(cleaned, -1)
	out := make([]OpencodeLimit, 0, len(all))
	for _, m := range all {
		p, err := strconv.ParseFloat(m[3], 64)
		if err != nil {
			continue
		}
		var kind string
		switch m[1] + strings.ToLower(m[2]) {
		case "1h":
			kind = "session"
		case "7d":
			kind = "weekly"
		case "30d":
			kind = "monthly"
		default:
			continue
		}
		out = append(out, OpencodeLimit{Kind: kind, Percent: p})
	}
	return out
}

// MergeOpencodeScreen overlays screen-parsed OpenCode percentages onto a plan
// usage, keeping the latest session/weekly/monthly reading and stamping
// last-seen to now when anything actually changed.
func MergeOpencodeScreen(base *PlanUsage, limits []OpencodeLimit, now time.Time) *PlanUsage {
	merged, _ := MergeOpencodeScreenTracked(base, limits, now)
	return merged
}

// MergeOpencodeScreenTracked is MergeOpencodeScreen with whether the plan
// changed.
func MergeOpencodeScreenTracked(base *PlanUsage, limits []OpencodeLimit, now time.Time) (*PlanUsage, bool) {
	usable := false
	for _, lim := range limits {
		if lim.Kind == "weekly" || lim.Kind == "session" || lim.Kind == "monthly" {
			usable = true
			break
		}
	}
	if !usable {
		return clonePlan(base), false
	}
	out := clonePlan(base)
	if out == nil {
		out = &PlanUsage{}
	}
	observerIsNewer := base != nil && base.LastSeenAt != nil && now.Before(*base.LastSeenAt)
	changed := false
	for _, lim := range limits {
		switch lim.Kind {
		case "weekly":
			if observerIsNewer && out.WeeklyPercent != nil {
				continue
			}
			p := lim.Percent
			if out.WeeklyPercent == nil || *out.WeeklyPercent != p {
				out.WeeklyPercent = &p
				changed = true
			}
		case "session":
			if observerIsNewer && out.SessionPercent != nil {
				continue
			}
			p := lim.Percent
			if out.SessionPercent == nil || *out.SessionPercent != p {
				out.SessionPercent = &p
				changed = true
			}
		case "monthly":
			if observerIsNewer && out.MonthlyPercent != nil {
				continue
			}
			p := lim.Percent
			if out.MonthlyPercent == nil || *out.MonthlyPercent != p {
				out.MonthlyPercent = &p
				changed = true
			}
		}
	}
	if changed {
		out.Source = "opencode-screen"
		t := now.UTC()
		out.LastSeenAt = &t
	}
	return out, changed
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

// opencodeStatsTimeout bounds each `opencode stats` run, and
// opencodeStatsCacheTTL keeps an unreadable local database from turning every
// header poll into a subprocess.
const (
	opencodeStatsTimeout  = 15 * time.Second
	opencodeStatsCacheTTL = time.Minute
)

// RunOpencodeStats runs `<bin> stats --days <days> --json` and parses the
// JSON with ParseOpencodeStats. It is the fallback when OpenCode's local
// database can't be read; nil means the CLI reported nothing usable. The
// result (including nil) is cached for opencodeStatsCacheTTL keyed by the
// resolved binary, so callers polling every few seconds don't spawn the CLI
// on every request.
func RunOpencodeStats(ctx context.Context, bin string, now time.Time, days int) *PlanUsage {
	if days <= 0 {
		days = 7
	}
	if bin == "" {
		return nil
	}
	cacheKey := fmt.Sprintf("stats:%s|%d", bin, days)
	usageCacheMu.Lock()
	if entry, ok := opencodeStatsCache[cacheKey]; ok && now.Before(entry.expires) {
		plan := clonePlan(entry.plan)
		usageCacheMu.Unlock()
		return plan
	}
	usageCacheMu.Unlock()

	runCtx, cancel := context.WithTimeout(ctx, opencodeStatsTimeout)
	defer cancel()
	var out bytes.Buffer
	cmd := exec.CommandContext(runCtx, bin, "stats", "--days", strconv.Itoa(days), "--json")
	cmd.Stdout = &out
	var plan *PlanUsage
	if err := cmd.Run(); err == nil {
		plan, _ = ParseOpencodeStats(out.Bytes(), now)
	}
	usageCacheMu.Lock()
	opencodeStatsCache[cacheKey] = cachedPlan{plan: clonePlan(plan), expires: now.Add(opencodeStatsCacheTTL)}
	usageCacheMu.Unlock()
	return plan
}

// ReadOpencodeDB reads OpenCode's local SQLite database for sessions updated
// in the last days days, summing their cost and tokens. OpenCode stores totals
// per session, not per message, so this is a session-level approximation: an
// older session touched inside the window contributes its full lifetime totals.
func ReadOpencodeDB(path string, now time.Time, days int) (*PlanUsage, error) {
	if days <= 0 {
		days = 7
	}
	cacheKey := fmt.Sprintf("%s|%d", path, days)
	usageCacheMu.Lock()
	if entry, ok := opencodeCache[cacheKey]; ok && now.Before(entry.expires) {
		plan := clonePlan(entry.plan)
		usageCacheMu.Unlock()
		return plan, nil
	}
	usageCacheMu.Unlock()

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
	plan := &PlanUsage{
		Source:     "opencode-db",
		LastSeenAt: &seen,
		WindowDays: days,
		CostUSD:    &cost,
		Tokens:     &tok,
	}
	usageCacheMu.Lock()
	opencodeCache[cacheKey] = cachedPlan{plan: clonePlan(plan), expires: now.Add(cacheTTL)}
	usageCacheMu.Unlock()
	return plan, nil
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
