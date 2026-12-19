// Package usage reads local plan-usage signals for the harnesses kanban runs.
// It never makes network calls: Claude Code's cached utilization slide or a
// worker screen's limit line, OpenCode's local SQLite history (or the JSON
// from `opencode stats --json` when that database can't be read), and the
// token counts Antigravity records per conversation, and the rate_limits
// snapshots Codex writes into its rollout files are all it looks at.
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
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// cacheTTL keeps repeated header polls from re-reading the same local files
// and SQLite database every few seconds.
const cacheTTL = 5 * time.Second

type cachedPlan struct {
	plan    *PlanUsage
	expires time.Time
}

var (
	usageCacheMu       sync.Mutex
	claudeCacheMemo    = map[string]cachedPlan{}
	opencodeCache      = map[string]cachedPlan{}
	agyCache           = map[string]cachedPlan{}
	opencodeStatsCache = map[string]cachedPlan{}
	codexCache         = map[string]cachedPlan{}
)

// ClearCache drops the short-lived cache of local usage reads. Tests that
// rewrite a fixture at the same path use it to observe the change immediately.
func ClearCache() {
	usageCacheMu.Lock()
	defer usageCacheMu.Unlock()
	clear(claudeCacheMemo)
	clear(opencodeCache)
	clear(agyCache)
	clear(opencodeStatsCache)
	clear(codexCache)
}

// cacheNil remembers that cacheKey currently has no plan, so a poll-heavy
// caller doesn't rescan for one between TTLs.
func cacheNil(cache map[string]cachedPlan, cacheKey string, now time.Time) {
	usageCacheMu.Lock()
	cache[cacheKey] = cachedPlan{plan: nil, expires: now.Add(cacheTTL)}
	usageCacheMu.Unlock()
}

func copyTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := *t
	return &v
}

func copyFloatPtr(v *float64) *float64 {
	if v == nil {
		return nil
	}
	f := *v
	return &f
}

func clonePlan(p *PlanUsage) *PlanUsage {
	if p == nil {
		return nil
	}
	out := *p
	out.LastSeenAt = copyTimePtr(p.LastSeenAt)
	out.WeeklyPercent = copyFloatPtr(p.WeeklyPercent)
	out.WeeklyResetsAt = copyTimePtr(p.WeeklyResetsAt)
	out.WeeklyAsOf = copyTimePtr(p.WeeklyAsOf)
	out.SessionPercent = copyFloatPtr(p.SessionPercent)
	out.SessionResetsAt = copyTimePtr(p.SessionResetsAt)
	out.SessionAsOf = copyTimePtr(p.SessionAsOf)
	out.MonthlyPercent = copyFloatPtr(p.MonthlyPercent)
	out.CostUSD = copyFloatPtr(p.CostUSD)
	if p.Tokens != nil {
		t := *p.Tokens
		out.Tokens = &t
	}
	return &out
}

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
	WeeklyAsOf       *time.Time `json:"weekly_as_of,omitempty"`
	SessionPercent   *float64   `json:"session_percent,omitempty"`
	SessionResetsAt  *time.Time `json:"session_resets_at,omitempty"`
	SessionResetText string     `json:"session_reset_text,omitempty"`
	SessionAsOf      *time.Time `json:"session_as_of,omitempty"`
	MonthlyPercent   *float64   `json:"monthly_percent,omitempty"`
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
// cached utilization block. The memo's TTL controls disk reads, not the
// freshness of its contents, which is given by Claude's fetchedAtMs.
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
	var unique []string
	seen := map[string]bool{}
	for _, path := range candidates {
		if !seen[path] {
			seen[path] = true
			unique = append(unique, path)
		}
	}
	cacheKey := strings.Join(unique, "\x00")
	now := time.Now()
	usageCacheMu.Lock()
	if entry, ok := claudeCacheMemo[cacheKey]; ok && now.Before(entry.expires) {
		plan := clonePlan(entry.plan)
		usageCacheMu.Unlock()
		return plan
	}
	usageCacheMu.Unlock()

	var best *PlanUsage
	var bestMs int64
	for _, path := range unique {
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
	usageCacheMu.Lock()
	if best != nil {
		claudeCacheMemo[cacheKey] = cachedPlan{plan: clonePlan(best), expires: now.Add(cacheTTL)}
	}
	usageCacheMu.Unlock()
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
	out.initClaudeAsOf()
	return out, fetched
}

