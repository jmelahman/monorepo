package usage

import "time"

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
	Stale            bool       `json:"stale,omitempty"`
	Source           string     `json:"source"`
	LastSeenAt       *time.Time `json:"last_seen_at,omitempty"`
	WeeklyPercent    *float64   `json:"weekly_percent,omitempty"`
	WeeklyResetsAt   *time.Time `json:"weekly_resets_at,omitempty"`
	WeeklyResetText  string     `json:"weekly_reset_text,omitempty"`
	WeeklyAsOf       *time.Time `json:"weekly_as_of,omitempty"`
	WeeklySource     string     `json:"weekly_source,omitempty"`
	WeeklyStale      bool       `json:"weekly_stale,omitempty"`
	SessionPercent   *float64   `json:"session_percent,omitempty"`
	SessionResetsAt  *time.Time `json:"session_resets_at,omitempty"`
	SessionResetText string     `json:"session_reset_text,omitempty"`
	SessionAsOf      *time.Time `json:"session_as_of,omitempty"`
	SessionSource    string     `json:"session_source,omitempty"`
	SessionStale     bool       `json:"session_stale,omitempty"`
	MonthlyPercent   *float64   `json:"monthly_percent,omitempty"`
	MonthlyResetsAt  *time.Time `json:"monthly_resets_at,omitempty"`
	MonthlyResetText string     `json:"monthly_reset_text,omitempty"`
	MonthlyAsOf      *time.Time `json:"monthly_as_of,omitempty"`
	MonthlySource    string     `json:"monthly_source,omitempty"`
	MonthlyStale     bool       `json:"monthly_stale,omitempty"`
	// Quota holds a reached limit whose window the harness did not name
	// (such as Antigravity's "Individual quota reached. ... Resets in 14m.").
	QuotaPercent   *float64   `json:"quota_percent,omitempty"`
	QuotaResetsAt  *time.Time `json:"quota_resets_at,omitempty"`
	QuotaResetText string     `json:"quota_reset_text,omitempty"`
	QuotaAsOf      *time.Time `json:"quota_as_of,omitempty"`
	QuotaSource    string     `json:"quota_source,omitempty"`
	QuotaStale     bool       `json:"quota_stale,omitempty"`
	// ReachedSeen remembers screen-limit sightings that must not re-apply
	// while active. OpenCode stores, per window, the reset text of the last
	// "usage limit reached" line; Antigravity stores, per "window\x00reset
	// text" signature, the absolute reset first computed for it plus the
	// observed screen identities kept as tombstones after that reset so an
	// unchanged stale screen cannot re-arm the limit. Kept in the screen cache
	// file only and never served.
	ReachedSeen map[string]string `json:"reached_seen,omitempty"`
	// CodexSeen remembers each observed Codex screen/banner occurrence
	// independently, keyed by banner text plus screen digest (and by resolved
	// reset) and valued with the original observation time. That keeps an
	// unchanged idle screen from re-applying an old banner after its reset or
	// at the next-day clock occurrence, while a re-parsed banner on changed
	// screen text retains its first-seen time. Cache-only; never served.
	CodexSeen map[string]string `json:"codex_seen,omitempty"`
	// OpenCode's rolling window.
	WindowDays int      `json:"window_days,omitempty"`
	CostUSD    *float64 `json:"cost_usd,omitempty"`
	Tokens     *Tokens  `json:"tokens,omitempty"`
	// agyAllClearAt is when an `agy usage` run reported quota left in every
	// model group and window; zero for any other reading. See
	// ClearAgyScreenLimits.
	agyAllClearAt time.Time
	agyCompleteAt time.Time
	agyCLI        bool
	// AgyGroups keeps independent Antigravity windows and screen tombstones.
	// The empty key, used in CLI readings, holds unrecognized buckets.
	AgyGroups map[AgyGroup]*PlanUsage `json:"agy_groups,omitempty"`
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

// OpencodeLimit is one subscription-window reading from OpenCode: a
// percentage from the v2.5.0 limits API, the TUI footer "1h N% · 7d M% ·
// 30d K%", or a reached limit from "OpenCode Go usage limit reached (weekly,
// resets in 23h 34m)".
type OpencodeLimit struct {
	Kind    string // "session" (1h), "weekly" (7d), or "monthly" (30d)
	Percent float64
	// Reached marks a "usage limit reached" message or a meter reported as
	// limited: Percent is 100.
	Reached bool
	// ResetsAt is the absolute reset time reported by the limits API.
	ResetsAt *time.Time
	// ResetIn is the countdown the reached message gives, and ResetText its
	// wording ("in 23h 34m"). Zero/empty when the message names none.
	ResetIn   time.Duration
	ResetText string
	// ObservedAt is when the reading was made, if known (OpenCode's log
	// timestamps each line). Nil means the time of the merge.
	ObservedAt *time.Time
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
