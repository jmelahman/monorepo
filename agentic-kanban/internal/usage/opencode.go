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
	"slices"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var (
	opencodeAnsiSeq = regexp.MustCompile(`\x1b(\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)|[@-Z\\-_])`)
	opencodeLimitRe = regexp.MustCompile(`(?i)\b(1|7|30)\s*(h|d)(?:rs?|ours?|ays?)?\s*:?\s*([0-9]+(?:\.[0-9]+)?)\s*%`)
	// opencodeReachedRe matches OpenCode Go's quota error: "OpenCode Go usage
	// limit reached (weekly, resets in 23h 34m)". The TUI may wrap it, so
	// whitespace includes newlines.
	opencodeReachedRe = regexp.MustCompile(`(?i)usage\s+limit\s+reached\s*\(\s*([a-z0-9][a-z0-9 -]*?)\s*(?:,\s*resets?\s+(in\s+(?:\d+\s*[dhms]\s*)+))?\)`)
	opencodeLogTimeRe = regexp.MustCompile(`\btimestamp=(\S+)`)
)

// ParseOpencodeScreen finds OpenCode's subscription readings in a worker's
// screen text: the rolling "1h N% · 7d M% · 30d K%" footer percentages and
// any "usage limit reached (weekly, resets in …)" message, which reads as
// 100% of that window. It tolerates terminal escape sequences, spacing around
// labels/numbers and label forms like "1 hr" or "7 days"; a screen with
// neither returns nothing.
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
	return append(out, parseOpencodeReached(cleaned)...)
}

// parseOpencodeReached returns a 100% reading per "usage limit reached"
// message in text. A window OpenCode names other than weekly or monthly (its
// rolling short window) is the session window.
func parseOpencodeReached(text string) []OpencodeLimit {
	matches := opencodeReachedRe.FindAllStringSubmatch(text, -1)
	out := make([]OpencodeLimit, 0, len(matches))
	for _, m := range matches {
		kind := "session"
		switch strings.ToLower(m[1]) {
		case "weekly", "week", "7d", "7-day":
			kind = "weekly"
		case "monthly", "month", "30d", "30-day":
			kind = "monthly"
		}
		lim := OpencodeLimit{Kind: kind, Percent: 100, Reached: true}
		if m[2] != "" {
			lim.ResetText = strings.Join(strings.Fields(m[2]), " ")
			lim.ResetIn = parseCountdown(m[2])
		}
		out = append(out, lim)
	}
	return out
}

