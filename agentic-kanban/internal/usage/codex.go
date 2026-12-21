package usage

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	// codexRolloutDayDirs bounds discovery to the newest few
	// sessions/YYYY/MM/DD directories; a session started yesterday and still
	// running today keeps writing to yesterday's directory.
	codexRolloutDayDirs = 2
	// codexRolloutFiles is how many of the most recently modified rollouts
	// are read for a rate_limits snapshot.
	codexRolloutFiles = 6
	// codexRolloutTail is how much of each rollout's end is scanned. Codex
	// writes a token_count event, with rate_limits, after every model call,
	// so the newest snapshot sits near the end of an active rollout.
	codexRolloutTail = 1 << 20
)

// CodexSessionsDir is where Codex writes rollout JSONL files, as
// sessions/YYYY/MM/DD/rollout-*.jsonl, under codexHome.
func CodexSessionsDir(codexHome string) string {
	if codexHome == "" {
		return ""
	}
	return filepath.Join(codexHome, "sessions")
}

type codexRateWindow struct {
	UsedPercent     *float64 `json:"used_percent"`
	WindowMinutes   *int64   `json:"window_minutes"`
	ResetsAt        *int64   `json:"resets_at"`
	ResetsInSeconds *int64   `json:"resets_in_seconds"`
}

type codexRateLimits struct {
	Primary   *codexRateWindow `json:"primary"`
	Secondary *codexRateWindow `json:"secondary"`
}

// ReadCodexRollouts returns Codex's plan usage from the newest rate_limits
// snapshot in the most recently modified rollouts under sessionsDir: the
// primary (5-hour) window becomes the session percent and the secondary
// (weekly) window the weekly percent. Discovery is bounded: only the newest
// codexRolloutDayDirs day directories are listed and only the tail of the
// newest codexRolloutFiles rollouts is read. A window whose reset time has
// passed is omitted. It returns nil when no snapshot carries either window.
func ReadCodexRollouts(sessionsDir string, now time.Time) *PlanUsage {
	if sessionsDir == "" {
		return nil
	}
	usageCacheMu.Lock()
	if entry, ok := codexCache[sessionsDir]; ok && now.Before(entry.expires) {
		plan := clonePlan(entry.plan)
		usageCacheMu.Unlock()
		return MergePlans(plan, nil, now)
	}
	usageCacheMu.Unlock()

	var best *PlanUsage
	for _, path := range newestCodexRollouts(sessionsDir) {
		p := readCodexRolloutTail(path)
		if p == nil {
			continue
		}
		if best == nil || p.LastSeenAt.After(*best.LastSeenAt) {
			best = p
		}
	}
	if best == nil {
		cacheNil(codexCache, sessionsDir, now)
		return nil
	}

	usageCacheMu.Lock()
	codexCache[sessionsDir] = cachedPlan{plan: clonePlan(best), expires: now.Add(cacheTTL)}
	usageCacheMu.Unlock()
	return MergePlans(best, nil, now)
}

// newestCodexRollouts lists the rollout files in the newest day directories
// and returns up to codexRolloutFiles of them, most recently modified first.
func newestCodexRollouts(sessionsDir string) []string {
	var days []string
	for _, year := range sortedSubdirsDesc(sessionsDir) {
		for _, month := range sortedSubdirsDesc(year) {
			for _, day := range sortedSubdirsDesc(month) {
				days = append(days, day)
				if len(days) == codexRolloutDayDirs {
					return newestRolloutsIn(days)
				}
			}
		}
	}
	return newestRolloutsIn(days)
}

func newestRolloutsIn(days []string) []string {
	type rollout struct {
		path string
		mod  time.Time
	}
	var all []rollout
	for _, dir := range days {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !strings.HasPrefix(name, "rollout-") || !strings.HasSuffix(name, ".jsonl") {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			all = append(all, rollout{path: filepath.Join(dir, name), mod: info.ModTime()})
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].mod.After(all[j].mod) })
	if len(all) > codexRolloutFiles {
		all = all[:codexRolloutFiles]
	}
	out := make([]string, len(all))
	for i, r := range all {
		out[i] = r.path
	}
	return out
}

