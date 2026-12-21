package usage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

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
	return readClaudeCache(home, time.Now())
}

func readClaudeCache(home string, now time.Time) *PlanUsage {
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
	out.initWindows()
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
	out.initWindows()
	changed := false
	for _, lim := range limits {
		if lim.Kind != "weekly" && lim.Kind != "session" {
			continue
		}
		next := Window{Percent: &lim.Percent, AsOf: new(now.UTC()), ResetsAt: lim.ResetsAt, ResetText: lim.ResetText, Source: "claude-screen"}
		changed = out.observe(lim.Kind, next) || changed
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

// timeOnlyLayouts are clock times without a date, used by Codex's "try again
// at 3:32 PM" banner. They resolve to the next occurrence in the local zone.
var timeOnlyLayouts = []string{
	"3pm",
	"3:04pm",
}

var clockAmPmSuffix = regexp.MustCompile(`(?i)\s*([ap])\.?m\.?$`)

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
	t, _ := parseResetTextKind(text, now)
	return t
}

// parseResetTextKind also reports whether text was a bare clock time, which
// callers that know the window length can use to reject tomorrow's rolled
// occurrence of an old banner.
func parseResetTextKind(text string, now time.Time) (*time.Time, bool) {
	s := strings.TrimSpace(text)
	if s == "" {
		return nil, false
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
			return &t, false
		}
	}
	cleaned := strings.TrimSpace(s)
	// Normalize "12 p.m."/"12pm" punctuation before trimming the final dot.
	cleaned = strings.ReplaceAll(cleaned, "p.m.", "pm")
	cleaned = strings.ReplaceAll(cleaned, "a.m.", "am")
	cleaned = strings.ReplaceAll(cleaned, "P.M.", "pm")
	cleaned = strings.ReplaceAll(cleaned, "A.M.", "am")
	cleaned = strings.TrimRight(cleaned, ".·•|")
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
	cleaned = clockAmPmSuffix.ReplaceAllStringFunc(cleaned, func(s string) string {
		return strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(s, ".", ""), " ", ""))
	})
	for _, layout := range dateTimeLayouts {
		if t, err := time.ParseInLocation(layout, cleaned, loc); err == nil {
			// Claude prints month/day without a year. If that date is far in
			// the past, it means next year.
			cand := time.Date(now.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, loc)
			if cand.Before(now.Add(-24 * time.Hour)) {
				cand = cand.AddDate(1, 0, 0)
			}
			return &cand, false
		}
	}
	for _, layout := range timeOnlyLayouts {
		if t, err := time.ParseInLocation(layout, cleaned, loc); err == nil {
			cand := time.Date(now.Year(), now.Month(), now.Day(), t.Hour(), t.Minute(), 0, 0, loc)
			// A clock time that has already passed means the next occurrence.
			// Keep a time within the last minute as today (minute rounding).
			if cand.Before(now.Add(-time.Minute)) {
				cand = cand.AddDate(0, 0, 1)
			}
			return &cand, true
		}
	}
	return nil, false
}
