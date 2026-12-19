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

// OpencodeLimit is one subscription-window percentage parsed from an OpenCode
// TUI footer: "1h N% · 7d M% · 30d K%".
type OpencodeLimit struct {
	Kind    string // "session" (1h), "weekly" (7d), or "monthly" (30d)
	Percent float64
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