// sortedSubdirsDesc returns dir's subdirectories, newest name first. Codex
// names them by zero-padded date parts, so name order is date order.
func sortedSubdirsDesc(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(out)))
	for i, name := range out {
		out[i] = filepath.Join(dir, name)
	}
	return out
}

// readCodexRolloutTail scans the last codexRolloutTail bytes of one rollout
// and returns the plan from its newest rate_limits snapshot that carries a
// primary or secondary window, with LastSeenAt set to that event's time.
func readCodexRolloutTail(path string) *PlanUsage {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil
	}
	start := max(info.Size()-codexRolloutTail, 0)
	buf, err := io.ReadAll(io.NewSectionReader(f, start, info.Size()-start))
	if err != nil {
		return nil
	}
	if start > 0 {
		// Drop the partial first line.
		if i := bytes.IndexByte(buf, '\n'); i >= 0 {
			buf = buf[i+1:]
		}
	}
	return ParseCodexRollout(buf)
}

// ParseCodexRollout returns the plan from the newest rate_limits snapshot in
// rollout JSONL that carries a primary or secondary window. Snapshots with
// neither (Codex also logs empty ones for other limit ids) are skipped.
// See REGRESSIONS.md: "Codex's rollout JSONL schema varies across releases".
func ParseCodexRollout(data []byte) *PlanUsage {
	var best *PlanUsage
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 16<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if !bytes.Contains(line, []byte(`"rate_limits"`)) {
			continue
		}
		var rec struct {
			Timestamp string `json:"timestamp"`
			Payload   struct {
				RateLimits *codexRateLimits `json:"rate_limits"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &rec) != nil || rec.Payload.RateLimits == nil {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, rec.Timestamp)
		if err != nil {
			continue
		}
		p := codexPlanFromLimits(rec.Payload.RateLimits, at.UTC())
		if p == nil {
			continue
		}
		if best == nil || !p.LastSeenAt.Before(*best.LastSeenAt) {
			best = p
		}
	}
	return best
}

func codexPlanFromLimits(rl *codexRateLimits, at time.Time) *PlanUsage {
	out := &PlanUsage{Source: "codex-rollout", LastSeenAt: &at}
	out.SessionPercent, out.SessionResetsAt = codexWindow(rl.Primary, at)
	out.WeeklyPercent, out.WeeklyResetsAt = codexWindow(rl.Secondary, at)
	if out.SessionPercent == nil && out.WeeklyPercent == nil {
		return nil
	}
	return out
}

func codexWindow(w *codexRateWindow, at time.Time) (*float64, *time.Time) {
	if w == nil || w.UsedPercent == nil {
		return nil, nil
	}
	p := *w.UsedPercent
	var reset *time.Time
	switch {
	case w.ResetsAt != nil && *w.ResetsAt > 0:
		t := time.Unix(*w.ResetsAt, 0).UTC()
		reset = &t
	case w.ResetsInSeconds != nil && *w.ResetsInSeconds >= 0:
		t := at.Add(time.Duration(*w.ResetsInSeconds) * time.Second)
		reset = &t
	}
	return &p, reset
}

// CodexLimit is one usage-limit banner parsed from a Codex worker screen.
type CodexLimit struct {
	Kind       string // always "session" (Codex's 5-hour window)
	Percent    float64
	ResetsAt   *time.Time
	ResetText  string
	TimeOnly   bool   // ResetsAt came from a clock time without a date
	screenHash string // digest of the observed screen text
}

// codexSessionWindowMax bounds how far ahead a clock-only reset can be. Codex's
// 5-hour session window never resets more than 5 hours after the banner that
// reports it, so a rolled next-day occurrence is an old banner left on screen.
const codexSessionWindowMax = 5*time.Hour + 5*time.Minute

var codexUsageLimitLine = regexp.MustCompile(`(?is)you(?:'|’)?ve\s+hit\s+your\s+usage\s+limit.{0,300}?try\s+again\s+at\s+([^\r\n]+)`)

// ParseCodexScreen finds Codex's "You've hit your usage limit ... try again
// at 3:32 PM" banner in a worker's screen text. A bare clock time resolves in
// now's location, matching the zone Codex prints it in.
func ParseCodexScreen(text string, now time.Time) []CodexLimit {
	cleaned := opencodeAnsiSeq.ReplaceAllString(text, "")
	sum := sha256.Sum256([]byte(cleaned))
	screenHash := hex.EncodeToString(sum[:])
	matches := codexUsageLimitLine.FindAllStringSubmatch(cleaned, -1)
	out := make([]CodexLimit, 0, len(matches))
	for _, m := range matches {
		fragment := strings.TrimSpace(m[1])
		resetText := fragment
		var resetsAt *time.Time
		timeOnly := false
		words := strings.Fields(fragment)
		for n := len(words); n > 0; n-- {
			candidate := strings.Join(words[:n], " ")
			if t, ok := parseResetTextKind(candidate, now); t != nil {
				resetsAt = t
				resetText = strings.TrimRight(candidate, ".·•|")
				timeOnly = ok
				break
			}
		}
		out = append(out, CodexLimit{
			Kind:       "session",
			Percent:    100,
			ResetsAt:   resetsAt,
			ResetText:  resetText,
			TimeOnly:   timeOnly,
			screenHash: screenHash,
		})
	}
	return out
}

// MergeCodexScreen overlays Codex screen banners onto a plan usage.
func MergeCodexScreen(base *PlanUsage, limits []CodexLimit, now time.Time) *PlanUsage {
	merged, _ := MergeCodexScreenTracked(base, limits, now)
	return merged
}

// MergeCodexScreenTracked is MergeCodexScreen with whether the plan changed.
// A banner left on an idle worker's screen after its reset is ignored instead
// of being rolled forward to tomorrow, and each observed screen/banner
// occurrence is remembered independently in the cache-only CodexSeen map by a
// screen digest key plus its original observation time. A re-parsed occurrence
// on changed screen text keeps that original time instead of being restamped
// to the current poll, so it cannot outrank a fresher available rollout.
func MergeCodexScreenTracked(base *PlanUsage, limits []CodexLimit, now time.Time) (*PlanUsage, bool) {
	if len(limits) == 0 {
		return clonePlan(base), false
	}
	out := clonePlan(base)
	if out == nil {
		out = &PlanUsage{}
	}
	out.initWindows()
	windowChanged, seenChanged := false, false
	for _, lim := range limits {
		if lim.Kind != "session" {
			continue
		}
		baseKey, screenKey, resetKey, occurrence := codexLimitKeys(lim)
		if codexSeenAlready(out.CodexSeen, baseKey, screenKey, occurrence) {
			continue
		}
		observedAt := codexSeenObservation(out.CodexSeen, resetKey, now)
		if lim.ResetsAt != nil && (!lim.ResetsAt.After(now) ||
			(lim.TimeOnly && lim.ResetsAt.After(now.Add(codexSessionWindowMax)))) {
			out.CodexSeen, seenChanged = markCodexSeen(out.CodexSeen, screenKey, observedAt, seenChanged)
			continue
		}
		if next, ok := codexScreenWindow(base, out, lim, observedAt); ok {
			w := out.window(lim.Kind)
			if !next.olderThan(w) {
				out.setWindow(lim.Kind, next)
				windowChanged = true
			}
		}
		out.CodexSeen, seenChanged = markCodexSeen(out.CodexSeen, screenKey, observedAt, seenChanged)
		out.CodexSeen, seenChanged = markCodexSeen(out.CodexSeen, resetKey, observedAt, seenChanged)
	}
	if !windowChanged && !seenChanged {
		return clonePlan(base), false
	}
	if windowChanged {
		out.Source = "codex-screen"
		if out.LastSeenAt == nil || now.After(*out.LastSeenAt) {
			t := now.UTC()
			out.LastSeenAt = &t
		}
	}
	return out, true
}

func codexLimitKeys(lim CodexLimit) (baseKey, screenKey, resetKey, occurrence string) {
	baseKey = lim.Kind + "|" + lim.ResetText
	identity := "unknown"
	if lim.ResetsAt != nil {
		identity = lim.ResetsAt.UTC().Format(time.RFC3339Nano)
	}
	occurrence = lim.screenHash
	if occurrence == "" {
		occurrence = "reset|" + identity
	}
	return baseKey, baseKey + "|screen|" + occurrence, baseKey + "|reset|" + identity, occurrence
}

func codexSeenAlready(seen map[string]string, baseKey, screenKey, occurrence string) bool {
	if seen == nil {
		return false
	}
	if _, ok := seen[screenKey]; ok {
		return true
	}
	// Caches written before per-occurrence keys stored the screen digest as
	// the value of the banner-text key.
	return seen[baseKey] == occurrence
}

func codexSeenObservation(seen map[string]string, resetKey string, now time.Time) time.Time {
	if t, ok := parseCodexSeenTime(seen[resetKey]); ok {
		return t
	}
	return now.UTC()
}

func markCodexSeen(seen map[string]string, key string, at time.Time, changed bool) (map[string]string, bool) {
	if seen == nil {
		seen = map[string]string{}
	}
	if _, ok := seen[key]; ok {
		return seen, changed
	}
	seen[key] = at.Format(time.RFC3339Nano)
	return seen, true
}

func codexScreenWindow(base, out *PlanUsage, lim CodexLimit, observedAt time.Time) (Window, bool) {
	if base != nil {
		w := base.window(lim.Kind)
		sameReset := (w.ResetsAt == nil && lim.ResetsAt == nil) ||
			(w.ResetsAt != nil && lim.ResetsAt != nil && w.ResetsAt.Equal(*lim.ResetsAt))
		if w.Percent != nil && *w.Percent >= 100 && w.ResetText == lim.ResetText && sameReset {
			return Window{}, false
		}
	}
	next := Window{Percent: &lim.Percent, AsOf: new(observedAt), ResetsAt: lim.ResetsAt, ResetText: lim.ResetText, Source: "codex-screen"}
	w := out.window(lim.Kind)
	if next.ResetsAt == nil && w.ResetsAt != nil && !w.expired(*next.AsOf) {
		next.ResetsAt = w.ResetsAt
	}
	if next.ResetText == "" {
		next.ResetText = w.ResetText
	}
	return next, true
}

func parseCodexSeenTime(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}

// SupersedeCodexScreenLimit replaces an older screen-detected 100% Codex
// session limit in cached with a fresher rollout reading that positively shows
// session quota available. The cache then reflects that availability if
// rollout data later goes missing or unreadable.
func SupersedeCodexScreenLimit(cached, rollout *PlanUsage) (*PlanUsage, bool) {
	if cached == nil || rollout == nil {
		return clonePlan(cached), false
	}
	rw := rollout.window("session")
	if rw.Percent == nil || *rw.Percent >= 100 || rw.AsOf == nil || rw.Stale {
		return clonePlan(cached), false
	}
	sw := cached.window("session")
	if sw.Percent == nil || *sw.Percent < 100 {
		return clonePlan(cached), false
	}
	if sw.AsOf != nil && !rw.AsOf.After(*sw.AsOf) {
		return clonePlan(cached), false
	}
	out := clonePlan(cached)
	out.initWindows()
	next := Window{
		Percent:   copyFloatPtr(rw.Percent),
		ResetsAt:  copyTimePtr(rw.ResetsAt),
		ResetText: rw.ResetText,
		AsOf:      copyTimePtr(rw.AsOf),
		Source:    rw.Source,
		Stale:     rw.Stale,
	}
	if next.Source == "" {
		next.Source = "codex-rollout"
	}
	out.setWindow("session", next)
	if out.LastSeenAt == nil || next.AsOf.After(*out.LastSeenAt) {
		out.LastSeenAt = copyTimePtr(next.AsOf)
	}
	return out, true
}
