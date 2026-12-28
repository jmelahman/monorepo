// Package usage reads local plan-usage signals for the harnesses kanban runs.
// It makes no network calls of its own: it reads Claude Code's cached
// utilization slide or a worker screen's limit line, OpenCode's local SQLite
// history (or the JSON from its `opencode stats --json` command when that
// database can't be read) and the plan-limit cache filled by OpenCode's own
// worker plugin, Antigravity's token counts per conversation plus its account
// quota from the installed `agy usage --json` command and quota-limit screens,
// and the rate_limits snapshots Codex writes into its rollout files.
package usage

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"time"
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
	agyUsageCache      = map[string]cachedPlan{}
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
	clear(agyUsageCache)
	clear(opencodeStatsCache)
	clear(codexCache)
	clear(opencodeLogCache)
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

// ClonePlan returns a deep copy of p (or nil when p is nil).
func ClonePlan(p *PlanUsage) *PlanUsage {
	return clonePlan(p)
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
	out.MonthlyResetsAt = copyTimePtr(p.MonthlyResetsAt)
	out.MonthlyAsOf = copyTimePtr(p.MonthlyAsOf)
	out.QuotaPercent = copyFloatPtr(p.QuotaPercent)
	out.QuotaResetsAt = copyTimePtr(p.QuotaResetsAt)
	out.QuotaAsOf = copyTimePtr(p.QuotaAsOf)
	if p.ReachedSeen != nil {
		out.ReachedSeen = make(map[string]string, len(p.ReachedSeen))
		maps.Copy(out.ReachedSeen, p.ReachedSeen)
	}
	if p.CodexSeen != nil {
		out.CodexSeen = make(map[string]string, len(p.CodexSeen))
		maps.Copy(out.CodexSeen, p.CodexSeen)
	}
	if p.AgyGroups != nil {
		out.AgyGroups = make(map[AgyGroup]*PlanUsage, len(p.AgyGroups))
		for group, plan := range p.AgyGroups {
			out.AgyGroups[group] = clonePlan(plan)
		}
	}
	out.CostUSD = copyFloatPtr(p.CostUSD)
	if p.Tokens != nil {
		t := *p.Tokens
		out.Tokens = &t
	}
	return &out
}

// claudeScreenCache is the on-disk last-seen value for the screen fallback.
func WriteClaudeScreenCache(path string, plan *PlanUsage) error {
	return writeScreenCache(path, plan)
}

func ReadClaudeScreenCache(path string) *PlanUsage {
	plan := readScreenCache(path, "claude-screen")
	if plan != nil {
		plan.initWindows()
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

// WriteAgyScreenCache writes the last-seen Antigravity limit banner.
func WriteAgyScreenCache(path string, plan *PlanUsage) error {
	return writeScreenCache(path, plan)
}

// ReadAgyScreenCache reads the persisted Antigravity limit banner.
func ReadAgyScreenCache(path string) *PlanUsage {
	plan := readScreenCache(path, "agy-screen")
	if plan != nil {
		plan.initWindows()
	}
	return plan
}

// WriteCodexScreenCache writes the last-seen Codex limit banner.
func WriteCodexScreenCache(path string, plan *PlanUsage) error {
	return writeScreenCache(path, plan)
}

// ReadCodexScreenCache reads the persisted Codex limit banner.
func ReadCodexScreenCache(path string) *PlanUsage {
	plan := readScreenCache(path, "codex-screen")
	if plan != nil {
		plan.initWindows()
	}
	return plan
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
	if p.WeeklyPercent == nil && p.SessionPercent == nil && p.MonthlyPercent == nil && p.QuotaPercent == nil &&
		len(p.CodexSeen) == 0 && len(p.ReachedSeen) == 0 && len(p.AgyGroups) == 0 {
		return nil
	}
	if p.Source == "" {
		p.Source = defaultSource
	}
	return &p
}