func parseCountdown(text string) time.Duration {
	var d time.Duration
	for _, part := range durationPart.FindAllStringSubmatch(text, -1) {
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
	return d
}

// MergeOpencodeScreen overlays OpenCode readings onto a plan usage, keeping
// the latest session/weekly/monthly reading and stamping last-seen to now when
// anything actually changed.
func MergeOpencodeScreen(base *PlanUsage, limits []OpencodeLimit, now time.Time) *PlanUsage {
	merged, _ := MergeOpencodeScreenTracked(base, limits, now)
	return merged
}

// opencodeWindow points at one window's fields of a PlanUsage.
type opencodeWindow struct {
	percent   **float64
	resetsAt  **time.Time
	resetText *string
	asOf      **time.Time
}

func opencodeWindowOf(p *PlanUsage, kind string) (opencodeWindow, bool) {
	switch kind {
	case "session":
		return opencodeWindow{&p.SessionPercent, &p.SessionResetsAt, &p.SessionResetText, &p.SessionAsOf}, true
	case "weekly":
		return opencodeWindow{&p.WeeklyPercent, &p.WeeklyResetsAt, &p.WeeklyResetText, &p.WeeklyAsOf}, true
	case "monthly":
		return opencodeWindow{&p.MonthlyPercent, &p.MonthlyResetsAt, &p.MonthlyResetText, &p.MonthlyAsOf}, true
	}
	return opencodeWindow{}, false
}

var opencodeKinds = [...]string{"session", "weekly", "monthly"}

// blocked reports a reached limit whose reset hasn't passed. Without a known
// reset the reading stands until a newer one replaces it.
func (w opencodeWindow) blocked(now time.Time) bool {
	return *w.percent != nil && **w.percent >= 100 && (*w.resetsAt == nil || (*w.resetsAt).After(now))
}

// MergeOpencodeScreenTracked is MergeOpencodeScreen with whether the plan
// changed. Each window keeps its own as-of time, so a day-old footer reading
// is not mistaken for a current one. A reached limit is 100% until its reset:
// footer percentages for that window are ignored meanwhile (the footer stops
// updating once requests fail), and a reached message whose reset has passed
// is dropped. See REGRESSIONS.md: "OpenCode reached limits outrank the footer".
func MergeOpencodeScreenTracked(base *PlanUsage, limits []OpencodeLimit, now time.Time) (*PlanUsage, bool) {
	usable := false
	for _, lim := range limits {
		if _, ok := opencodeWindowOf(&PlanUsage{}, lim.Kind); ok {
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
	initOpencodeAsOf(out)
	// Timed (logged) reached readings go first, then screen ones, then footer
	// percentages, so the order the caller gathered them in doesn't matter.
	ordered := slices.Clone(limits)
	slices.SortStableFunc(ordered, func(a, b OpencodeLimit) int {
		return opencodeLimitRank(a) - opencodeLimitRank(b)
	})
	logged := map[[2]string]bool{}
	for _, lim := range ordered {
		if lim.Reached && lim.ObservedAt != nil {
			logged[[2]string{lim.Kind, lim.ResetText}] = true
		}
	}
	changed := false
	for _, lim := range ordered {
		w, ok := opencodeWindowOf(out, lim.Kind)
		if !ok {
			continue
		}
		observed := now.UTC()
		if lim.ObservedAt != nil {
			observed = lim.ObservedAt.UTC()
		}
		if *w.asOf != nil && observed.Before(**w.asOf) {
			continue
		}
		if lim.Reached {
			// The log already placed this message in time; the screen
			// line is the same message, seen later. Remember it, so it
			// stays shadowed after the log rotates.
			if lim.ObservedAt == nil && logged[[2]string{lim.Kind, lim.ResetText}] {
				if seen, ok := out.ReachedSeen[lim.Kind]; !ok || seen != lim.ResetText {
					if out.ReachedSeen == nil {
						out.ReachedSeen = map[string]string{}
					}
					out.ReachedSeen[lim.Kind] = lim.ResetText
					changed = true
				}
				continue
			}
			if applyOpencodeReached(out, w, lim, observed, now) {
				changed = true
			}
			continue
		}
		// Reached readings were applied first, so a footer beside a live
		// one (the stale pre-failure reading) finds its window blocked.
		if w.blocked(now) {
			continue
		}
		if *w.percent != nil && **w.percent == lim.Percent && *w.resetsAt == nil {
			continue
		}
		p, t := lim.Percent, observed
		*w.percent, *w.asOf = &p, &t
		*w.resetsAt, *w.resetText = nil, ""
		changed = true
	}
	if changed {
		out.Source = "opencode-screen"
		latest := out.LastSeenAt
		for _, kind := range opencodeKinds {
			w, _ := opencodeWindowOf(out, kind)
			if *w.asOf != nil && (latest == nil || (*w.asOf).After(*latest)) {
				latest = *w.asOf
			}
		}
		out.LastSeenAt = copyTimePtr(latest)
	}
	return out, changed
}

func opencodeLimitRank(l OpencodeLimit) int {
	switch {
	case l.Reached && l.ObservedAt != nil:
		return 0
	case l.Reached:
		return 1
	}
	return 2
}

func applyOpencodeReached(out *PlanUsage, w opencodeWindow, lim OpencodeLimit, observed, now time.Time) bool {
	var resetsAt *time.Time
	if lim.ResetIn > 0 {
		t := observed.Add(lim.ResetIn)
		// A message about a window that has since reset says nothing now.
		if !t.After(now) {
			return false
		}
		resetsAt = &t
	}
	if lim.ObservedAt == nil {
		// A screen line carries no time of its own: an unchanged line on
		// later polls is the same observation, even after the reset passes
		// and a newer footer reading replaced it.
		if seen, ok := out.ReachedSeen[lim.Kind]; ok && seen == lim.ResetText {
			return false
		}
		if out.ReachedSeen == nil {
			out.ReachedSeen = map[string]string{}
		}
		out.ReachedSeen[lim.Kind] = lim.ResetText
		// The log already placed this same message in time.
		if *w.percent != nil && **w.percent >= 100 && *w.resetText == lim.ResetText {
			return true
		}
	} else if *w.asOf != nil && !observed.After(**w.asOf) {
		return false
	}
	p, t := 100.0, observed
	*w.percent, *w.asOf = &p, &t
	*w.resetsAt, *w.resetText = resetsAt, lim.ResetText
	return true
}

// initOpencodeAsOf fills per-window times on a cache written before they were
// tracked, from its plan-level last-seen time.
func initOpencodeAsOf(p *PlanUsage) {
	for _, kind := range opencodeKinds {
		w, _ := opencodeWindowOf(p, kind)
		if *w.percent != nil && *w.asOf == nil {
			*w.asOf = copyTimePtr(p.LastSeenAt)
		}
	}
}

// ActiveOpencodePlan is the servable view of a cached OpenCode screen plan:
// a reached limit whose reset has passed no longer says anything about the
// window, so it is cleared, and the cache-only ReachedSeen memo is dropped.
// Nil when no window is left.
func ActiveOpencodePlan(p *PlanUsage, now time.Time) *PlanUsage {
	out := clonePlan(p)
	if out == nil {
		return nil
	}
	out.ReachedSeen = nil
	for _, kind := range opencodeKinds {
		w, _ := opencodeWindowOf(out, kind)
		if *w.resetsAt != nil && !(*w.resetsAt).After(now) {
			*w.percent, *w.resetsAt, *w.resetText, *w.asOf = nil, nil, "", nil
		}
	}
	if out.SessionPercent == nil && out.WeeklyPercent == nil && out.MonthlyPercent == nil {
		return nil
	}
	return out
}

// OverlayOpencodeScreen copies the subscription windows of screen onto base,
// which keeps its cost and tokens. Each window brings its reset and as-of
// time along; last-seen moves forward only.
func OverlayOpencodeScreen(base, screen *PlanUsage) *PlanUsage {
	if base == nil {
		return clonePlan(screen)
	}
	if screen == nil {
		return base
	}
	for _, kind := range opencodeKinds {
		from, _ := opencodeWindowOf(screen, kind)
		if *from.percent == nil {
			continue
		}
		to, _ := opencodeWindowOf(base, kind)
		*to.percent = copyFloatPtr(*from.percent)
		*to.resetsAt = copyTimePtr(*from.resetsAt)
		*to.resetText = *from.resetText
		*to.asOf = copyTimePtr(*from.asOf)
	}
	if screen.LastSeenAt != nil && (base.LastSeenAt == nil || screen.LastSeenAt.After(*base.LastSeenAt)) {
		base.LastSeenAt = copyTimePtr(screen.LastSeenAt)
	}
	return base
}

// opencodeLogMaxScan bounds the first scan of OpenCode's log (and a rescan
// after it is truncated or replaced) to its tail.
const opencodeLogMaxScan = 16 << 20

// opencodeLogMemo is how far one log file has been scanned and the latest
// reached-limit reading per window found so far.
type opencodeLogMemo struct {
	offset int64
	latest map[string]OpencodeLimit
}

var opencodeLogCache = map[string]*opencodeLogMemo{}

// OpencodeLogDir returns where OpenCode writes its log, honoring
// XDG_DATA_HOME.
func OpencodeLogDir(home string) string {
	return filepath.Join(filepath.Dir(OpencodeDBPath(home)), "log")
}

// ReadOpencodeLogLimits finds the "usage limit reached" errors OpenCode
// logged in its newest *.log in dir. Unlike a worker screen, each log line is
// timestamped, so it pins when the limit was hit and its absolute reset.
// Successive calls read only what was appended since the last one.
func ReadOpencodeLogLimits(dir string) []OpencodeLimit {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var newest string
	var newestInfo os.FileInfo
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".log") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if newestInfo == nil || info.ModTime().After(newestInfo.ModTime()) {
			newest, newestInfo = filepath.Join(dir, e.Name()), info
		}
	}
	if newestInfo == nil {
		return nil
	}
	usageCacheMu.Lock()
	defer usageCacheMu.Unlock()
	memo := opencodeLogCache[newest]
	size := newestInfo.Size()
	if memo == nil || size < memo.offset {
		memo = &opencodeLogMemo{offset: max(size-opencodeLogMaxScan, 0), latest: map[string]OpencodeLimit{}}
		opencodeLogCache[newest] = memo
	}
	if size > memo.offset {
		scanOpencodeLog(newest, memo, size)
	}
	out := make([]OpencodeLimit, 0, len(memo.latest))
	for _, kind := range opencodeKinds {
		if lim, ok := memo.latest[kind]; ok {
			out = append(out, lim)
		}
	}
	return out
}

// scanOpencodeLog parses whole lines from memo.offset up to size and moves
// the offset past the last complete one.
func scanOpencodeLog(path string, memo *opencodeLogMemo, size int64) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	buf := make([]byte, size-memo.offset)
	n, _ := f.ReadAt(buf, memo.offset)
	buf = buf[:n]
	end := bytes.LastIndexByte(buf, '\n')
	if end < 0 {
		return
	}
	for _, lim := range ParseOpencodeLog(string(buf[:end])) {
		if prev, ok := memo.latest[lim.Kind]; !ok || lim.ObservedAt.After(*prev.ObservedAt) {
			memo.latest[lim.Kind] = lim
		}
	}
	memo.offset += int64(end + 1)
}

// ParseOpencodeLog returns the latest reached-limit reading per window from
// OpenCode log text, each stamped with its line's timestamp. Lines without a
// parseable timestamp are skipped: their reset can't be placed in time.
func ParseOpencodeLog(text string) []OpencodeLimit {
	latest := map[string]OpencodeLimit{}
	for line := range strings.SplitSeq(text, "\n") {
		if !strings.Contains(line, "limit reached") {
			continue
		}
		m := opencodeLogTimeRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		ts, err := time.Parse(time.RFC3339Nano, m[1])
		if err != nil {
			continue
		}
		for _, lim := range parseOpencodeReached(line) {
			if prev, ok := latest[lim.Kind]; ok && !ts.After(*prev.ObservedAt) {
				continue
			}
			t := ts.UTC()
			lim.ObservedAt = &t
			latest[lim.Kind] = lim
		}
	}
	out := make([]OpencodeLimit, 0, len(latest))
	for _, kind := range opencodeKinds {
		if lim, ok := latest[kind]; ok {
			out = append(out, lim)
		}
	}
	return out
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
