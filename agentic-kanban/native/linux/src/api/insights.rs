use super::{harness_short_label, UsageTokens};
use serde::Deserialize;
use std::collections::BTreeMap;

/// The rolling window an insights report covers.
#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct InsightsWindow {
    #[serde(default)]
    pub hours: i64,
    #[serde(default)]
    pub since: String,
    #[serde(default)]
    pub until: String,
    #[serde(default)]
    pub board_id: Option<i64>,
    #[serde(default)]
    pub board_ids: Vec<i64>,
    #[serde(default)]
    pub scope: String,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsThroughput {
    #[serde(default)]
    pub done_tickets: i64,
    #[serde(default)]
    pub done_per_hour: f64,
    #[serde(default)]
    pub done_tickets_per_day: BTreeMap<String, i64>,
    #[serde(default)]
    pub landed_commits: i64,
    #[serde(default)]
    pub landed_commits_per_day: BTreeMap<String, i64>,
    #[serde(default)]
    pub ready_to_done_tickets: i64,
    #[serde(default)]
    pub median_ready_to_done_seconds: Option<f64>,
    /// Done tickets per UTC day, worker harness and observed model; empty
    /// from servers older than the field.
    #[serde(default)]
    pub done_breakdown: Vec<InsightsDoneBreakdownRow>,
}

/// One `throughput.done_breakdown` row.
#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct InsightsDoneBreakdownRow {
    #[serde(default)]
    pub day_utc: String,
    #[serde(default)]
    pub harness: String,
    #[serde(default)]
    pub observed_model: String,
    #[serde(default)]
    pub count: i64,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsHarnessSpend {
    #[serde(default)]
    pub id: String,
    #[serde(default)]
    pub label: String,
    #[serde(default)]
    pub source: String,
    #[serde(default)]
    pub window_days: i64,
    #[serde(default)]
    pub tokens: Option<UsageTokens>,
    #[serde(default)]
    pub cost_usd: Option<f64>,
    #[serde(default)]
    pub percent_only: bool,
    #[serde(default)]
    pub weekly_percent: Option<f64>,
    #[serde(default)]
    pub weekly_resets_at: Option<String>,
    #[serde(default)]
    pub session_percent: Option<f64>,
    #[serde(default)]
    pub session_resets_at: Option<String>,
    #[serde(default)]
    pub monthly_percent: Option<f64>,
    #[serde(default)]
    pub last_seen_at: Option<String>,
}

impl InsightsHarnessSpend {
    pub fn display_label(&self) -> String {
        harness_short_label(&self.id, &self.label)
    }
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsSpend {
    #[serde(default)]
    pub scope: String,
    #[serde(default)]
    pub window_days: i64,
    #[serde(default)]
    pub harnesses: Vec<InsightsHarnessSpend>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct InsightsQuality {
    #[serde(default)]
    pub auto_review_rounds: i64,
    #[serde(default)]
    pub auto_review_lgtm: i64,
    #[serde(default)]
    pub auto_review_changes_needed: i64,
    #[serde(default)]
    pub auto_review_errors: i64,
    #[serde(default)]
    pub auto_review_max_round: i64,
    #[serde(default)]
    pub review_notes: i64,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsEfficiency {
    #[serde(default)]
    pub landed_tickets: i64,
    #[serde(default)]
    pub timeout_tickets: i64,
    #[serde(default)]
    pub timeout_rate: Option<f64>,
    #[serde(default)]
    pub changes_needed_tickets: i64,
    #[serde(default)]
    pub changes_needed_rate: Option<f64>,
    #[serde(default)]
    pub first_pass_lgtm_tickets: i64,
    #[serde(default)]
    pub first_pass_lgtm_rate: Option<f64>,
    #[serde(default)]
    pub rounds: i64,
    #[serde(default)]
    pub rounds_per_ticket: Option<f64>,
    #[serde(default)]
    pub median_ready_to_doing_seconds: Option<f64>,
    #[serde(default)]
    pub ready_to_doing_tickets: i64,
    #[serde(default)]
    pub median_doing_to_review_seconds: Option<f64>,
    #[serde(default)]
    pub doing_to_review_tickets: i64,
    #[serde(default)]
    pub median_review_to_done_seconds: Option<f64>,
    #[serde(default)]
    pub review_to_done_tickets: i64,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsResponse {
    #[serde(default)]
    pub generated_at: String,
    #[serde(default)]
    pub window: InsightsWindow,
    #[serde(default)]
    pub throughput: InsightsThroughput,
    #[serde(default)]
    pub spend: InsightsSpend,
    #[serde(default)]
    pub quality_loop: InsightsQuality,
    #[serde(default)]
    pub efficiency: InsightsEfficiency,
    /// Per-day or per-week series; empty from servers older than trends.
    #[serde(default)]
    pub trends: InsightsTrends,
}

/// One day or week of `trends.buckets`; `start` is its first UTC day.
#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsTrendBucket {
    #[serde(default)]
    pub start: String,
    #[serde(default)]
    pub days: i64,
    #[serde(default)]
    pub landed_tickets: i64,
    #[serde(default)]
    pub first_pass_lgtm_tickets: i64,
    #[serde(default)]
    pub changes_needed_tickets: i64,
    #[serde(default)]
    pub done_tickets: i64,
    #[serde(default)]
    pub landed_commits: i64,
    #[serde(default)]
    pub worker_seconds: i64,
    #[serde(default)]
    pub cycle_tickets: i64,
    #[serde(default)]
    pub median_cycle_seconds: Option<f64>,
}

/// Landed-ticket totals over one window, for period-over-period deltas.
#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsTrendTotals {
    #[serde(default)]
    pub landed_tickets: i64,
    #[serde(default)]
    pub first_pass_lgtm_tickets: i64,
    #[serde(default)]
    pub changes_needed_tickets: i64,
    #[serde(default)]
    pub cycle_tickets: i64,
    #[serde(default)]
    pub median_cycle_seconds: Option<f64>,
}

/// The trends section of `GET /api/insights`.
#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsTrends {
    /// `"day"` or `"week"`; empty when the server predates trends.
    #[serde(default)]
    pub bucket: String,
    #[serde(default)]
    pub buckets: Vec<InsightsTrendBucket>,
    #[serde(default)]
    pub current: InsightsTrendTotals,
    #[serde(default)]
    pub previous: InsightsTrendTotals,
}

/// Humanizes a duration in seconds, e.g. `45s`, `12m`, `2h 15m`, `1d 3h`.
pub fn format_human_duration(seconds: f64) -> String {
    if !seconds.is_finite() || seconds < 0.0 {
        return "—".to_string();
    }
    let s = seconds.round() as i64;
    if s < 60 {
        format!("{s}s")
    } else if s < 3600 {
        format!("{}m", s / 60)
    } else if s < 86_400 {
        let h = s / 3600;
        let m = (s % 3600) / 60;
        if m > 0 {
            format!("{h}h {m}m")
        } else {
            format!("{h}h")
        }
    } else {
        let d = s / 86_400;
        let h = (s % 86_400) / 3600;
        if h > 0 {
            format!("{d}d {h}h")
        } else {
            format!("{d}d")
        }
    }
}
