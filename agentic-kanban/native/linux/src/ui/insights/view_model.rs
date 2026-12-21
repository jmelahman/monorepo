//! Pure derivations behind the Insights page: the five headline numbers and
//! the data of its five charts. The web client mirrors this module in
//! `web/src/components/insights/insightsModel.ts`; both are tested against
//! `tests/fixtures/insights-redesign.json` so ordering, colors, rounding and
//! legend text stay identical.

use crate::api::{
    format_human_duration, harness_short_label, InsightsHarnessChurnBucket,
    InsightsHarnessQualityRow, InsightsResponse, InsightsVersionControlRow,
};
use crate::ticket_view::parse_rfc3339_unix;
use serde::Serialize;
use std::collections::BTreeMap;

/// Breakdown identity for several known harnesses or models.
pub const MIXED: &str = "Mixed";
/// Breakdown identity for missing evidence.
pub const UNKNOWN: &str = "Unknown";

/// Categorical colors, assigned to known identities in display order.
pub const PALETTE: [&str; 6] = [
    "#5b8def", "#f2a541", "#3fb68b", "#c774e8", "#e5646e", "#46b8d0",
];
pub const MIXED_COLOR: &str = "#8a8a93";
pub const UNKNOWN_COLOR: &str = "#4a4a52";

/// Below this logical width KPIs wrap and charts stack in reading order.
pub const NARROW_WIDTH: i32 = 900;

const WEEK_SECONDS: f64 = 168.0 * 3600.0;
/// Rates and medians with fewer samples than this stay neutral.
const MIN_TONED_SAMPLE: i64 = 10;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Tone {
    Neutral,
    Good,
    Bad,
}

impl Tone {
    pub fn status(self) -> &'static str {
        match self {
            Tone::Neutral => "",
            Tone::Good => "on target",
            Tone::Bad => "check",
        }
    }

    pub fn css_class(self) -> &'static str {
        match self {
            Tone::Neutral => "insights-tone-neutral",
            Tone::Good => "insights-tone-good",
            Tone::Bad => "insights-tone-bad",
        }
    }
}

#[derive(Clone, Debug, PartialEq)]
pub struct Kpi {
    pub label: &'static str,
    pub value: String,
    pub caption: String,
    pub tone: Tone,
}

fn count_word(n: i64, singular: &str, plural: &str) -> String {
    format!("{n} {}", if n == 1 { singular } else { plural })
}

fn percent(n: i64, d: i64) -> Option<f64> {
    (d > 0).then(|| 100.0 * n as f64 / d as f64)
}

fn percent_text(p: Option<f64>) -> String {
    p.map_or("—".to_string(), |p| format!("{}%", p.round() as i64))
}

/// Tone for a rate where lower is better: good below `good`, bad at or above
/// `bad`, neutral between or under the minimum sample.
fn lower_is_better(p: Option<f64>, n: i64, good: f64, bad: f64) -> Tone {
    match p {
        Some(p) if n >= MIN_TONED_SAMPLE && p < good => Tone::Good,
        Some(p) if n >= MIN_TONED_SAMPLE && p >= bad => Tone::Bad,
        _ => Tone::Neutral,
    }
}

/// The four headline numbers, left to right.
pub fn kpis(resp: &InsightsResponse) -> Vec<Kpi> {
    let t = &resp.throughput;
    let e = &resp.efficiency;
    let cycle_tone = match t.median_doing_to_done_seconds {
        Some(s) if t.doing_to_done_tickets >= MIN_TONED_SAMPLE && s <= 1800.0 => Tone::Good,
        Some(s) if t.doing_to_done_tickets >= MIN_TONED_SAMPLE && s > 3600.0 => Tone::Bad,
        _ => Tone::Neutral,
    };
    let lgtm = percent(e.first_pass_lgtm_tickets, e.landed_tickets);
    let lgtm_tone = match lgtm {
        Some(p) if e.landed_tickets >= MIN_TONED_SAMPLE && p >= 70.0 => Tone::Good,
        Some(p) if e.landed_tickets >= MIN_TONED_SAMPLE && p < 50.0 => Tone::Bad,
        _ => Tone::Neutral,
    };
    let timeouts = percent(e.timeout_tickets, e.landed_tickets);
    vec![
        Kpi {
            label: "Done",
            value: t.done_tickets.to_string(),
            caption: "tickets".to_string(),
            tone: Tone::Neutral,
        },
        Kpi {
            label: "Doing → Done",
            value: t
                .median_doing_to_done_seconds
                .map_or("—".to_string(), format_human_duration),
            caption: format!(
                "median · {}",
                count_word(t.doing_to_done_tickets, "ticket", "tickets")
            ),
            tone: cycle_tone,
        },
        Kpi {
            label: "First-pass LGTM",
            value: percent_text(lgtm),
            caption: format!("{}/{} landed", e.first_pass_lgtm_tickets, e.landed_tickets),
            tone: lgtm_tone,
        },
        Kpi {
            label: "Timed out",
            value: percent_text(timeouts),
            caption: format!("{}/{} landed", e.timeout_tickets, e.landed_tickets),
            tone: lower_is_better(timeouts, e.landed_tickets, 5.0, 10.0),
        },
    ]
}

/// One reconciled day (or week) of Done tickets split by harness, in
/// [`harness_order`].
#[derive(Clone, Debug, PartialEq)]
pub struct DailyColumn {
    pub start: String,
    pub total: i64,
    /// The window starts or ends inside this bucket.
    pub partial: bool,
    pub segments: Vec<(String, i64)>,
}

#[derive(Clone, Debug, PartialEq)]
pub struct Daily {
    /// `"day"`, or `"week"` when the window is charted in trend buckets.
    pub bucket: &'static str,
    pub columns: Vec<DailyColumn>,
}

/// One donut slice and its legend line.
#[derive(Clone, Debug, PartialEq)]
pub struct Slice {
    pub id: String,
    pub label: String,
    pub count: i64,
    pub legend: String,
    pub color: String,
}

#[derive(Clone, Debug, PartialEq)]
pub struct Donut {
    pub total: i64,
    pub slices: Vec<Slice>,
}

/// Reconciled breakdown rows: (bucket start, harness, model, count). The
/// server leaves out Done tickets it cannot attribute to a harness, so each
/// bucket's total is what its rows add up to and `unattributed` counts the
/// rest.
struct Reconciled {
    bucket: &'static str,
    buckets: Vec<(String, i64, bool)>,
    rows: Vec<(String, String, String, i64)>,
    unattributed: i64,
}

fn starts_at_midnight(ts: &str) -> bool {
    ts.get(11..19).is_some_and(|t| t == "00:00:00")
}