// initClaudeAsOf fills timestamps from a snapshot with only a plan-level
// timestamp (Claude's JSON, or an older Kanban screen cache).
func (p *PlanUsage) initClaudeAsOf() {
	if p.WeeklyAsOf != nil || p.SessionAsOf != nil {
		return
	}
	if p.WeeklyPercent != nil && p.WeeklyAsOf == nil {
		p.WeeklyAsOf = copyTimePtr(p.LastSeenAt)
	}
	if p.SessionPercent != nil && p.SessionAsOf == nil {
		p.SessionAsOf = copyTimePtr(p.LastSeenAt)
	}
}

// MergeClaudePlans overlays newer screen readings onto stale JSON readings,
// without replacing a limit with one from an older reset window.
func MergeClaudePlans(cache, screen *PlanUsage) *PlanUsage {
	if cache == nil {
		return screen
	}
	if screen == nil {
		return cache
	}
	out := *cache
	weekly := preferClaudeScreen(cache.WeeklyPercent, cache.WeeklyAsOf, cache.WeeklyResetsAt,
		screen.WeeklyPercent, screen.WeeklyAsOf, screen.WeeklyResetsAt)
	session := preferClaudeScreen(cache.SessionPercent, cache.SessionAsOf, cache.SessionResetsAt,
		screen.SessionPercent, screen.SessionAsOf, screen.SessionResetsAt)
	if !weekly && !session {
		return cache
	}
	if weekly {
		out.WeeklyPercent, out.WeeklyAsOf = screen.WeeklyPercent, screen.WeeklyAsOf
		out.WeeklyResetsAt, out.WeeklyResetText = screen.WeeklyResetsAt, screen.WeeklyResetText
	}
	if session {
		out.SessionPercent, out.SessionAsOf = screen.SessionPercent, screen.SessionAsOf
		out.SessionResetsAt, out.SessionResetText = screen.SessionResetsAt, screen.SessionResetText
	}
	out.Source = "claude-screen"
	if (!weekly && out.WeeklyPercent != nil) || (!session && out.SessionPercent != nil) {
		out.Source = "claude-mixed"
	}
	out.LastSeenAt = out.WeeklyAsOf
	if out.LastSeenAt == nil || (out.SessionAsOf != nil && out.SessionAsOf.After(*out.LastSeenAt)) {
		out.LastSeenAt = out.SessionAsOf
	}
	return &out
}

