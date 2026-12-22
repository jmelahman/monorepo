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

/// Quality figures of a group of landed tickets.
#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsQualityCounts {
    #[serde(default)]
    pub landed_tickets: i64,
    #[serde(default)]
    pub reviewed_tickets: i64,
    #[serde(default)]
    pub not_reviewed_tickets: i64,
    #[serde(default)]
    pub first_pass_tickets: i64,
    #[serde(default)]
    pub send_backs: i64,
    /// Landed at least 7 days ago; the open ones are younger.
    #[serde(default)]
    pub follow_up_tickets: i64,
    #[serde(default)]
    pub follow_up_fixed_tickets: i64,
    #[serde(default)]
    pub follow_up_open_tickets: i64,
    #[serde(default)]
    pub follow_up_open_fixed_tickets: i64,
    #[serde(default)]
    pub reviewers: Vec<InsightsReviewer>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsReviewer {
    #[serde(default)]
    pub reviewer: String,
    #[serde(default)]
    pub reviews: i64,
}

/// The quality of the tickets one model worked on. `attribution` says how the
/// model is known: observed, requested, mixed or unknown.
#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsModelQuality {
    #[serde(default)]
    pub model: String,
    #[serde(default)]
    pub attribution: String,
    #[serde(default)]
    pub harnesses: Vec<String>,
    #[serde(flatten)]
    pub counts: InsightsQualityCounts,
}

/// The quality section of `GET /api/insights`.
#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsQuality {
    #[serde(default)]
    pub director_reviews_since: Option<String>,
    #[serde(flatten)]
    pub counts: InsightsQualityCounts,
    #[serde(default)]
    pub models: Vec<InsightsModelQuality>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsEfficiency {
    #[serde(default)]
    pub landed_tickets: i64,
    #[serde(default)]
    pub timeout_tickets: i64,
    #[serde(default)]
    pub timeout_rate: Option<f64>,
}

/// Doing → Done seconds, every one of them in exactly one part.
#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct InsightsTimeParts {
    pub working_seconds: i64,
    pub queued_seconds: i64,
    pub job_seconds: i64,
    /// Waiting for the user's answer or a harness limit.
    pub waiting_seconds: i64,
    pub review_seconds: i64,
    pub unknown_seconds: i64,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct InsightsTimeSummary {
    pub tickets: i64,
    pub median_seconds: Option<f64>,
    /// Tickets whose every work attempt recorded turns.
    pub working_tickets: i64,
    pub median_working_seconds: Option<f64>,
    pub total_seconds: i64,
    pub parts: InsightsTimeParts,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct InsightsTimeModel {
    pub model: String,
    pub tickets: i64,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct InsightsTimeSize {
    pub size: String,
    pub tickets: i64,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct InsightsTimeOverall {
    #[serde(flatten)]
    pub summary: InsightsTimeSummary,
    pub mix: Vec<InsightsTimeModel>,
    pub sizes: Vec<InsightsTimeSize>,
}

/// The tickets of one board, model and size; `previous` is the window before.
#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct InsightsTimeGroup {
    pub board_id: i64,
    pub board: String,
    pub model: String,
    pub size: String,
    #[serde(flatten)]
    pub summary: InsightsTimeSummary,
    pub previous: Option<InsightsTimeSummary>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct InsightsRecordedSince {
    pub harness: String,
    pub since: String,
}

/// The time section of `GET /api/insights`.
#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct InsightsTime {
    pub min_group_tickets: i64,
    pub all: InsightsTimeOverall,
    pub previous: InsightsTimeOverall,
    pub groups: Vec<InsightsTimeGroup>,
    pub hidden_tickets: i64,
    pub unsized_tickets: i64,
    pub unknown_model_tickets: i64,
    pub mixed_model_tickets: i64,
    /// From when each harness's worker turns have been recorded.
    pub recorded_since: Vec<InsightsRecordedSince>,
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
    pub quality: InsightsQuality,
    #[serde(default)]
    pub efficiency: InsightsEfficiency,
    #[serde(default)]
    pub time: InsightsTime,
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
    pub reviewed_tickets: i64,
    #[serde(default)]
    pub first_pass_tickets: i64,
    #[serde(default)]
    pub done_tickets: i64,
    #[serde(default)]
    pub landed_commits: i64,
    #[serde(default)]
    pub worker_seconds: i64,
}

/// Landed-ticket totals over one window, for period-over-period deltas.
#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsTrendTotals {
    #[serde(default)]
    pub landed_tickets: i64,
    #[serde(default)]
    pub reviewed_tickets: i64,
    #[serde(default)]
    pub first_pass_tickets: i64,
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
