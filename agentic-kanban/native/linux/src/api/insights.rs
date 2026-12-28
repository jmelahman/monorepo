use super::{harness_short_label, UsageTokens, UsageTotals};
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

/// Done tickets at list prices. Only the `priced_tickets`, whose tokens are all
/// on record and whose models all have a price, are in the dollars.
#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct InsightsCostSummary {
    pub tickets: i64,
    pub priced_tickets: i64,
    pub unpriced_tickets: i64,
    pub partial_tickets: i64,
    pub unknown_tickets: i64,
    pub median_usd: Option<f64>,
    pub total_usd: f64,
    pub reviews_usd: f64,
    /// Without cache reads; covers the unpriced tickets too.
    pub median_new_tokens: Option<f64>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct InsightsCostGroup {
    pub model: String,
    pub size: String,
    #[serde(flatten)]
    pub summary: InsightsCostSummary,
    pub previous: Option<InsightsCostSummary>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct InsightsCostSize {
    pub size: String,
    pub priced_tickets: i64,
    pub median_usd: Option<f64>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct InsightsCostWeek {
    pub since: String,
    #[serde(flatten)]
    pub summary: InsightsCostSummary,
    pub sizes: Vec<InsightsCostSize>,
}

/// Directors and staff agents, who are on no ticket.
#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct InsightsCostAgents {
    #[serde(flatten)]
    pub totals: UsageTotals,
    pub previous: Option<UsageTotals>,
    pub recorded_since: Option<String>,
}

/// The cost section of `GET /api/insights`. `prices_checked` is empty from
/// servers older than it.
#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct InsightsCost {
    pub min_group_tickets: i64,
    pub prices_checked: String,
    pub all: InsightsCostSummary,
    pub previous: InsightsCostSummary,
    pub groups: Vec<InsightsCostGroup>,
    pub weeks: Vec<InsightsCostWeek>,
    pub agents: InsightsCostAgents,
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
    #[serde(default)]
    pub cost: InsightsCost,
    /// Per-day or per-week series; empty from servers older than trends.
    #[serde(default)]
    pub trends: InsightsTrends,
    /// Friction rates and landed-fix outcomes; empty from older servers.
    #[serde(default)]
    pub friction: InsightsFriction,
    /// Decision-model calls and reviewed accuracy; empty from older servers.
    #[serde(default)]
    pub decision: InsightsDecision,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct InsightsDecisionQuestion {
    pub question_id: String,
    pub reviewed: i64,
    pub correct: i64,
    pub wrong: i64,
    pub unsure: i64,
    pub accuracy: Option<f64>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct InsightsDecisionSite {
    pub call_site: String,
    pub model: String,
    pub calls: i64,
    pub answered: i64,
    pub timeouts: i64,
    pub errors: i64,
    pub applied: i64,
    pub hit_rate: Option<f64>,
    pub answered_rate: Option<f64>,
    pub latency_p95_ms: Option<i64>,
    pub reviewed: i64,
    pub correct: i64,
    pub wrong: i64,
    pub unsure: i64,
    pub accuracy: Option<f64>,
    pub questions: Vec<InsightsDecisionQuestion>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct InsightsDecision {
    pub scope: String,
    pub configured_model: String,
    pub min_reviewed: i64,
    pub calls: i64,
    pub answered: i64,
    pub timeouts: i64,
    pub errors: i64,
    pub applied: i64,
    pub hit_rate: Option<f64>,
    pub answered_rate: Option<f64>,
    pub latency_p95_ms: Option<i64>,
    pub sites: Vec<InsightsDecisionSite>,
    pub other_models: Vec<InsightsDecisionSite>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct InsightsFrictionCounts {
    pub reports: i64,
    pub minutes: i64,
    pub unestimated_reports: i64,
    pub reports_per_hour: Option<f64>,
    pub minutes_per_hour: Option<f64>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct InsightsFrictionPeriod {
    pub since: String,
    pub until: String,
    pub worker_seconds: i64,
    pub worker_hours: f64,
    pub recording: String,
    #[serde(flatten)]
    pub counts: InsightsFrictionCounts,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct InsightsFrictionCategory {
    pub category: String,
    #[serde(flatten)]
    pub counts: InsightsFrictionCounts,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct InsightsFrictionDay {
    pub day: String,
    pub worker_seconds: i64,
    pub worker_hours: f64,
    pub recording: String,
    #[serde(flatten)]
    pub counts: InsightsFrictionCounts,
    pub categories: Vec<InsightsFrictionCategory>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct InsightsFrictionFix {
    pub board_id: i64,
    pub board: String,
    pub ticket: String,
    pub title: String,
    pub landed_at: String,
    pub status: String,
    pub before: InsightsFrictionPeriod,
    pub after: InsightsFrictionPeriod,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct InsightsFriction {
    pub min_worker_hours: f64,
    pub recorded_since: Option<String>,
    pub days: Vec<InsightsFrictionDay>,
    pub fixes: Vec<InsightsFrictionFix>,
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