func preferClaudeScreen(cachePercent *float64, cacheAsOf, cacheReset *time.Time, screenPercent *float64, screenAsOf, screenReset *time.Time) bool {
	if screenPercent == nil {
		return false
	}
	if cachePercent == nil {
		return true
	}
	return screenAsOf != nil && (cacheAsOf == nil || screenAsOf.After(*cacheAsOf)) &&
		(cacheReset == nil || screenReset == nil || !screenReset.Before(*cacheReset))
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
// keeping the latest weekly/session line and stamping last-seen to now when
// anything actually changed. Missing reset fields in a parsed line leave the
// existing values alone, and a line for an older reset window never replaces a
// newer one.
func MergeClaudeScreen(base *PlanUsage, limits []ClaudeLimit, now time.Time) *PlanUsage {
	merged, _ := MergeClaudeScreenTracked(base, limits, now)
	return merged
}

// MergeClaudeScreenTracked is MergeClaudeScreen with whether the plan changed.
func MergeClaudeScreenTracked(base *PlanUsage, limits []ClaudeLimit, now time.Time) (*PlanUsage, bool) {
	if len(limits) == 0 {
		return clonePlan(base), false
	}
	out := clonePlan(base)
	if out == nil {
		out = &PlanUsage{}
	}
	out.initClaudeAsOf()
	changed := false
	for _, lim := range limits {
		switch lim.Kind {
		case "weekly":
			changed = updateClaudeScreenLimit(lim, now, &out.WeeklyPercent, &out.WeeklyAsOf, &out.WeeklyResetsAt, &out.WeeklyResetText) || changed
		case "session":
			changed = updateClaudeScreenLimit(lim, now, &out.SessionPercent, &out.SessionAsOf, &out.SessionResetsAt, &out.SessionResetText) || changed
		}
	}
	if changed {
		out.Source = "claude-screen"
		if out.LastSeenAt == nil || now.After(*out.LastSeenAt) {
			t := now.UTC()
			out.LastSeenAt = &t
		}
	}
	return out, changed
}

func updateClaudeScreenLimit(lim ClaudeLimit, now time.Time, percent **float64, asOf, resetAt **time.Time, resetText *string) bool {
	if (*asOf != nil && now.Before(**asOf)) ||
		(*resetAt != nil && lim.ResetsAt != nil && lim.ResetsAt.Before(**resetAt)) {
		return false
	}
	percentChanged := *percent == nil || **percent != lim.Percent
	textChanged := lim.ResetText != "" && *resetText != lim.ResetText
	resetChanged := lim.ResetsAt != nil && (*resetAt == nil || !lim.ResetsAt.Equal(**resetAt))
	// A static countdown line resolves to a later absolute reset on each
	// poll. That does not make the unchanged line a new observation.
	if !percentChanged && !textChanged && *resetAt != nil && inDurationRe.MatchString(lim.ResetText) {
		return false
	}
	if !percentChanged && !textChanged && !resetChanged {
		return false
	}
	p, t := lim.Percent, now.UTC()
	*percent, *asOf = &p, &t
	if lim.ResetText != "" {
		*resetText = lim.ResetText
	}
	if lim.ResetsAt != nil {
		*resetAt = copyTimePtr(lim.ResetsAt)
	}
	return true
}

var (
	inDurationRe = regexp.MustCompile(`(?i)\bin\s+((?:\d+\s*[dhms]\s*)+)`)
	durationPart = regexp.MustCompile(`(?i)(\d+)\s*([dhms])`)
	offsetZoneRe = regexp.MustCompile(`^(?:(?:UTC|GMT))?([+-])(\d{1,2})(?::?(\d{2}))?$`)
)

var usZoneLocations = map[string]string{
	"CT":   "America/Chicago",
	"CST":  "America/Chicago",
	"CDT":  "America/Chicago",
	"ET":   "America/New_York",
	"EST":  "America/New_York",
	"EDT":  "America/New_York",
	"MT":   "America/Denver",
	"MST":  "America/Denver",
	"MDT":  "America/Denver",
	"PT":   "America/Los_Angeles",
	"PST":  "America/Los_Angeles",
	"PDT":  "America/Los_Angeles",
	"AKT":  "America/Anchorage",
	"AKST": "America/Anchorage",
	"AKDT": "America/Anchorage",
	"HST":  "Pacific/Honolulu",
}

var usZoneFallbackOffsets = map[string]int{
	"CT": -6 * 3600, "CST": -6 * 3600, "CDT": -5 * 3600,
	"ET": -5 * 3600, "EST": -5 * 3600, "EDT": -4 * 3600,
	"MT": -7 * 3600, "MST": -7 * 3600, "MDT": -6 * 3600,
	"PT": -8 * 3600, "PST": -8 * 3600, "PDT": -7 * 3600,
	"AKT": -9 * 3600, "AKST": -9 * 3600, "AKDT": -8 * 3600,
	"HST": -10 * 3600,
}

var dateTimeLayouts = []string{
	"Jan 2, 3pm",
	"Jan 2, 3:04pm",
	"Jan 2 3pm",
	"Jan 2 3:04pm",
	"Jan 2 at 3pm",
	"Jan 2 at 3:04pm",
}

func resolveZoneToken(token string) (*time.Location, bool) {
	up := strings.ToUpper(strings.TrimSpace(token))
	if up == "" || up == "AM" || up == "PM" || up == "A.M." || up == "P.M." {
		return nil, false
	}
	if up == "Z" || up == "UTC" || up == "GMT" {
		return time.UTC, true
	}
	if loc, ok := resolveOffsetToken(up); ok {
		return loc, true
	}
	if name, ok := usZoneLocations[up]; ok {
		if loc, err := time.LoadLocation(name); err == nil {
			return loc, true
		}
		if off, ok := usZoneFallbackOffsets[up]; ok {
			return time.FixedZone(up, off), true
		}
	}
	// Other IANA abbreviations Go knows (CET, JST, ...).
	for _, r := range up {
		if r < 'A' || r > 'Z' {
			return nil, false
		}
	}
	if len(up) >= 2 && len(up) <= 4 {
		if loc, err := time.LoadLocation(up); err == nil {
			return loc, true
		}
	}
	return nil, false
}

func resolveOffsetToken(token string) (*time.Location, bool) {
	m := offsetZoneRe.FindStringSubmatch(token)
	if m == nil {
		return nil, false
	}
	hours, _ := strconv.Atoi(m[2])
	mins := 0
	if m[3] != "" {
		mins, _ = strconv.Atoi(m[3])
	}
	if hours > 14 || mins > 59 {
		return nil, false
	}
	secs := hours*3600 + mins*60
	if m[1] == "-" {
		secs = -secs
	}
	return time.FixedZone(token, secs), true
}

// parseResetText handles the reset fragments Claude prints, such as
// "Dec 18, 12pm", "Dec 18 at 12pm CT", or "in 2h 5m", preserving the parsed
// timezone offset. Unrecognized fragments return nil; the raw text is still
// kept for display.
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
	cleaned := strings.TrimSpace(s)
	cleaned = strings.TrimRight(cleaned, ".·•|")
	// Normalize "12 p.m."/"12pm" punctuation.
	cleaned = strings.ReplaceAll(cleaned, "p.m.", "pm")
	cleaned = strings.ReplaceAll(cleaned, "a.m.", "am")
	cleaned = strings.ReplaceAll(cleaned, "P.M.", "pm")
	cleaned = strings.ReplaceAll(cleaned, "A.M.", "am")
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	fields := strings.Fields(cleaned)
	if len(fields) > 1 {
		if zoneLoc, ok := resolveZoneToken(fields[len(fields)-1]); ok {
			loc = zoneLoc
			cleaned = strings.Join(fields[:len(fields)-1], " ")
		}
	}
	cleaned = strings.ReplaceAll(cleaned, " at ", " ")
	for _, layout := range dateTimeLayouts {
		if t, err := time.ParseInLocation(layout, cleaned, loc); err == nil {
			// Claude prints month/day without a year. If that date is far in
			// the past, it means next year.
			cand := time.Date(now.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, loc)
			if cand.Before(now.Add(-24 * time.Hour)) {
				cand = cand.AddDate(1, 0, 0)
			}
			return &cand
		}
	}
	return nil
}

