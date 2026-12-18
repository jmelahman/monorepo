package usage

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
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
// passed reads as 0%. It returns nil when no snapshot carries either window.
func ReadCodexRollouts(sessionsDir string, now time.Time) *PlanUsage {
	if sessionsDir == "" {
		return nil
	}
	usageCacheMu.Lock()
	if entry, ok := codexCache[sessionsDir]; ok && now.Before(entry.expires) {
		plan := clonePlan(entry.plan)
		usageCacheMu.Unlock()
		return plan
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
	expireCodexWindows(best, now)
	usageCacheMu.Lock()
	codexCache[sessionsDir] = cachedPlan{plan: clonePlan(best), expires: now.Add(cacheTTL)}
	usageCacheMu.Unlock()
	return best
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

// expireCodexWindows zeroes a window whose reset time has passed since the
// snapshot was written: Codex has started a fresh window that no rollout has
// reported on yet.
func expireCodexWindows(p *PlanUsage, now time.Time) {
	zero := 0.0
	if p.SessionResetsAt != nil && !now.Before(*p.SessionResetsAt) {
		v := zero
		p.SessionPercent = &v
		p.SessionResetsAt = nil
	}
	if p.WeeklyResetsAt != nil && !now.Before(*p.WeeklyResetsAt) {
		v := zero
		p.WeeklyPercent = &v
		p.WeeklyResetsAt = nil
	}
}