fn reconcile(resp: &InsightsResponse) -> Reconciled {
    let t = &resp.throughput;
    let weekly = resp.trends.bucket == "week" && !resp.trends.buckets.is_empty();
    let mut buckets: Vec<(String, i64, bool)> = if weekly {
        resp.trends
            .buckets
            .iter()
            .map(|b| (b.start.clone(), b.done_tickets, b.days < 7))
            .collect()
    } else if !t.done_tickets_per_day.is_empty() {
        t.done_tickets_per_day
            .iter()
            .map(|(d, n)| (d.clone(), *n, false))
            .collect()
    } else {
        let mut days = BTreeMap::new();
        for r in &t.done_breakdown {
            *days.entry(r.day_utc.clone()).or_insert(0) += r.count;
        }
        days.into_iter().map(|(d, n)| (d, n, false)).collect()
    };
    if let Some(first) = buckets.first_mut() {
        first.2 |= !starts_at_midnight(&resp.window.since);
    }
    if let Some(last) = buckets.last_mut() {
        last.2 = true;
    }
    let index_of = |day: &str| -> Option<usize> {
        buckets
            .iter()
            .rposition(|(start, _, _)| start.as_str() <= day)
            .filter(|_| weekly || buckets.iter().any(|(s, _, _)| s == day))
    };
    let mut rows = Vec::new();
    let mut sums = vec![0_i64; buckets.len()];
    for r in &t.done_breakdown {
        let Some(i) = index_of(&r.day_utc) else {
            continue;
        };
        sums[i] += r.count;
        rows.push((
            buckets[i].0.clone(),
            r.harness.clone(),
            r.observed_model.clone(),
            r.count,
        ));
    }
    let mut unattributed = 0;
    for (i, bucket) in buckets.iter_mut().enumerate() {
        unattributed += (bucket.1 - sums[i]).max(0);
        bucket.1 = sums[i];
    }
    Reconciled {
        bucket: if weekly { "week" } else { "day" },
        buckets,
        rows,
        unattributed,
    }
}

/// Done tickets left out of the harness charts for lack of a known harness.
pub fn unattributed_done(resp: &InsightsResponse) -> i64 {
    reconcile(resp).unattributed
}

/// Orders identities by descending count, then ID, with Mixed and Unknown
/// last, and pairs each with its color.
fn ordered(counts: &BTreeMap<String, i64>) -> Vec<(String, i64, String)> {
    let mut known: Vec<(&String, &i64)> = counts
        .iter()
        .filter(|(id, _)| id.as_str() != MIXED && id.as_str() != UNKNOWN)
        .collect();
    known.sort_by(|a, b| b.1.cmp(a.1).then_with(|| a.0.cmp(b.0)));
    let mut out: Vec<(String, i64, String)> = known
        .into_iter()
        .enumerate()
        .map(|(i, (id, n))| (id.clone(), *n, PALETTE[i % PALETTE.len()].to_string()))
        .collect();
    for (id, color) in [(MIXED, MIXED_COLOR), (UNKNOWN, UNKNOWN_COLOR)] {
        if let Some(n) = counts.get(id) {
            out.push((id.to_string(), *n, color.to_string()));
        }
    }
    out
}

fn harness_label(id: &str) -> String {
    if id == MIXED || id == UNKNOWN {
        id.to_string()
    } else {
        harness_short_label(id, id)
    }
}

fn donut(counts: &BTreeMap<String, i64>, label: fn(&str) -> String) -> Donut {
    let total: i64 = counts.values().sum();
    let slices = ordered(counts)
        .into_iter()
        .filter(|(_, n, _)| *n > 0)
        .map(|(id, count, color)| {
            let label = label(&id);
            let share = percent_text(percent(count, total));
            Slice {
                legend: format!("{label}  {count} · {share}"),
                id,
                label,
                count,
                color,
            }
        })
        .collect();
    Donut { total, slices }
}

fn counts_by(
    rows: &[(String, String, String, i64)],
    pick: fn(&(String, String, String, i64)) -> &String,
) -> BTreeMap<String, i64> {
    let mut counts = BTreeMap::new();
    for row in rows {
        *counts.entry(pick(row).clone()).or_insert(0) += row.3;
    }
    counts
}

/// Done by worker harness, for the donut and the stacked columns' order.
pub fn harness_donut(resp: &InsightsResponse) -> Donut {
    donut(&counts_by(&reconcile(resp).rows, |r| &r.1), harness_label)
}

/// Done by observed model.
pub fn model_donut(resp: &InsightsResponse) -> Donut {
    donut(&counts_by(&reconcile(resp).rows, |r| &r.2), str::to_string)
}

/// The model split is offered only when at least 80% of Done tickets are
/// attributed to a single observed model.
pub fn model_split_available(resp: &InsightsResponse) -> bool {
    let counts = counts_by(&reconcile(resp).rows, |r| &r.2);
    let total: i64 = counts.values().sum();
    let known: i64 = counts
        .iter()
        .filter(|(id, _)| id.as_str() != MIXED && id.as_str() != UNKNOWN)
        .map(|(_, n)| n)
        .sum();
    total > 0 && known * 5 >= total * 4
}

/// Stacked Done columns per day (or per week for long windows), segments in
/// the donut's harness order.
pub fn daily(resp: &InsightsResponse) -> Daily {
    let rec = reconcile(resp);
    let order: Vec<String> = ordered(&counts_by(&rec.rows, |r| &r.1))
        .into_iter()
        .map(|(id, _, _)| id)
        .collect();
    let columns = rec
        .buckets
        .iter()
        .map(|(start, total, partial)| {
            let segments = order
                .iter()
                .filter_map(|h| {
                    let n: i64 = rec
                        .rows
                        .iter()
                        .filter(|r| &r.0 == start && &r.1 == h)
                        .map(|r| r.3)
                        .sum();
                    (n > 0).then(|| (h.clone(), n))
                })
                .collect();
            DailyColumn {
                start: start.clone(),
                total: *total,
                partial: *partial,
                segments,
            }
        })
        .collect();
    Daily {
        bucket: rec.bucket,
        columns,
    }
}

/// Color of a harness in the donut and stacked columns.
pub fn harness_colors(resp: &InsightsResponse) -> BTreeMap<String, String> {
    harness_donut(resp)
        .slices
        .into_iter()
        .map(|s| (s.id, s.color))
        .collect()
}

#[derive(Clone, Debug, PartialEq)]
pub struct Stage {
    pub label: &'static str,
    pub seconds: Option<f64>,
    pub text: String,
}

