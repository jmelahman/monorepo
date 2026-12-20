use super::{format_cost, format_percent, format_tokens, harness_short_label, UsageTokens};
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

    /// One-line summary of whatever usage signal this harness reports.
    pub fn summary_text(&self) -> String {
        let mut parts = Vec::new();
        if let Some(pct) = self.weekly_percent {
            parts.push(format!("{} wk", format_percent(pct)));
        }
        if let Some(pct) = self.session_percent {
            parts.push(format!("{} ses", format_percent(pct)));
        }
        if let Some(pct) = self.monthly_percent {
            parts.push(format!("{} mo", format_percent(pct)));
        }
        if let Some(cost) = self.cost_usd {
            parts.push(format_cost(cost));
        }
        if let Some(tokens) = &self.tokens {
            parts.push(format!("{} tokens", format_tokens(tokens.total)));
        }
        if self.percent_only {
            parts.push("percent only".to_string());
        }
        if parts.is_empty() {
            "no usage recorded".to_string()
        } else {
            parts.join(" · ")
        }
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
pub struct InsightsEfficiencyException {
    #[serde(default)]
    pub metric: String,
    #[serde(default)]
    pub current: f64,
    #[serde(default)]
    pub baseline: f64,
    #[serde(default)]
    pub delta: f64,
    #[serde(default)]
    pub current_n: i64,
    #[serde(default)]
    pub baseline_n: i64,
    #[serde(default)]
    pub ticket_slugs: Vec<String>,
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
    #[serde(default)]
    pub exceptions: Vec<InsightsEfficiencyException>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct InsightsHarnessWorkforce {
    #[serde(default)]
    pub id: String,
    #[serde(default)]
    pub label: String,
    #[serde(default)]
    pub used: i64,
    #[serde(default)]
    pub limit: Option<i64>,
}

impl InsightsHarnessWorkforce {
    pub fn display_label(&self) -> String {
        harness_short_label(&self.id, &self.label)
    }

    pub fn usage_text(&self) -> String {
        match self.limit {
            Some(0) => format!("{} / 0 (no capacity)", self.used),
            Some(limit) => format!("{} / {}", self.used, limit),
            None => format!("{} (uncapped)", self.used),
        }
    }

    /// Fraction in `0.0..=1.0` of the harness cap, for the workforce bar.
    pub fn usage_fraction(&self) -> f64 {
        match self.limit {
            Some(limit) if limit > 0 => (self.used.max(0) as f64 / limit as f64).clamp(0.0, 1.0),
            _ => 0.0,
        }
    }
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsWorkforce {
    #[serde(default)]
    pub worker_seconds: i64,
    #[serde(default)]
    pub worker_seconds_per_day: BTreeMap<String, i64>,
    #[serde(default)]
    pub worker_hours: f64,
    #[serde(default)]
    pub sessions_started: i64,
    #[serde(default)]
    pub sessions_stopped: i64,
    #[serde(default)]
    pub harnesses: Vec<InsightsHarnessWorkforce>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct InsightsReliability {
    #[serde(default)]
    pub scope: String,
    #[serde(default)]
    pub error_board_id: Option<i64>,
    #[serde(default)]
    pub error_tickets_filed: i64,
    #[serde(default)]
    pub error_tickets_closed_as_noise: i64,
    #[serde(default)]
    pub error_tickets_noise_total: i64,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct ModelDistribution {
    pub n: usize,
    pub median: Option<f64>,
    pub p90: Option<f64>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct ModelComparisonTicket {
    pub slug: String,
    pub first_dispatch_at: Option<String>,
    pub landed_at: String,
    pub turnaround_seconds: Option<f64>,
    pub active_seconds: Option<f64>,
    pub waiting_seconds: Option<f64>,
    pub review_rounds: Option<i64>,
    pub changes_requested: bool,
    pub reviewer_timeout: bool,
    pub requested_models: Vec<String>,
    pub observed_models: Vec<String>,
    pub turns: usize,
    pub turns_without_model: usize,
    pub turns_with_tokens: usize,
    pub total_tokens: Option<i64>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct ModelComparison {
    pub board_id: i64,
    pub task_category: String,
    pub harness: Option<String>,
    pub observed_model: Option<String>,
    pub mixed_model: bool,
    pub mixed_harness: bool,
    pub small_sample: bool,
    pub sample_size: usize,
    pub missing_turn_evidence_tickets: usize,
    pub incomplete_model_tickets: usize,
    pub incomplete_token_tickets: usize,
    pub reviewed_tickets: usize,
    pub reviewer_timeouts: usize,
    pub changes_requested: usize,
    pub token_tickets: usize,
    pub tokens_per_landed_ticket: Option<f64>,
    pub turnaround_seconds: ModelDistribution,
    pub active_seconds: ModelDistribution,
    pub waiting_seconds: ModelDistribution,
    pub review_rounds: ModelDistribution,
    pub tickets: Vec<ModelComparisonTicket>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct ModelEfficiency {
    pub landed_tickets: usize,
    pub tickets_with_turn_evidence: usize,
    pub mixed_model_tickets: usize,
    pub unfinished_tickets: usize,
    pub comparisons: Option<Vec<ModelComparison>>,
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
    #[serde(default)]
    pub model_efficiency: ModelEfficiency,
    #[serde(default)]
    pub workforce: InsightsWorkforce,
    #[serde(default)]
    pub reliability: InsightsReliability,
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

/// Formats a per-hour rate without trailing zeros (`2`, `0.5`, `1.25`).
pub fn format_rate(per_hour: f64) -> String {
    if !per_hour.is_finite() {
        return "—".to_string();
    }
    let s = format!("{per_hour:.2}");
    let trimmed = s.trim_end_matches('0').trim_end_matches('.');
    if trimmed.is_empty() || trimmed == "-0" {
        "0".to_string()
    } else {
        trimmed.to_string()
    }
}
