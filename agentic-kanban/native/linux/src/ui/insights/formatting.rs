use super::INSIGHTS_WINDOWS;
use std::collections::BTreeMap;

use crate::api::{
    format_human_duration, format_percent, format_rate, InsightsWindow, ModelDistribution,
};

/// Short window label (`7d`, `24h`) used in "vs prev" captions.
pub(super) fn window_label(hours: i64) -> String {
    INSIGHTS_WINDOWS
        .iter()
        .find(|(_, h)| *h == hours)
        .map(|(label, _)| (*label).to_string())
        .unwrap_or_else(|| {
            if hours % 24 == 0 {
                format!("{}d", hours / 24)
            } else {
                format!("{hours}h")
            }
        })
}

/// Whether a KPI moving up is good news, bad news, or neither.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(super) enum Better {
    Up,
    Down,
}

/// How a period-over-period delta reads: improving, regressing or flat.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(super) enum DeltaTone {
    Good,
    Bad,
    Flat,
}

impl DeltaTone {
    pub(super) fn css_class(self) -> &'static str {
        match self {
            DeltaTone::Good => "insights-delta-good",
            DeltaTone::Bad => "insights-delta-bad",
            DeltaTone::Flat => "insights-delta-flat",
        }
    }

    fn from_change(change: f64, better: Better) -> Self {
        if change.abs() < 1e-9 {
            DeltaTone::Flat
        } else if (change > 0.0) == (better == Better::Up) {
            DeltaTone::Good
        } else {
            DeltaTone::Bad
        }
    }
}

fn arrow(change: f64) -> &'static str {
    if change > 0.0 {
        "▲"
    } else if change < 0.0 {
        "▼"
    } else {
        "■"
    }
}

/// Count delta: percent change, or the raw difference when the previous
/// window was empty.
pub(super) fn count_delta(current: i64, previous: i64, better: Better) -> (String, DeltaTone) {
    let change = (current - previous) as f64;
    let tone = DeltaTone::from_change(change, better);
    let text = if previous > 0 {
        format!(
            "{} {:.0}%",
            arrow(change),
            (change / previous as f64 * 100.0).abs()
        )
    } else {
        format!("{} {}", arrow(change), (current - previous).abs())
    };
    (text, tone)
}

/// Rate delta in percentage points; None when either window has no sample.
pub(super) fn rate_delta(
    current: Option<f64>,
    previous: Option<f64>,
    better: Better,
) -> Option<(String, DeltaTone)> {
    let (current, previous) = (current?, previous?);
    let points = (current - previous) * 100.0;
    let rounded = points.round();
    Some((
        format!("{} {:.0} pts", arrow(rounded), rounded.abs()),
        DeltaTone::from_change(rounded, better),
    ))
}

/// Duration delta as a percent change; None when either side is missing.
pub(super) fn duration_delta(
    current: Option<f64>,
    previous: Option<f64>,
    better: Better,
) -> Option<(String, DeltaTone)> {
    let (current, previous) = (current?, previous.filter(|p| *p > 0.0)?);
    let pct = ((current - previous) / previous * 100.0).round();
    Some((
        format!("{} {:.0}%", arrow(pct), pct.abs()),
        DeltaTone::from_change(pct, better),
    ))
}

pub(super) fn ratio(numerator: i64, denominator: i64) -> Option<f64> {
    (denominator > 0).then(|| numerator as f64 / denominator as f64)
}

pub(super) fn join_models(models: &[String]) -> String {
    if models.is_empty() {
        "—".into()
    } else {
        models.join(", ")
    }
}

pub(super) fn model_duration(seconds: Option<f64>) -> String {
    seconds.map_or_else(|| "—".into(), format_human_duration)
}

pub(super) fn format_tokens_per_landed_ticket(value: Option<f64>) -> String {
    let Some(value) = value else {
        return "—".into();
    };
    let rounded = value.round() as i64;
    let digits = rounded.unsigned_abs().to_string();
    let mut out = String::with_capacity(digits.len() + digits.len() / 3 + 1);
    if rounded < 0 {
        out.push('-');
    }
    for (i, ch) in digits.chars().enumerate() {
        if i > 0 && (digits.len() - i).is_multiple_of(3) {
            out.push(',');
        }
        out.push(ch);
    }
    out
}

pub(super) fn distribution_text(d: &ModelDistribution, render: fn(f64) -> String) -> String {
    let fmt = |v: Option<f64>| v.map_or_else(|| "—".into(), render);
    format!("{} / {} (n={})", fmt(d.median), fmt(d.p90), d.n)
}

pub(super) fn window_scope_text(window: &InsightsWindow, filtered: bool) -> String {
    if window.scope == "server"
        || (window.scope.is_empty() && window.board_id.is_none() && window.board_ids.is_empty())
    {
        "server-wide view".to_string()
    } else if filtered {
        String::new()
    } else {
        "visible projects".to_string()
    }
}

pub(super) fn median_sample_text(seconds: Option<f64>, n: i64) -> String {
    match seconds {
        Some(seconds) => format!("{} (n={})", format_human_duration(seconds), n),
        None => "—".to_string(),
    }
}

pub(super) fn series_data(series: &BTreeMap<String, i64>) -> Vec<(String, i64)> {
    series
        .iter()
        .map(|(day, count)| (day.clone(), *count))
        .collect()
}

pub(super) fn format_rate_with_n(rate: Option<f64>, numerator: i64, denominator: i64) -> String {
    match rate {
        Some(rate) => format!(
            "{} ({}/{})",
            format_percent(rate * 100.0),
            numerator,
            denominator
        ),
        None => format!("— ({}/{})", numerator, denominator),
    }
}

pub(super) fn format_rounds_per_ticket(rate: Option<f64>, rounds: i64, tickets: i64) -> String {
    match rate {
        Some(rate) => format!(
            "{} ({} rounds / {} tickets)",
            format_rate(rate),
            rounds,
            tickets
        ),
        None => format!("— ({} rounds / {} tickets)", rounds, tickets),
    }
}

pub(super) fn format_median_with_n(seconds: Option<f64>, n: i64) -> String {
    match seconds {
        Some(seconds) => format!("{} (n={})", format_human_duration(seconds), n),
        None => format!("— (n={})", n),
    }
}

pub(super) fn format_exception_value(metric: &str, value: f64) -> String {
    if metric.ends_with("_rate") {
        format_percent(value * 100.0)
    } else if metric.ends_with("_seconds") {
        format_human_duration(value)
    } else {
        format_rate(value)
    }
}