/// Independent stage medians; each has its own landed sample.
pub fn stages(resp: &InsightsResponse) -> Vec<Stage> {
    let e = &resp.efficiency;
    [
        (
            "Doing → Review",
            e.median_doing_to_review_seconds,
            e.doing_to_review_tickets,
        ),
        (
            "Review → Done",
            e.median_review_to_done_seconds,
            e.review_to_done_tickets,
        ),
    ]
    .into_iter()
    .map(|(label, seconds, n)| Stage {
        label,
        seconds,
        text: format!(
            "{} · {}",
            seconds.map_or("—".to_string(), format_human_duration),
            count_word(n, "ticket", "tickets")
        ),
    })
    .collect()
}

#[derive(Clone, Debug, PartialEq)]
pub struct ReviewSegment {
    pub label: &'static str,
    pub count: i64,
    pub text: String,
    pub color: &'static str,
}

#[derive(Clone, Debug, PartialEq)]
pub struct Review {
    pub caption: String,
    pub segments: Vec<ReviewSegment>,
}

/// Auto-review round outcomes as one 100% bar, timeouts apart from other
/// errors, leaving out outcomes with no rounds; None without rounds.
pub fn review(resp: &InsightsResponse) -> Option<Review> {
    let q = &resp.quality_loop;
    if q.auto_review_rounds <= 0 {
        return None;
    }
    let segments = [
        ("LGTM", q.auto_review_lgtm, "#3fb68b"),
        ("Changes needed", q.auto_review_changes_needed, "#f2a541"),
        ("Timed out", q.auto_review_timeouts, "#c774e8"),
        (
            "Error",
            (q.auto_review_errors - q.auto_review_timeouts).max(0),
            "#e5646e",
        ),
    ]
    .into_iter()
    .filter(|&(_, count, _)| count > 0)
    .map(|(label, count, color)| ReviewSegment {
        label,
        count,
        text: format!(
            "{label} {count} · {}",
            percent_text(percent(count, q.auto_review_rounds))
        ),
        color,
    })
    .collect();
    Some(Review {
        caption: format!("{} rounds", q.auto_review_rounds),
        segments,
    })
}

#[derive(Clone, Debug, PartialEq)]
pub struct Quota {
    pub label: String,
    pub used: f64,
    /// Elapsed share of the seven-day quota week, when its reset is valid.
    pub elapsed: Option<f64>,
    pub text: String,
    /// Used is more than 10 points ahead of elapsed.
    pub ahead: bool,
    /// Reading is older than [`STALE_AFTER_SECONDS`] at report generation time.
    pub stale: bool,
}

/// Readings older than this are marked with their age instead of "now".
const STALE_AFTER_SECONDS: i64 = 30 * 60;

fn format_ago(seconds: i64) -> String {
    let s = seconds.max(0);
    if s < 60 {
        "just now".to_string()
    } else if s < 3600 {
        format!("{}m ago", (s as f64 / 60.0).round() as i64)
    } else {
        format!("{} ago", format_human_duration(s as f64))
    }
}

pub fn quota_note(rows: &[Quota]) -> &'static str {
    if rows.iter().any(|q| q.stale) {
        "machine-wide · old readings marked · tick = week elapsed"
    } else {
        "machine-wide · tick = week elapsed"
    }
}

