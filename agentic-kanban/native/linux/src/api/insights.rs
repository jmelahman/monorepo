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
    pub doing_to_done_tickets: i64,
    #[serde(default)]
    pub median_doing_to_done_seconds: Option<f64>,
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
    /// The share of `auto_review_errors` that were reviewer timeouts.
    #[serde(default)]
    pub auto_review_timeouts: i64,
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
    pub median_doing_to_review_seconds: Option<f64>,
    #[serde(default)]
    pub doing_to_review_tickets: i64,
    #[serde(default)]
    pub median_review_to_done_seconds: Option<f64>,
    #[serde(default)]
    pub review_to_done_tickets: i64,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsHarnessChurnBucket {
    #[serde(default)]
    pub tickets: i64,
    #[serde(default)]
    pub review_churn: i64,
    #[serde(default)]
    pub churned_tickets: i64,
    #[serde(default)]
    pub first_pass_tickets: i64,
    #[serde(default)]
    pub first_pass_rate: Option<f64>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsHarnessChurnBySize {
    #[serde(default)]
    pub small: InsightsHarnessChurnBucket,
    #[serde(default)]
    pub medium: InsightsHarnessChurnBucket,
    #[serde(default)]
    pub large: InsightsHarnessChurnBucket,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsHarnessQualityRow {
    #[serde(default)]
    pub harness: String,
    #[serde(default)]
    pub observed_model: String,
    #[serde(default)]
    pub small_sample: bool,
    #[serde(default)]
    pub landed_tickets: i64,
    #[serde(default)]
    pub abandoned_tickets: i64,
    #[serde(default)]
    pub reopened_tickets: i64,
    #[serde(default)]
    pub review_churn: i64,
    #[serde(default)]
    pub churned_tickets: i64,
    #[serde(default)]
    pub first_pass_tickets: i64,
    #[serde(default)]
    pub first_pass_rate: Option<f64>,
    #[serde(default)]
    pub post_land_defects: Option<i64>,
    #[serde(default)]
    pub post_land_defect_rate: Option<f64>,
    #[serde(default)]
    pub time_to_land_tickets: i64,
    #[serde(default)]
    pub median_time_to_land_seconds: Option<f64>,
    #[serde(default)]
    pub active_time_tickets: i64,
    #[serde(default)]
    pub median_active_seconds: Option<f64>,
    #[serde(default)]
    pub token_tickets: i64,
    #[serde(default)]
    pub token_coverage: Option<f64>,
    #[serde(default)]
    pub total_tokens: Option<i64>,
    #[serde(default)]
    pub tokens_per_landed_ticket: Option<f64>,
    #[serde(default)]
    pub diff_size_tickets: i64,
    #[serde(default)]
    pub median_diff_lines: Option<f64>,
    #[serde(default)]
    pub median_diff_files: Option<f64>,
    #[serde(default)]
    pub churn_by_size: InsightsHarnessChurnBySize,
    #[serde(default)]
    pub models: Vec<InsightsHarnessQualityRow>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsHarnessQuality {
    #[serde(default)]
    pub harnesses: Vec<InsightsHarnessQualityRow>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsVersionControlRow {
    #[serde(default)]
    pub harness: String,
    #[serde(default)]
    pub observed_model: String,
    #[serde(default)]
    pub small_sample: bool,
    #[serde(default)]
    pub landed_commits: i64,
    #[serde(default)]
    pub landed_tickets: i64,
    #[serde(default)]
    pub files_touched: i64,
    #[serde(default)]
    pub lines_added: i64,
    #[serde(default)]
    pub lines_removed: i64,
    #[serde(default)]
    pub test_lines_added: i64,
    #[serde(default)]
    pub test_lines_removed: i64,
    #[serde(default)]
    pub non_test_lines_added: i64,
    #[serde(default)]
    pub non_test_lines_removed: i64,
    #[serde(default)]
    pub rework_added_lines: i64,
    #[serde(default)]
    pub reworked_lines: i64,
    #[serde(default)]
    pub rework_rate: Option<f64>,
    #[serde(default)]
    pub follow_up_fix_tickets: i64,
    #[serde(default)]
    pub follow_up_fix_rate: Option<f64>,
    #[serde(default)]
    pub change_size_tickets: i64,
    #[serde(default)]
    pub median_change_lines: Option<f64>,
    #[serde(default)]
    pub median_change_files: Option<f64>,
    #[serde(default)]
    pub models: Vec<InsightsVersionControlRow>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsVersionControl {
    #[serde(default)]
    pub harnesses: Vec<InsightsVersionControlRow>,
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
    /// Per-harness and per-model quality comparison; empty from older servers.
    #[serde(default)]
    pub harness_quality: InsightsHarnessQuality,
    /// Per-harness and per-model version-control metrics; empty from older servers.
    #[serde(default)]
    pub version_control: InsightsVersionControl,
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

/// Reads a `GET /api/insights` answer. `None` means the server is still
/// preparing the first report, which it says with a 503 and a status.
pub(super) fn parse_insights(status: u16, body: &str) -> Result<Option<InsightsResponse>, String> {
    #[derive(Deserialize)]
    struct Progress {
        #[serde(default)]
        status: String,
    }
    if status == 503
        && serde_json::from_str::<Progress>(body).is_ok_and(|p| p.status == "preparing")
    {
        return Ok(None);
    }
    if !(200..300).contains(&status) {
        return Err(format!("HTTP {status}: {body}"));
    }
    serde_json::from_str(body)
        .map(Some)
        .map_err(|e| format!("decode json: {e}"))
}