// claudeScreenCache is the on-disk last-seen value for the screen fallback.
func WriteClaudeScreenCache(path string, plan *PlanUsage) error {
	return writeScreenCache(path, plan)
}

func ReadClaudeScreenCache(path string) *PlanUsage {
	plan := readScreenCache(path, "claude-screen")
	if plan != nil {
		plan.initClaudeAsOf()
	}
	return plan
}

// WriteOpencodeScreenCache writes the last-seen OpenCode screen percentages.
func WriteOpencodeScreenCache(path string, plan *PlanUsage) error {
	return writeScreenCache(path, plan)
}

// ReadOpencodeScreenCache reads the persisted OpenCode screen percentages.
func ReadOpencodeScreenCache(path string) *PlanUsage {
	return readScreenCache(path, "opencode-screen")
}

func writeScreenCache(path string, plan *PlanUsage) error {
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

func readScreenCache(path, defaultSource string) *PlanUsage {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var p PlanUsage
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil
	}
	if p.WeeklyPercent == nil && p.SessionPercent == nil && p.MonthlyPercent == nil {
		return nil
	}
	if p.Source == "" {
		p.Source = defaultSource
	}
	return &p
}

// OpencodeLimit is one subscription-window percentage parsed from an OpenCode
// TUI footer: "1h N% · 7d M% · 30d K%".
type OpencodeLimit struct {
	Kind    string // "session" (1h), "weekly" (7d), or "monthly" (30d)
	Percent float64
}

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