/// Weekly quota bullets per provider: fill is used, tick is elapsed.
pub fn quota(resp: &InsightsResponse) -> Vec<Quota> {
    let generated = parse_rfc3339_unix(&resp.generated_at);
    resp.spend
        .harnesses
        .iter()
        .filter_map(|h| {
            let used = h.weekly_percent?;
            let remaining = generated
                .zip(h.weekly_resets_at.as_deref().and_then(parse_rfc3339_unix))
                .map(|(g, r)| (r - g) as f64)
                .filter(|r| *r > 0.0 && *r <= WEEK_SECONDS);
            let elapsed = remaining.map(|r| 100.0 * (1.0 - r / WEEK_SECONDS));
            let used_text = format!("{}% used", used.round() as i64);
            let age = generated
                .zip(h.last_seen_at.as_deref().and_then(parse_rfc3339_unix))
                .map(|(g, s)| g - s);
            let stale = age.is_some_and(|a| a > STALE_AFTER_SECONDS);
            let age_suffix = match age {
                Some(a) if stale => format!(" · as of {}", format_ago(a)),
                _ => String::new(),
            };
            let (text, ahead) = match elapsed {
                Some(el) => {
                    let diff = used - el;
                    let pp = diff.round() as i64;
                    let pace = if pp == 0 {
                        "on pace".to_string()
                    } else {
                        let abs_pp = pp.abs();
                        format!(
                            "{} {}",
                            count_word(abs_pp, "point", "points"),
                            if pp > 0 { "ahead" } else { "behind" }
                        )
                    };
                    (
                        format!(
                            "{used_text} · {}% elapsed · {pace}{age_suffix}",
                            el.round() as i64
                        ),
                        diff > 10.0,
                    )
                }
                None => (format!("{used_text} · pace unavailable{age_suffix}"), false),
            };
            Some(Quota {
                label: h.display_label(),
                used,
                elapsed,
                text,
                ahead,
                stale,
            })
        })
        .collect()
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct HarnessQualityBucket {
    pub tickets: i64,
    pub review_churn: i64,
    pub churned_tickets: i64,
    pub first_pass_tickets: i64,
    pub first_pass_rate: Option<f64>,
    pub text: String,
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct HarnessQualityBuckets {
    pub small: HarnessQualityBucket,
    pub medium: HarnessQualityBucket,
    pub large: HarnessQualityBucket,
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct HarnessQualityRow {
    pub id: String,
    pub harness: String,
    pub model: String,
    pub label: String,
    pub depth: i32,
    pub small_sample: bool,
    pub landed: i64,
    pub abandoned: i64,
    pub reopened: i64,
    pub review_churn: i64,
    pub churned: i64,
    pub first_pass_count: i64,
    pub first_pass_rate: Option<f64>,
    pub first_pass_text: String,
    pub post_land_defects: Option<i64>,
    pub time_to_land_seconds: Option<f64>,
    pub time_to_land_n: i64,
    pub time_to_land_text: String,
    pub active_seconds: Option<f64>,
    pub active_n: i64,
    pub active_text: String,
    pub tokens_per_landed_ticket: Option<f64>,
    pub token_tickets: i64,
    pub token_coverage: Option<f64>,
    pub tokens_text: String,
    pub median_diff_lines: Option<f64>,
    pub median_diff_files: Option<f64>,
    pub diff_size_tickets: i64,
    pub size_text: String,
    pub churn_by_size: HarnessQualityBuckets,
    pub churn_by_size_text: String,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum QualitySortKey {
    Label,
    Landed,
    Abandoned,
    Churn,
    FirstPass,
    TimeToLand,
    Active,
    Size,
    SizeChurn,
    Tokens,
    Defects,
}

impl QualitySortKey {
    pub const ALL: [QualitySortKey; 11] = [
        QualitySortKey::Label,
        QualitySortKey::Landed,
        QualitySortKey::Abandoned,
        QualitySortKey::Churn,
        QualitySortKey::FirstPass,
        QualitySortKey::TimeToLand,
        QualitySortKey::Active,
        QualitySortKey::Size,
        QualitySortKey::SizeChurn,
        QualitySortKey::Tokens,
        QualitySortKey::Defects,
    ];

    pub fn label(self) -> &'static str {
        match self {
            QualitySortKey::Label => "Harness / model",
            QualitySortKey::Landed => "Landed",
            QualitySortKey::Abandoned => "Abandoned / Reopened",
            QualitySortKey::Churn => "Churn",
            QualitySortKey::FirstPass => "First-pass",
            QualitySortKey::TimeToLand => "Time to land",
            QualitySortKey::Active => "Active",
            QualitySortKey::Size => "Size / ticket",
            QualitySortKey::SizeChurn => "Churn by size",
            QualitySortKey::Tokens => "Tokens / landed",
            QualitySortKey::Defects => "Post-land defects",
        }
    }

    pub fn title(self) -> &'static str {
        match self {
            QualitySortKey::Label => "Harness, with known observed models nested underneath",
            QualitySortKey::Landed => "Landed tickets in the window",
            QualitySortKey::Abandoned => {
                "Archived after work started without landing / landed then moved out of Done"
            }
            QualitySortKey::Churn => {
                "Send-backs (auto-review CHANGES NEEDED + director send-backs) · churned tickets"
            }
            QualitySortKey::FirstPass => "Landed with zero send-backs",
            QualitySortKey::TimeToLand => "First dispatch or Doing start to landing, median",
            QualitySortKey::Active => {
                "Median observed worker turn time; unavailable without turn evidence"
            }
            QualitySortKey::Size => "Median landed diff lines / files",
            QualitySortKey::SizeChurn => "S ≤100 lines · M ≤500 · L >500: tickets and send-backs",
            QualitySortKey::Tokens => "Known turn tokens per landed ticket · covered tickets",
            QualitySortKey::Defects => "Not tracked yet; shown as — rather than guessed",
        }
    }

    pub fn default_desc(self) -> bool {
        !matches!(
            self,
            QualitySortKey::Label
                | QualitySortKey::TimeToLand
                | QualitySortKey::Active
                | QualitySortKey::Size
        )
    }
}

fn opt_f64_order(a: Option<f64>, b: Option<f64>, desc: bool) -> std::cmp::Ordering {
    use std::cmp::Ordering;
    match (a, b) {
        (None, None) => Ordering::Equal,
        (None, Some(_)) => Ordering::Greater,
        (Some(_), None) => Ordering::Less,
        (Some(x), Some(y)) => {
            let ord = x.partial_cmp(&y).unwrap_or(Ordering::Equal);
            if desc {
                ord.reverse()
            } else {
                ord
            }
        }
    }
}

fn opt_i64_order(a: Option<i64>, b: Option<i64>, desc: bool) -> std::cmp::Ordering {
    use std::cmp::Ordering;
    match (a, b) {
        (None, None) => Ordering::Equal,
        (None, Some(_)) => Ordering::Greater,
        (Some(_), None) => Ordering::Less,
        (Some(x), Some(y)) => {
            if desc {
                y.cmp(&x)
            } else {
                x.cmp(&y)
            }
        }
    }
}

fn scalar_order<T: Ord>(a: T, b: T, desc: bool) -> std::cmp::Ordering {
    if desc {
        b.cmp(&a)
    } else {
        a.cmp(&b)
    }
}

fn compare_quality_rows(
    a: &HarnessQualityRow,
    b: &HarnessQualityRow,
    key: QualitySortKey,
    desc: bool,
) -> std::cmp::Ordering {
    use std::cmp::Ordering;
    match key {
        QualitySortKey::Label => scalar_order(a.label.to_lowercase(), b.label.to_lowercase(), desc),
        QualitySortKey::Landed => scalar_order(a.landed, b.landed, desc),
        QualitySortKey::Abandoned => {
            match (a.abandoned, a.reopened).cmp(&(b.abandoned, b.reopened)) {
                Ordering::Equal => Ordering::Equal,
                other => {
                    if desc {
                        other.reverse()
                    } else {
                        other
                    }
                }
            }
        }
        QualitySortKey::Churn => {
            match (a.review_churn, a.churned).cmp(&(b.review_churn, b.churned)) {
                Ordering::Equal => Ordering::Equal,
                other => {
                    if desc {
                        other.reverse()
                    } else {
                        other
                    }
                }
            }
        }
        QualitySortKey::FirstPass => opt_f64_order(a.first_pass_rate, b.first_pass_rate, desc),
        QualitySortKey::TimeToLand => {
            opt_f64_order(a.time_to_land_seconds, b.time_to_land_seconds, desc)
        }
        QualitySortKey::Active => opt_f64_order(a.active_seconds, b.active_seconds, desc),
        QualitySortKey::Size => opt_f64_order(a.median_diff_lines, b.median_diff_lines, desc),
        QualitySortKey::SizeChurn => {
            let totals = |r: &HarnessQualityRow| {
                let b = &r.churn_by_size;
                (
                    b.small.review_churn + b.medium.review_churn + b.large.review_churn,
                    b.small.tickets + b.medium.tickets + b.large.tickets,
                )
            };
            scalar_order(totals(a), totals(b), desc)
        }
        QualitySortKey::Tokens => {
            opt_f64_order(a.tokens_per_landed_ticket, b.tokens_per_landed_ticket, desc)
        }
        QualitySortKey::Defects => opt_i64_order(a.post_land_defects, b.post_land_defects, desc),
    }
}

/// Sorts parent harness rows by one metric, keeping each harness's nested
/// model rows adjacent and sorted among themselves by the same metric.
pub fn sort_harness_quality_rows(rows: &mut [HarnessQualityRow], key: QualitySortKey, desc: bool) {
    let mut groups: Vec<Vec<HarnessQualityRow>> = Vec::new();
    for row in rows.iter().cloned() {
        if row.depth == 0 || groups.is_empty() {
            groups.push(vec![row]);
        } else if let Some(group) = groups.last_mut() {
            group.push(row);
        }
    }
    for group in &mut groups {
        if group.len() > 1 {
            group[1..].sort_by(|a, b| compare_quality_rows(a, b, key, desc));
        }
    }
    groups.sort_by(|a, b| compare_quality_rows(&a[0], &b[0], key, desc));
    for (slot, row) in rows.iter_mut().zip(groups.into_iter().flatten()) {
        *slot = row;
    }
}

pub fn format_token_count(n: f64) -> String {
    if !n.is_finite() || n < 0.0 {
        return "—".to_string();
    }
    if n >= 1_000_000.0 {
        let scaled = (n / 10_000.0).round() as i64;
        format!("{}.{:02}M", scaled / 100, scaled % 100)
    } else if n >= 1000.0 {
        let scaled = (n / 100.0).round() as i64;
        format!("{}.{}K", scaled / 10, scaled % 10)
    } else {
        format!("{}", n.round() as i64)
    }
}

fn quality_bucket(raw: &InsightsHarnessChurnBucket) -> HarnessQualityBucket {
    let tickets = raw.tickets;
    let first_pass = raw.first_pass_tickets;
    HarnessQualityBucket {
        tickets,
        review_churn: raw.review_churn,
        churned_tickets: raw.churned_tickets,
        first_pass_tickets: first_pass,
        first_pass_rate: (tickets > 0).then(|| first_pass as f64 / tickets as f64),
        text: format!(
            "{}, {}",
            count_word(tickets, "ticket", "tickets"),
            count_word(raw.review_churn, "send-back", "send-backs")
        ),
    }
}

fn duration_text(seconds: Option<f64>) -> String {
    seconds.map_or("—".to_string(), format_human_duration)
}

fn quality_row(
    raw: &InsightsHarnessQualityRow,
    observed_model: &str,
    depth: i32,
) -> HarnessQualityRow {
    let harness = raw.harness.as_str();
    let model = if depth == 0 { "" } else { observed_model };
    let label = if depth == 0 {
        if harness == MIXED || harness == UNKNOWN {
            harness.to_string()
        } else {
            harness_short_label(harness, harness)
        }
    } else {
        model.to_string()
    };
    let landed = raw.landed_tickets;
    let first_pass = raw.first_pass_tickets;
    let first_pass_rate = (landed > 0).then(|| first_pass as f64 / landed as f64);
    let first_pass_text = if landed > 0 {
        format!(
            "{}%",
            ((100.0 * first_pass as f64) / landed as f64).round() as i64
        )
    } else {
        "—".to_string()
    };
    let time_seconds = raw.median_time_to_land_seconds;
    let active_seconds = raw.median_active_seconds;
    let tokens_per = raw.tokens_per_landed_ticket;
    let tokens_text = tokens_per.map_or("—".to_string(), format_token_count);
    let lines = raw.median_diff_lines;
    let files = raw.median_diff_files;
    let size_text = lines.map_or("—".to_string(), |l| {
        format!(
            "{} / {}",
            count_word(l.round() as i64, "line", "lines"),
            count_word(files.unwrap_or(0.0).round() as i64, "file", "files")
        )
    });
    let small = quality_bucket(&raw.churn_by_size.small);
    let medium = quality_bucket(&raw.churn_by_size.medium);
    let large = quality_bucket(&raw.churn_by_size.large);
    let size_parts: Vec<String> = [("S", &small), ("M", &medium), ("L", &large)]
        .into_iter()
        .filter(|(_, b)| b.tickets > 0 || b.review_churn > 0)
        .map(|(name, b)| format!("{name} {}", b.text))
        .collect();
    let churn_by_size_text = if size_parts.is_empty() {
        "—".to_string()
    } else {
        size_parts.join(" · ")
    };
    HarnessQualityRow {
        id: if depth == 0 {
            harness.to_string()
        } else {
            format!("{harness}/{model}")
        },
        harness: harness.to_string(),
        model: model.to_string(),
        label,
        depth,
        small_sample: raw.small_sample,
        landed,
        abandoned: raw.abandoned_tickets,
        reopened: raw.reopened_tickets,
        review_churn: raw.review_churn,
        churned: raw.churned_tickets,
        first_pass_count: first_pass,
        first_pass_rate,
        first_pass_text,
        post_land_defects: raw.post_land_defects,
        time_to_land_seconds: time_seconds,
        time_to_land_n: raw.time_to_land_tickets,
        time_to_land_text: duration_text(time_seconds),
        active_seconds,
        active_n: raw.active_time_tickets,
        active_text: duration_text(active_seconds),
        tokens_per_landed_ticket: tokens_per,
        token_tickets: raw.token_tickets,
        token_coverage: raw.token_coverage,
        tokens_text,
        median_diff_lines: lines,
        median_diff_files: files,
        diff_size_tickets: raw.diff_size_tickets,
        size_text,
        churn_by_size: HarnessQualityBuckets {
            small,
            medium,
            large,
        },
        churn_by_size_text,
    }
}

fn quality_row_is_zero(raw: &InsightsHarnessQualityRow) -> bool {
    let b = &raw.churn_by_size;
    raw.landed_tickets == 0
        && raw.abandoned_tickets == 0
        && raw.reopened_tickets == 0
        && raw.review_churn == 0
        && raw.churned_tickets == 0
        && raw.first_pass_tickets == 0
        && raw.post_land_defects.is_none()
        && raw.time_to_land_tickets == 0
        && raw.median_time_to_land_seconds.is_none()
        && raw.active_time_tickets == 0
        && raw.median_active_seconds.is_none()
        && raw.token_tickets == 0
        && raw.tokens_per_landed_ticket.is_none()
        && raw.diff_size_tickets == 0
        && raw.median_diff_lines.is_none()
        && [&b.small, &b.medium, &b.large]
            .into_iter()
            .all(|x| x.tickets == 0 && x.review_churn == 0 && x.churned_tickets == 0)
}

/// Churn cell text with its units spelled out.
pub fn quality_churn_text(row: &HarnessQualityRow) -> String {
    format!(
        "{} · {}",
        count_word(row.review_churn, "send-back", "send-backs"),
        count_word(row.churned, "ticket", "tickets")
    )
}

/// Per-harness rows with nested known-model rows, in server order.
pub fn harness_quality_rows(resp: &InsightsResponse) -> Vec<HarnessQualityRow> {
    let mut rows = Vec::new();
    for h in &resp.harness_quality.harnesses {
        if quality_row_is_zero(h) {
            continue;
        }
        rows.push(quality_row(h, "", 0));
        for m in &h.models {
            if quality_row_is_zero(m) {
                continue;
            }
            let observed = if m.observed_model.is_empty() {
                "Unknown"
            } else {
                m.observed_model.as_str()
            };
            rows.push(quality_row(m, observed, 1));
        }
    }
    rows
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct VersionControlRow {
    pub id: String,
    pub harness: String,
    pub model: String,
    pub label: String,
    pub depth: i32,
    pub small_sample: bool,
    pub landed_tickets: i64,
    pub commits: i64,
    pub files: i64,
    pub lines_added: i64,
    pub lines_removed: i64,
    pub test_lines_added: i64,
    pub test_lines_removed: i64,
    pub non_test_lines_added: i64,
    pub non_test_lines_removed: i64,
    pub lines_text: String,
    pub rework_rate: Option<f64>,
    pub rework_text: String,
    pub follow_up_tickets: i64,
    pub follow_up_rate: Option<f64>,
    pub follow_up_text: String,
    pub change_size_tickets: i64,
    pub median_change_lines: Option<f64>,
    pub median_change_files: Option<f64>,
    pub size_text: String,
}

fn version_control_row(
    raw: &InsightsVersionControlRow,
    observed_model: &str,
    depth: i32,
) -> VersionControlRow {
    let harness = raw.harness.as_str();
    let model = if depth == 0 { "" } else { observed_model };
    let label = if depth == 0 {
        if harness == MIXED || harness == UNKNOWN {
            harness.to_string()
        } else {
            harness_short_label(harness, harness)
        }
    } else {
        model.to_string()
    };
    let added = raw.lines_added;
    let removed = raw.lines_removed;
    let test_added = raw.test_lines_added;
    let test_removed = raw.test_lines_removed;
    let rework_text = raw.rework_rate.map_or("—".to_string(), |r| {
        format!(
            "{}% · {}/{}",
            (r * 100.0).round() as i64,
            raw.reworked_lines,
            raw.rework_added_lines
        )
    });
    let follow_text = raw.follow_up_fix_rate.map_or("—".to_string(), |r| {
        format!(
            "{}% · {}/{}",
            (r * 100.0).round() as i64,
            raw.follow_up_fix_tickets,
            raw.landed_tickets
        )
    });
    let lines = raw.median_change_lines;
    let files = raw.median_change_files;
    let size_text = lines.map_or("—".to_string(), |l| {
        format!(
            "{} / {} · {}",
            count_word(l.round() as i64, "line", "lines"),
            count_word(files.unwrap_or(0.0).round() as i64, "file", "files"),
            count_word(raw.change_size_tickets, "ticket", "tickets")
        )
    });
    VersionControlRow {
        id: if depth == 0 {
            harness.to_string()
        } else {
            format!("{harness}/{model}")
        },
        harness: harness.to_string(),
        model: model.to_string(),
        label,
        depth,
        small_sample: raw.small_sample,
        landed_tickets: raw.landed_tickets,
        commits: raw.landed_commits,
        files: raw.files_touched,
        lines_added: added,
        lines_removed: removed,
        test_lines_added: test_added,
        test_lines_removed: test_removed,
        non_test_lines_added: raw.non_test_lines_added,
        non_test_lines_removed: raw.non_test_lines_removed,
        lines_text: format!(
            "+{added}/-{removed} · non-test +{}/-{} · test +{test_added}/-{test_removed}",
            raw.non_test_lines_added, raw.non_test_lines_removed
        ),
        rework_rate: raw.rework_rate,
        rework_text,
        follow_up_tickets: raw.follow_up_fix_tickets,
        follow_up_rate: raw.follow_up_fix_rate,
        follow_up_text: follow_text,
        change_size_tickets: raw.change_size_tickets,
        median_change_lines: lines,
        median_change_files: files,
        size_text,
    }
}

fn version_control_row_is_zero(raw: &InsightsVersionControlRow) -> bool {
    raw.landed_commits == 0
        && raw.landed_tickets == 0
        && raw.files_touched == 0
        && raw.lines_added == 0
        && raw.lines_removed == 0
        && raw.reworked_lines == 0
        && raw.follow_up_fix_tickets == 0
        && raw.change_size_tickets == 0
}

/// Per-harness version-control rows with nested observed-model rows, in server order.
pub fn version_control_rows(resp: &InsightsResponse) -> Vec<VersionControlRow> {
    let mut rows = Vec::new();
    for h in &resp.version_control.harnesses {
        if version_control_row_is_zero(h) {
            continue;
        }
        rows.push(version_control_row(h, "", 0));
        for m in &h.models {
            if version_control_row_is_zero(m) {
                continue;
            }
            let observed = if m.observed_model.is_empty() {
                "Unknown"
            } else {
                m.observed_model.as_str()
            };
            rows.push(version_control_row(m, observed, 1));
        }
    }
    rows
}

/// Plain message in place of dash-only landed-ticket KPIs/tables.
pub fn no_landed_text(resp: &InsightsResponse) -> String {
    let hours = resp.window.hours;
    let span = if hours == 1 {
        "1 hour".to_string()
    } else if hours == 24 {
        "24 hours".to_string()
    } else if hours % 24 != 0 {
        format!("{hours} hours")
    } else {
        count_word(hours / 24, "day", "days")
    };
    format!("No tickets landed in {span}.")
}

/// KPI and chart columns for a logical width.
pub fn layout_columns(width: i32) -> (u32, u32) {
    if width >= NARROW_WIDTH {
        (4, 2)
    } else {
        (2, 1)
    }
}

/// True when nothing was finished, reviewed, landed or reported in the
/// window, so the page shows one message instead of empty charts.
pub fn report_is_empty(resp: &InsightsResponse) -> bool {
    resp.throughput.done_tickets == 0
        && resp.efficiency.landed_tickets == 0
        && resp.quality_loop.auto_review_rounds == 0
        && quota(resp).is_empty()
        && harness_quality_rows(resp).is_empty()
        && version_control_rows(resp).is_empty()
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::Value;

    const FIXTURE: &str = include_str!("../../../tests/fixtures/insights-redesign.json");

    fn fixture() -> (InsightsResponse, Value) {
        let v: Value = serde_json::from_str(FIXTURE).unwrap_or(Value::Null);
        let resp = serde_json::from_value(v["response"].clone()).unwrap_or_default();
        (resp, v["expected"].clone())
    }

    fn s(v: &Value) -> String {
        v.as_str().unwrap_or_default().to_string()
    }

    #[test]
    fn palette_matches_fixture() {
        let (_, ex) = fixture();
        let palette: Vec<String> = ex["palette"]
            .as_array()
            .map(|a| a.iter().map(s).collect())
            .unwrap_or_default();
        assert_eq!(palette, PALETTE.map(str::to_string).to_vec());
        assert_eq!(s(&ex["mixed_color"]), MIXED_COLOR);
        assert_eq!(s(&ex["unknown_color"]), UNKNOWN_COLOR);
    }

    #[test]
    fn kpis_match_fixture() {
        let (resp, ex) = fixture();
        let got: Vec<Value> = kpis(&resp)
            .iter()
            .map(|k| {
                serde_json::json!({
                    "label": k.label, "value": k.value, "caption": k.caption,
                    "tone": match k.tone { Tone::Neutral => "neutral", Tone::Good => "good", Tone::Bad => "bad" },
                    "status": k.tone.status(),
                })
            })
            .collect();
        assert_eq!(Value::Array(got), ex["kpis"]);
    }

    #[test]
    fn donuts_match_fixture() {
        let (resp, ex) = fixture();
        let d = harness_donut(&resp);
        let got = serde_json::json!({
            "total": d.total,
            "slices": d.slices.iter().map(|s| serde_json::json!({
                "id": s.id, "label": s.label, "count": s.count, "legend": s.legend, "color": s.color,
            })).collect::<Vec<_>>(),
        });
        assert_eq!(got, ex["harness_donut"]);
        assert_eq!(Value::from(unattributed_done(&resp)), ex["unattributed"]);
        assert_eq!(
            Value::Bool(model_split_available(&resp)),
            ex["model_split_available"]
        );
        let ids: Vec<Value> = model_donut(&resp)
            .slices
            .into_iter()
            .map(|s| Value::String(s.id))
            .collect();
        assert_eq!(Value::Array(ids), ex["model_donut_ids"]);
    }

    #[test]
    fn daily_matches_fixture_including_zero_days() {
        let (resp, ex) = fixture();
        let d = daily(&resp);
        let got = serde_json::json!({
            "bucket": d.bucket,
            "columns": d.columns.iter().map(|c| serde_json::json!({
                "start": c.start, "total": c.total, "partial": c.partial,
                "segments": c.segments.iter().map(|(h, n)| serde_json::json!([h, n])).collect::<Vec<_>>(),
            })).collect::<Vec<_>>(),
        });
        assert_eq!(got, ex["daily"]);
        let sum: i64 = d.columns.iter().map(|c| c.total).sum();
        assert_eq!(sum + unattributed_done(&resp), resp.throughput.done_tickets);
    }

    #[test]
    fn stages_review_and_quota_match_fixture() {
        let (resp, ex) = fixture();
        let got: Vec<Value> = stages(&resp)
            .iter()
            .map(
                |st| serde_json::json!({"label": st.label, "seconds": st.seconds, "text": st.text}),
            )
            .collect();
        assert_eq!(Value::Array(got), ex["stages"]);
        let r = review(&resp);
        let got = r.map(|r| serde_json::json!({
            "caption": r.caption,
            "segments": r.segments.iter().map(|s| serde_json::json!({"label": s.label, "count": s.count, "text": s.text, "color": s.color})).collect::<Vec<_>>(),
        }));
        assert_eq!(got, Some(ex["review"].clone()));
        let got: Vec<Value> = quota(&resp)
            .iter()
            .map(|q| serde_json::json!({"label": q.label, "used": q.used, "elapsed": q.elapsed, "text": q.text, "ahead": q.ahead, "stale": q.stale}))
            .collect();
        assert_eq!(Value::Array(got), ex["quota"]);
    }

    #[test]
    fn layouts_match_fixture_at_both_widths() {
        let (_, ex) = fixture();
        for l in ex["layouts"].as_array().cloned().unwrap_or_default() {
            let width = l["width"].as_i64().unwrap_or_default() as i32;
            let (kpi, chart) = layout_columns(width);
            assert_eq!(Value::from(kpi), l["kpi_columns"], "width {width}");
            assert_eq!(Value::from(chart), l["chart_columns"], "width {width}");
        }
    }

    #[test]
    fn empty_and_zero_denominators_show_dashes() {
        let resp = InsightsResponse::default();
        assert!(report_is_empty(&resp));
        let mut zero_quality_only = InsightsResponse::default();
        zero_quality_only
            .harness_quality
            .harnesses
            .push(InsightsHarnessQualityRow {
                harness: "opencode".to_string(),
                ..Default::default()
            });
        assert!(report_is_empty(&zero_quality_only));
        let mut quality_only = InsightsResponse::default();
        quality_only
            .harness_quality
            .harnesses
            .push(InsightsHarnessQualityRow {
                harness: "opencode".to_string(),
                landed_tickets: 1,
                ..Default::default()
            });
        assert!(!report_is_empty(&quality_only));
        let k = kpis(&resp);
        assert_eq!(k[1].value, "—");
        assert_eq!(k[2].value, "—");
        assert_eq!(k[3].value, "—");
        assert!(k.iter().all(|k| k.tone == Tone::Neutral));
        assert_eq!(review(&resp), None);
        assert!(daily(&resp).columns.is_empty());
        assert_eq!(harness_donut(&resp).total, 0);
        assert!(!model_split_available(&resp));
    }

    #[test]
    fn small_samples_stay_neutral() {
        let mut resp = InsightsResponse::default();
        resp.efficiency.landed_tickets = 9;
        resp.efficiency.timeout_tickets = 9;
        assert_eq!(kpis(&resp)[3].tone, Tone::Neutral);
        resp.efficiency.landed_tickets = 10;
        assert_eq!(kpis(&resp)[3].tone, Tone::Bad);
    }

    #[test]
    fn review_splits_timeouts_and_drops_empty_outcomes() {
        let mut resp = InsightsResponse::default();
        resp.quality_loop.auto_review_rounds = 10;
        resp.quality_loop.auto_review_lgtm = 6;
        resp.quality_loop.auto_review_errors = 4;
        resp.quality_loop.auto_review_timeouts = 4;
        let labels: Vec<&str> = review(&resp)
            .map(|r| r.segments.iter().map(|s| s.label).collect())
            .unwrap_or_default();
        assert_eq!(labels, ["LGTM", "Timed out"]);
    }

    #[test]
    fn weekly_buckets_sum_breakdown_days() {
        let resp: InsightsResponse = serde_json::from_str(
            r#"{"window":{"since":"2026-09-18T12:00:00Z"},
                "throughput":{"done_tickets":5,"done_breakdown":[
                  {"day_utc":"2026-09-18","harness":"claude","observed_model":"a","count":1},
                  {"day_utc":"2026-09-20","harness":"codex","observed_model":"b","count":2},
                  {"day_utc":"2026-09-26","harness":"claude","observed_model":"a","count":2}]},
                "trends":{"bucket":"week","buckets":[
                  {"start":"2026-09-18","days":7,"done_tickets":3},
                  {"start":"2026-09-25","days":2,"done_tickets":2}]}}"#,
        )
        .unwrap_or_default();
        let d = daily(&resp);
        assert_eq!(d.bucket, "week");
        assert_eq!(d.columns.len(), 2);
        assert_eq!(
            d.columns[0].segments,
            vec![("claude".to_string(), 1), ("codex".to_string(), 2)]
        );
        assert_eq!(d.columns[1].segments, vec![("claude".to_string(), 2)]);
        assert!(d.columns[0].partial && d.columns[1].partial);
    }

    #[test]
    fn quota_rejects_resets_beyond_a_week_and_marks_old_readings() {
        let resp: InsightsResponse = serde_json::from_str(
            r#"{"generated_at":"2026-12-17T12:00:00Z","spend":{"harnesses":[
                {"id":"claude","weekly_percent":10,"weekly_resets_at":"2026-12-30T12:00:00Z"},
                {"id":"codex","weekly_percent":10,"weekly_resets_at":"2026-12-24T00:00:00Z","last_seen_at":"2026-12-17T11:45:00Z"},
                {"id":"opencode","weekly_percent":50,"weekly_resets_at":"2026-12-24T00:00:00Z","last_seen_at":"2026-12-17T10:30:00Z"}]}}"#,
        )
        .unwrap_or_default();
        let q = quota(&resp);
        assert_eq!(q[0].text, "10% used · pace unavailable");
        assert!(!q[0].stale);
        assert_eq!(q[1].text, "10% used · 7% elapsed · 3 points ahead");
        assert!(!q[1].ahead);
        assert!(!q[1].stale);
        assert_eq!(
            q[2].text,
            "50% used · 7% elapsed · 43 points ahead · as of 1h 30m ago"
        );
        assert!(q[2].ahead);
        assert!(q[2].stale);
        assert_eq!(quota_note(&q[..2]), "machine-wide · tick = week elapsed");
        assert_eq!(
            quota_note(&q),
            "machine-wide · old readings marked · tick = week elapsed"
        );
    }

    #[test]
    fn spells_out_churn_hides_zero_vc_rows_and_formats_no_landed() {
        let (resp, _) = fixture();
        let rows = harness_quality_rows(&resp);
        assert!(rows.iter().all(|r| r.harness != "claude"));
        assert_eq!(quality_churn_text(&rows[0]), "4 send-backs · 2 tickets");
        let zero_vc: InsightsResponse = serde_json::from_str(
            r#"{"version_control":{"harnesses":[{"harness":"claude","landed_commits":0}]}}"#,
        )
        .unwrap_or_default();
        assert!(version_control_rows(&zero_vc).is_empty());
        let w7: InsightsResponse = serde_json::from_str(r#"{"window":{"hours":168}}"#).unwrap();
        let w1d: InsightsResponse = serde_json::from_str(r#"{"window":{"hours":24}}"#).unwrap();
        let w1h: InsightsResponse = serde_json::from_str(r#"{"window":{"hours":1}}"#).unwrap();
        assert_eq!(no_landed_text(&w7), "No tickets landed in 7 days.");
        assert_eq!(no_landed_text(&w1d), "No tickets landed in 24 hours.");
        assert_eq!(no_landed_text(&w1h), "No tickets landed in 1 hour.");
    }
    #[test]
    fn harness_quality_rows_match_fixture() {
        let (resp, ex) = fixture();
        let got = serde_json::to_value(harness_quality_rows(&resp)).unwrap_or_default();
        assert_eq!(got, ex["harness_quality"]);
        assert!(harness_quality_rows(&InsightsResponse::default()).is_empty());
    }

    #[test]
    fn version_control_rows_match_fixture() {
        let (resp, ex) = fixture();
        let got = serde_json::to_value(version_control_rows(&resp)).unwrap_or_default();
        assert_eq!(got, ex["version_control"]);
        assert!(version_control_rows(&InsightsResponse::default()).is_empty());
    }

    #[test]
    fn harness_quality_sort_keeps_model_rows_adjacent() {
        let (resp, _) = fixture();
        let mut rows = harness_quality_rows(&resp);
        sort_harness_quality_rows(&mut rows, QualitySortKey::Label, true);
        let shape: Vec<(i32, &str)> = rows.iter().map(|r| (r.depth, r.harness.as_str())).collect();
        assert_eq!(
            shape,
            vec![(0, "opencode"), (1, "opencode"), (0, "codex"), (1, "codex"),]
        );
        for pair in rows.windows(2) {
            if pair[1].depth == 1 {
                assert_eq!(pair[0].depth, 0);
                assert_eq!(pair[0].harness, pair[1].harness);
            }
        }
    }

    #[test]
    fn harness_quality_sort_keeps_unknown_values_last() {
        let (resp, _) = fixture();
        let mut rows = harness_quality_rows(&resp);
        sort_harness_quality_rows(&mut rows, QualitySortKey::Landed, true);
        let landed: Vec<i64> = rows.iter().map(|r| r.landed).collect();
        assert_eq!(landed, vec![6, 4, 2, 2]);
        let mut rows = harness_quality_rows(&resp);
        sort_harness_quality_rows(&mut rows, QualitySortKey::Active, false);
        assert_eq!(rows.last().map(|r| r.active_seconds), Some(None));
        let first_some = rows.first().and_then(|r| r.active_seconds);
        assert!(first_some.is_some());
    }

    #[test]
    fn harness_quality_size_churn_sort_uses_bucket_totals() {
        let (resp, _) = fixture();
        let base = harness_quality_rows(&resp)[0].clone();
        let make = |id: &str, overall: i64, bucket_churn: i64, bucket_tickets: i64| {
            let mut row = base.clone();
            row.id = id.to_string();
            row.review_churn = overall;
            row.churn_by_size.small.review_churn = bucket_churn;
            row.churn_by_size.small.tickets = bucket_tickets;
            row.churn_by_size.medium.review_churn = 0;
            row.churn_by_size.medium.tickets = 0;
            row.churn_by_size.large.review_churn = 0;
            row.churn_by_size.large.tickets = 0;
            row
        };
        let mut rows = vec![
            make("overall-only", 100, 1, 1),
            make("bucket-heavy", 0, 4, 3),
        ];
        sort_harness_quality_rows(&mut rows, QualitySortKey::SizeChurn, true);
        let ids: Vec<&str> = rows.iter().map(|r| r.id.as_str()).collect();
        assert_eq!(ids, vec!["bucket-heavy", "overall-only"]);
    }
}
