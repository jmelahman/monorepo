//! Pure derivations behind the Insights page: the four headline numbers and
//! the data of its charts and quality table. The web client mirrors this module in
//! `web/src/components/insights/insightsModel.ts`; both are tested against
//! `tests/fixtures/insights-redesign.json` so ordering, colors, rounding and
//! legend text stay identical.

use crate::api::{
    cost_text, dollars, format_human_duration, format_tokens, harness_short_label,
    InsightsCostSummary, InsightsFrictionCounts, InsightsFrictionPeriod, InsightsModelQuality,
    InsightsQualityCounts, InsightsResponse, InsightsTimeOverall, InsightsTimeParts,
    InsightsTimeSummary, UsageTotals,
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
    let done = &resp.time.all.summary;
    let cycle_tone = match done.median_seconds {
        Some(c) if done.tickets >= MIN_TONED_SAMPLE && c <= 1800.0 => Tone::Good,
        Some(c) if done.tickets >= MIN_TONED_SAMPLE && c > 3600.0 => Tone::Bad,
        _ => Tone::Neutral,
    };
    let q = &resp.quality.counts;
    let first_pass = percent(q.first_pass_tickets, q.reviewed_tickets);
    let first_pass_tone = match first_pass {
        Some(p) if q.reviewed_tickets >= MIN_TONED_SAMPLE && p >= 70.0 => Tone::Good,
        Some(p) if q.reviewed_tickets >= MIN_TONED_SAMPLE && p < 50.0 => Tone::Bad,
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
            value: duration_text(done.median_seconds),
            caption: format!("median · {}", count_word(done.tickets, "ticket", "tickets")),
            tone: cycle_tone,
        },
        Kpi {
            label: "First pass",
            value: percent_text(first_pass),
            caption: format!(
                "{}/{} reviewed · {} not reviewed",
                q.first_pass_tickets, q.reviewed_tickets, q.not_reviewed_tickets
            ),
            tone: first_pass_tone,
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
pub struct TimeShare {
    pub label: &'static str,
    pub percent: f64,
    pub text: String,
}

type TimePart = (&'static str, fn(&InsightsTimeParts) -> i64);

const TIME_PARTS: [TimePart; 6] = [
    ("Working", |p| p.working_seconds),
    ("Queued for a job", |p| p.queued_seconds),
    ("Job running", |p| p.job_seconds),
    ("Waiting on user or limit", |p| p.waiting_seconds),
    ("Waiting for review", |p| p.review_seconds),
    ("Unknown", |p| p.unknown_seconds),
];

fn duration_text(seconds: Option<f64>) -> String {
    seconds.map_or("—".to_string(), format_human_duration)
}

fn share_text(s: &InsightsTimeSummary, part: fn(&InsightsTimeParts) -> i64) -> String {
    percent_text(percent(part(&s.parts), s.total_seconds))
}

/// `now`, followed by the window before's value when there is one.
fn with_was(now: String, was: Option<String>) -> String {
    match was {
        Some(was) => format!("{now} · was {was}"),
        None => now,
    }
}

/// Where all Doing → Done time went; none without a Done ticket.
pub fn time_shares(resp: &InsightsResponse) -> Vec<TimeShare> {
    let (all, previous) = (&resp.time.all.summary, &resp.time.previous.summary);
    if all.tickets == 0 {
        return Vec::new();
    }
    TIME_PARTS
        .into_iter()
        .map(|(label, part)| TimeShare {
            label,
            percent: percent(part(&all.parts), all.total_seconds).unwrap_or(0.0),
            text: with_was(
                share_text(all, part),
                (previous.tickets > 0).then(|| share_text(previous, part)),
            ),
        })
        .collect()
}

fn mix_text<'a>(entries: impl Iterator<Item = (&'a str, i64)>) -> String {
    entries
        .map(|(name, n)| format!("{name} {n}"))
        .collect::<Vec<_>>()
        .join(", ")
}

/// Median working time, and the model and size mix behind the overall figures.
pub fn time_notes(resp: &InsightsResponse) -> Vec<String> {
    let (all, previous) = (&resp.time.all, &resp.time.previous);
    let tickets = all.summary.tickets;
    if tickets == 0 {
        return Vec::new();
    }
    let was = previous.summary.tickets > 0;
    let models =
        |o: &InsightsTimeOverall| mix_text(o.mix.iter().map(|m| (m.model.as_str(), m.tickets)));
    let sizes =
        |o: &InsightsTimeOverall| mix_text(o.sizes.iter().map(|s| (s.size.as_str(), s.tickets)));
    let working = with_was(
        duration_text(all.summary.median_working_seconds),
        was.then(|| duration_text(previous.summary.median_working_seconds)),
    );
    let mut notes = vec![
        format!(
            "Median working {working} ({} of {} timed)",
            all.summary.working_tickets,
            count_word(tickets, "ticket", "tickets")
        ),
        format!(
            "Models: {}",
            with_was(models(all), was.then(|| models(previous)))
        ),
        format!(
            "Sizes: {}",
            with_was(sizes(all), was.then(|| sizes(previous)))
        ),
    ];
    // A harness's working time is unknown before its turns were recorded.
    let since = resp
        .time
        .recorded_since
        .iter()
        .map(|h| format!("{} {}", h.harness, h.since.get(..10).unwrap_or(&h.since)))
        .collect::<Vec<_>>();
    if !since.is_empty() {
        notes.push(format!("Worker turns recorded since: {}", since.join(", ")));
    }
    notes
}

/// The time table's columns: header and what it means.
pub const TIME_COLUMNS: [(&str, &str); 7] = [
    ("Board", "Board"),
    ("Model", "The model that did the work"),
    ("Size", "The ticket's latest estimate"),
    ("Tickets", "Tickets done in the window"),
    ("Doing → Done", "Median time from Doing to Done"),
    (
        "Working",
        "Median time in worker turns, over tickets that recorded them all",
    ),
    (
        "Queued",
        "Share of the group's time spent with a job queued",
    ),
];

#[derive(Clone, Debug, PartialEq)]
pub struct TimeTable {
    pub rows: Vec<Vec<String>>,
    pub note: String,
}

/// Like compared with like: one row per board, model and size.
pub fn time_table(resp: &InsightsResponse) -> Option<TimeTable> {
    let t = &resp.time;
    if t.all.summary.tickets == 0 {
        return None;
    }
    let rows = t
        .groups
        .iter()
        .map(|g| {
            let value = |text: &dyn Fn(&InsightsTimeSummary) -> String| {
                with_was(text(&g.summary), g.previous.as_ref().map(text))
            };
            vec![
                g.board.clone(),
                g.model.clone(),
                g.size.clone(),
                value(&|s| s.tickets.to_string()),
                value(&|s| duration_text(s.median_seconds)),
                value(&|s| duration_text(s.median_working_seconds)),
                value(&|s| share_text(s, |p| p.queued_seconds)),
            ]
        })
        .collect();
    Some(TimeTable {
        rows,
        note: format!(
            "Not in a group: {} in groups under {}, {} unsized, {} of unknown model, {} of several models.",
            t.hidden_tickets,
            t.min_group_tickets,
            t.unsized_tickets,
            t.unknown_model_tickets,
            t.mixed_model_tickets
        ),
    })
}

pub const COST_COLUMNS: [(&str, &str); 6] = [
    (
        "Model",
        "The model behind at least 90% of the work's new tokens",
    ),
    ("Size", "The ticket's latest estimate"),
    ("Tickets", "Tickets done in the window"),
    (
        "Full figures",
        "Tickets with all their tokens on record and every model priced",
    ),
    ("Median", "Median cost of a ticket with full figures"),
    ("Total", "What the tickets with full figures cost together"),
];

pub const COST_WEEK_COLUMNS: [(&str, &str); 8] = [
    ("Week from", "The first of 7 days, counted back from now"),
    ("Tickets", "Tickets done in the week"),
    (
        "Full figures",
        "Tickets with all their tokens on record and every model priced",
    ),
    ("Median", "Median cost of a ticket with full figures"),
    ("S", "Median cost of an S ticket, and how many"),
    ("M", "Median cost of an M ticket, and how many"),
    ("L", "Median cost of an L ticket, and how many"),
    ("Total", "What the tickets with full figures cost together"),
];

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct CostRow {
    /// Too few tickets to read much into.
    pub small: bool,
    pub cells: Vec<String>,
}

#[derive(Clone, Debug, PartialEq)]
pub struct CostTable {
    pub rows: Vec<CostRow>,
    pub week_rows: Vec<CostRow>,
    pub notes: Vec<String>,
}

/// What one ticket costs: dollars, or tokens for a model without a price.
fn cost_median(s: &InsightsCostSummary) -> String {
    match (s.median_usd, s.median_new_tokens) {
        (Some(usd), _) => dollars(usd),
        (None, Some(tokens)) => format!("{} new tokens", format_tokens(tokens as i64)),
        (None, None) => "—".into(),
    }
}

fn cost_total(s: &InsightsCostSummary) -> String {
    if s.priced_tickets > 0 {
        dollars(s.total_usd)
    } else {
        "—".into()
    }
}

fn cost_coverage(s: &InsightsCostSummary) -> String {
    format!(
        "{} of {} ({})",
        s.priced_tickets,
        s.tickets,
        percent_text(percent(s.priced_tickets, s.tickets))
    )
}

fn cost_notes(resp: &InsightsResponse) -> Vec<String> {
    let cost = &resp.cost;
    let (all, previous, agents) = (&cost.all, &cost.previous, &cost.agents);
    let mut notes = Vec::new();
    if all.tickets > 0 {
        let was = previous.priced_tickets > 0;
        let line = |text: fn(&InsightsCostSummary) -> String| {
            with_was(text(all), was.then(|| text(previous)))
        };
        notes.push(format!("Median ticket: {}", line(cost_median)));
        notes.push(format!("Total: {}", line(cost_total)));
        notes.push(format!(
            "Automatic reviews in that: {}",
            line(|s| dollars(s.reviews_usd))
        ));
        notes.push(format!(
            "Full figures: {}",
            with_was(
                cost_coverage(all),
                (previous.tickets > 0).then(|| cost_coverage(previous))
            )
        ));
        let left: Vec<String> = [
            (all.partial_tickets, "partly known"),
            (all.unknown_tickets, "unknown"),
            (all.unpriced_tickets, "without a list price"),
        ]
        .into_iter()
        .filter(|(n, _)| *n > 0)
        .map(|(n, what)| format!("{n} {what}"))
        .collect();
        if !left.is_empty() {
            notes.push(format!("Left out of the dollars: {}", left.join(", ")));
        }
    }
    let has_tokens = |u: &UsageTotals| u.cost_usd.is_some() || u.unpriced_tokens > 0;
    if has_tokens(&agents.totals) {
        let text = |u: &UsageTotals| {
            if has_tokens(u) {
                cost_text(u, false)
            } else {
                dollars(0.0)
            }
        };
        let since = match &agents.recorded_since {
            Some(at) if agents.previous.is_none() => {
                format!(" (recorded since {})", at.get(..10).unwrap_or(at))
            }
            _ => String::new(),
        };
        notes.push(format!(
            "Directors and staff agents, on no ticket: {}{since}",
            with_was(text(&agents.totals), agents.previous.as_ref().map(text))
        ));
    }
    if !notes.is_empty() {
        notes.push(format!(
            "Estimates at public API list prices, checked {}. Not what you pay on a subscription.",
            cost.prices_checked
        ));
    }
    notes
}

/// What Done tickets cost, by model and size and by week.
pub fn cost_table(resp: &InsightsResponse) -> Option<CostTable> {
    let cost = &resp.cost;
    let notes = cost_notes(resp);
    if cost.prices_checked.is_empty() || notes.is_empty() {
        return None;
    }
    let small = |s: &InsightsCostSummary| s.priced_tickets < cost.min_group_tickets;
    let rows = cost
        .groups
        .iter()
        .map(|g| {
            let value = |text: fn(&InsightsCostSummary) -> String| {
                with_was(text(&g.summary), g.previous.as_ref().map(text))
            };
            CostRow {
                small: small(&g.summary),
                cells: vec![
                    g.model.clone(),
                    g.size.clone(),
                    value(|s| s.tickets.to_string()),
                    value(|s| s.priced_tickets.to_string()),
                    value(cost_median),
                    value(cost_total),
                ],
            }
        })
        .collect();
    let week_rows = cost
        .weeks
        .iter()
        .map(|w| {
            let mut cells = vec![
                w.since.get(..10).unwrap_or(&w.since).to_string(),
                w.summary.tickets.to_string(),
                w.summary.priced_tickets.to_string(),
                cost_median(&w.summary),
            ];
            cells.extend(w.sizes.iter().map(|s| match s.median_usd {
                Some(usd) => format!("{} ({})", dollars(usd), s.priced_tickets),
                None => "—".into(),
            }));
            cells.push(cost_total(&w.summary));
            CostRow {
                small: small(&w.summary),
                cells,
            }
        })
        .collect();
    Some(CostTable {
        rows,
        week_rows,
        notes,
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

/// Groups with fewer landed tickets than this are greyed.
const SMALL_GROUP: i64 = 5;

/// The quality table's columns: header and what it means.
pub const QUALITY_COLUMNS: [(&str, &str); 6] = [
    ("Model", "The model that did the work"),
    ("Landed", "Landed tickets"),
    ("First pass", "Reviewed tickets that were never sent back"),
    ("Sent back", "Reviews that asked for changes"),
    (
        "Follow-up fix",
        "Tickets where another ticket's fix commit changed at least 5 of their lines within 7 days. So far: landed less than 7 days ago",
    ),
    ("Reviewed by", "Reviewer and number of reviews"),
];

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct QualityRow {
    pub small: bool,
    pub cells: [String; 6],
}

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct QualityTable {
    pub rows: Vec<QualityRow>,
    pub note: String,
}

fn rate_text(n: i64, of: i64) -> String {
    format!("{} ({n}/{of})", percent_text(percent(n, of)))
}

fn quality_row(label: String, c: &InsightsQualityCounts) -> QualityRow {
    let or = |text: String, fallback: &str| {
        if text.is_empty() {
            fallback.to_string()
        } else {
            text
        }
    };
    let (first_pass, sent_back) = if c.reviewed_tickets > 0 {
        (
            rate_text(c.first_pass_tickets, c.reviewed_tickets),
            c.send_backs.to_string(),
        )
    } else {
        ("not reviewed".to_string(), "—".to_string())
    };
    let mut fixes = Vec::new();
    if c.follow_up_tickets > 0 {
        fixes.push(rate_text(c.follow_up_fixed_tickets, c.follow_up_tickets));
    }
    if c.follow_up_open_tickets > 0 {
        fixes.push(format!(
            "{}/{} so far",
            c.follow_up_open_fixed_tickets, c.follow_up_open_tickets
        ));
    }
    let reviewers: Vec<String> = c
        .reviewers
        .iter()
        .map(|v| format!("{} {}", or(v.reviewer.clone(), "unknown model"), v.reviews))
        .collect();
    QualityRow {
        small: c.landed_tickets < SMALL_GROUP,
        cells: [
            label,
            c.landed_tickets.to_string(),
            first_pass,
            sent_back,
            or(fixes.join(", "), "unknown"),
            or(reviewers.join(", "), "—"),
        ],
    }
}

fn model_label(m: &InsightsModelQuality) -> String {
    match m.attribution.as_str() {
        "observed" => m.model.clone(),
        "requested" => format!("{} (requested)", m.model),
        "mixed" => "Several models".to_string(),
        _ if m.harnesses.is_empty() => UNKNOWN.to_string(),
        _ => {
            let harnesses: Vec<String> = m.harnesses.iter().map(|h| harness_label(h)).collect();
            format!("{UNKNOWN} ({})", harnesses.join(", "))
        }
    }
}

/// One row per model that did the work, then all of them; None without landed
/// tickets.
pub fn quality_table(resp: &InsightsResponse) -> Option<QualityTable> {
    let q = &resp.quality;
    if q.counts.landed_tickets == 0 {
        return None;
    }
    let mut rows: Vec<QualityRow> = q
        .models
        .iter()
        .map(|m| quality_row(model_label(m), &m.counts))
        .collect();
    rows.push(quality_row("All".to_string(), &q.counts));
    let note = q
        .director_reviews_since
        .as_deref()
        .and_then(|since| since.get(..10))
        .map(|day| format!("Director reviews count from {day}."))
        .unwrap_or_default();
    Some(QualityTable { rows, note })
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

/// True when nothing was finished, landed or reported in the
/// window, so the page shows one message instead of empty charts.
pub fn report_is_empty(resp: &InsightsResponse) -> bool {
    resp.throughput.done_tickets == 0
        && resp.efficiency.landed_tickets == 0
        && quota(resp).is_empty()
        && resp.friction.days.is_empty()
        && resp.friction.fixes.is_empty()
        && resp.decision.calls == 0
}

pub const FRICTION_DAY_COLUMNS: [(&str, &str); 6] = [
    ("Day (UTC)", "UTC calendar day"),
    ("Category", "Friction category"),
    ("Reports", "Total friction reports"),
    (
        "Minutes",
        "Stated minutes lost; reports without minutes are counted separately",
    ),
    (
        "Worker-hours",
        "Hours from completed recorded worker turns only",
    ),
    (
        "Per worker-hour",
        "Reports and stated minutes per recorded worker-hour",
    ),
];

pub const FRICTION_FIX_COLUMNS: [(&str, &str); 5] = [
    ("Fix", "Landed fix ticket linked to friction reports"),
    ("Landed (UTC)", "Latest landing timestamp"),
    (
        "Before",
        "Linked reports, minutes and recorded worker-hours before landing",
    ),
    (
        "After",
        "Linked recurrences, minutes and recorded worker-hours after landing",
    ),
    (
        "Status",
        "Whether the fix has enough recorded hours to judge",
    ),
];

#[derive(Clone, Debug, PartialEq)]
pub struct FrictionTable {
    pub day_rows: Vec<Vec<String>>,
    pub fix_rows: Vec<Vec<String>>,
    pub note: String,
}

fn friction_minutes_text(c: &InsightsFrictionCounts) -> String {
    if c.minutes > 0 && c.unestimated_reports > 0 {
        format!("{}m (+{} no min)", c.minutes, c.unestimated_reports)
    } else if c.minutes > 0 {
        format!("{}m", c.minutes)
    } else if c.unestimated_reports > 0 {
        format!("{} no min", c.unestimated_reports)
    } else {
        "0m".to_string()
    }
}

fn friction_hours_text(hours: f64, recording: &str) -> String {
    match recording {
        "before" => "before recording".to_string(),
        "partial" => format!("{hours:.1}h (partial)"),
        _ => format!("{hours:.1}h"),
    }
}

fn friction_rate_text(c: &InsightsFrictionCounts, recording: &str) -> String {
    if recording != "complete" {
        return "—".to_string();
    }
    match (c.reports_per_hour, c.minutes_per_hour) {
        (Some(r), Some(m)) => format!("{r:.2}/h, {m:.1}m/h"),
        (Some(r), None) => format!("{r:.2}/h"),
        _ => "—".to_string(),
    }
}

fn friction_period_text(p: &InsightsFrictionPeriod) -> String {
    format!(
        "{} rep, {} / {}",
        p.counts.reports,
        friction_minutes_text(&p.counts),
        friction_hours_text(p.worker_hours, &p.recording)
    )
}

fn friction_fix_status_text(status: &str) -> &str {
    match status {
        "before_recording" => "before recording",
        "too_early" => "too early",
        "recurred" => "recurred",
        "no_recurrence" => "none linked since",
        other => other,
    }
}

/// Daily friction rates and landed-fix comparisons; None when empty.
pub fn friction_table(resp: &InsightsResponse) -> Option<FrictionTable> {
    let f = &resp.friction;
    if f.days.is_empty() && f.fixes.is_empty() {
        return None;
    }
    let mut day_rows = Vec::new();
    for d in &f.days {
        let hours = friction_hours_text(d.worker_hours, &d.recording);
        if d.categories.is_empty() {
            day_rows.push(vec![
                d.day.clone(),
                "—".to_string(),
                "0".to_string(),
                "0m".to_string(),
                hours,
                friction_rate_text(&d.counts, &d.recording),
            ]);
            continue;
        }
        for c in &d.categories {
            day_rows.push(vec![
                d.day.clone(),
                c.category.clone(),
                c.counts.reports.to_string(),
                friction_minutes_text(&c.counts),
                hours.clone(),
                friction_rate_text(&c.counts, &d.recording),
            ]);
        }
    }
    let fix_rows = f
        .fixes
        .iter()
        .map(|fix| {
            let landed = fix
                .landed_at
                .get(..16)
                .unwrap_or(&fix.landed_at)
                .replace('T', " ");
            vec![
                fix.ticket.clone(),
                landed,
                friction_period_text(&fix.before),
                friction_period_text(&fix.after),
                friction_fix_status_text(&fix.status).to_string(),
            ]
        })
        .collect();
    let mut notes = Vec::new();
    if let Some(since) = f.recorded_since.as_deref().and_then(|s| s.get(..10)) {
        notes.push(format!("All-harness turns recorded since {since}."));
    }
    if f.min_worker_hours > 0.0 {
        notes.push(format!(
            "Fixes judged after {}h before and after.",
            f.min_worker_hours
        ));
    }
    Some(FrictionTable {
        day_rows,
        fix_rows,
        note: notes.join(" "),
    })
}

pub const DECISION_COLUMNS: [(&str, &str); 5] = [
    ("Use", "Call site where the decision model ran"),
    ("Calls", "Total calls in the period"),
    (
        "In time",
        "Share of calls that answered before the time limit",
    ),
    ("p95 time", "95th-percentile response time"),
    (
        "Accuracy",
        "Correct share of reviewed answers (shown from 10 reviewed; timeouts and errors excluded)",
    ),
];

#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct DecisionRow {
    pub small: bool,
    pub cells: Vec<String>,
}

#[derive(Clone, Debug, PartialEq)]
pub struct DecisionTable {
    pub take: String,
    pub rows: Vec<DecisionRow>,
    pub note: String,
}

pub fn decision_site_label(site: &str) -> &str {
    match site {
        "finished_triage" => "Finished work",
        "error_pretriage" => "Error alerts",
        "notice_attention" => "Notice priority",
        "permission_classification" => "Permission prompts",
        "checkin_worker_state" => "Long-running check-ins",
        other => other,
    }
}

pub fn format_latency_ms(ms: Option<i64>) -> String {
    match ms {
        Some(v) if (0..1000).contains(&v) => format!("{v}ms"),
        Some(v) if v >= 1000 => format!("{:.1}s", v as f64 / 1000.0),
        _ => "—".to_string(),
    }
}

const UNKNOWN_DECISION_MODEL: &str = "unknown model";

fn is_unknown_decision_model(model: &str) -> bool {
    model.is_empty() || model == UNKNOWN_DECISION_MODEL
}

/// Per-use decision-model table for the configured model; None when no calls ran.
pub fn decision_table(resp: &InsightsResponse) -> Option<DecisionTable> {
    let d = &resp.decision;
    if d.calls == 0 {
        return None;
    }
    let min_reviewed = if d.min_reviewed > 0 {
        d.min_reviewed
    } else {
        10
    };
    let mut distinct_models: Vec<&str> = d
        .sites
        .iter()
        .map(|s| s.model.as_str())
        .filter(|m| !is_unknown_decision_model(m))
        .collect();
    distinct_models.sort_unstable();
    distinct_models.dedup();
    let header_model = if !is_unknown_decision_model(&d.configured_model) {
        d.configured_model.as_str()
    } else if distinct_models.len() == 1 {
        distinct_models[0]
    } else {
        ""
    };

    let unknown_other: Vec<&crate::api::InsightsDecisionSite> = d
        .other_models
        .iter()
        .filter(|s| is_unknown_decision_model(&s.model))
        .collect();
    let mut displayed: Vec<&crate::api::InsightsDecisionSite> =
        Vec::with_capacity(d.sites.len() + unknown_other.len());
    for s in &d.sites {
        displayed.push(s);
        for u in &unknown_other {
            if u.call_site == s.call_site {
                displayed.push(u);
            }
        }
    }
    for u in &unknown_other {
        if !d.sites.iter().any(|s| s.call_site == u.call_site) {
            displayed.push(u);
        }
    }
    let has_named_other = d
        .other_models
        .iter()
        .any(|s| !is_unknown_decision_model(&s.model));

    let rows: Vec<DecisionRow> = displayed
        .iter()
        .map(|s| {
            let unknown = is_unknown_decision_model(&s.model);
            let model_name = if unknown {
                UNKNOWN_DECISION_MODEL
            } else {
                s.model.as_str()
            };
            let label = if unknown || (!model_name.is_empty() && model_name != header_model) {
                format!("{} ({})", decision_site_label(&s.call_site), model_name)
            } else {
                decision_site_label(&s.call_site).to_string()
            };
            let in_time = s
                .answered_rate
                .map(|r| r * 100.0)
                .or_else(|| percent(s.answered, s.calls));
            let accuracy = if s.reviewed >= min_reviewed {
                match s.accuracy {
                    Some(acc) => format!(
                        "{}% of {} reviewed",
                        (acc * 100.0).round() as i64,
                        s.reviewed
                    ),
                    None => format!("too few reviewed ({})", s.reviewed),
                }
            } else if s.reviewed > 0 {
                format!("too few reviewed ({})", s.reviewed)
            } else {
                "too few reviewed".to_string()
            };
            DecisionRow {
                small: s.reviewed < min_reviewed,
                cells: vec![
                    label,
                    s.calls.to_string(),
                    percent_text(in_time),
                    format_latency_ms(s.latency_p95_ms),
                    accuracy,
                ],
            }
        })
        .collect();

    let take = if rows.is_empty() && has_named_other {
        if !header_model.is_empty() {
            format!("No calls yet for {header_model} in this period.")
        } else {
            "No calls for the current model in this period.".to_string()
        }
    } else if !header_model.is_empty() {
        format!("{header_model} · server-wide")
    } else {
        "server-wide".to_string()
    };

    let mut notes = Vec::new();
    if has_named_other {
        notes.push("Earlier models are kept separate; run kanban insights to compare them.");
    }
    if displayed.iter().any(|s| s.timeouts > 0 || s.errors > 0) {
        notes.push("Timeouts and errors are excluded from accuracy.");
    }
    Some(DecisionTable {
        take,
        rows,
        note: notes.join(" "),
    })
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
    fn cost_matches_fixture() {
        let (resp, ex) = fixture();
        let table = cost_table(&resp).expect("done tickets");
        assert_eq!(
            serde_json::json!({
                "columns": COST_COLUMNS.map(|(label, _)| label), "rows": table.rows,
                "week_columns": COST_WEEK_COLUMNS.map(|(label, _)| label), "week_rows": table.week_rows,
                "notes": table.notes,
            }),
            ex["cost"]
        );
        assert_eq!(cost_table(&InsightsResponse::default()), None);
    }

    #[test]
    fn time_and_quota_match_fixture() {
        let (resp, ex) = fixture();
        let shares: Vec<Value> = time_shares(&resp)
            .iter()
            .map(|s| {
                serde_json::json!({"label": s.label, "percent": s.percent.round() as i64, "text": s.text})
            })
            .collect();
        let table = time_table(&resp).expect("done tickets");
        assert_eq!(
            serde_json::json!({
                "shares": shares, "notes": time_notes(&resp),
                "columns": TIME_COLUMNS.map(|(label, _)| label),
                "rows": table.rows, "note": table.note,
            }),
            ex["time"]
        );
        assert!(time_shares(&InsightsResponse::default()).is_empty());
        assert_eq!(time_table(&InsightsResponse::default()), None);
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
        let k = kpis(&resp);
        assert_eq!(k[1].value, "—");
        assert_eq!(k[2].value, "—");
        assert_eq!(k[3].value, "—");
        assert!(k.iter().all(|k| k.tone == Tone::Neutral));
        assert_eq!(quality_table(&resp), None);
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
    fn quality_table_matches_fixture() {
        let (resp, ex) = fixture();
        let got = quality_table(&resp).expect("landed tickets");
        assert_eq!(
            serde_json::json!({
                "columns": QUALITY_COLUMNS.map(|(label, _)| label),
                "rows": got.rows, "note": got.note,
            }),
            ex["quality"]
        );
    }

    #[test]
    fn no_landed_tickets_reads_as_a_plain_sentence() {
        let text = |hours: i64| {
            let mut resp = InsightsResponse::default();
            resp.window.hours = hours;
            no_landed_text(&resp)
        };
        assert_eq!(text(168), "No tickets landed in 7 days.");
        assert_eq!(text(24), "No tickets landed in 24 hours.");
        assert_eq!(text(1), "No tickets landed in 1 hour.");
    }

    #[test]
    fn friction_tables_match_fixture() {
        let (resp, ex) = fixture();
        let got = friction_table(&resp).expect("friction data");
        assert_eq!(
            serde_json::json!({
                "day_columns": FRICTION_DAY_COLUMNS.map(|(label, _)| label),
                "day_rows": got.day_rows,
                "fix_columns": FRICTION_FIX_COLUMNS.map(|(label, _)| label),
                "fix_rows": got.fix_rows,
                "note": got.note,
            }),
            ex["friction"]
        );
        assert_eq!(friction_table(&InsightsResponse::default()), None);
    }

    #[test]
    fn decision_table_handles_empty_few_enough_and_separate_models() {
        assert_eq!(decision_table(&InsightsResponse::default()), None);

        let resp: InsightsResponse = serde_json::from_str(
            r#"{"decision":{
                "scope":"server-wide",
                "configured_model":"kev-4b",
                "min_reviewed":10,
                "calls":46,
                "answered":44,
                "timeouts":2,
                "errors":2,
                "sites":[
                    {"call_site":"finished_triage","model":"kev-4b","calls":36,"answered":34,"timeouts":2,"errors":2,"answered_rate":0.944444,"latency_p95_ms":1850,"reviewed":34,"correct":28,"wrong":6,"accuracy":0.823529},
                    {"call_site":"error_pretriage","model":"kev-4b","calls":6,"answered":6,"answered_rate":1.0,"latency_p95_ms":420,"reviewed":4,"correct":3,"wrong":1,"accuracy":0.75},
                    {"call_site":"checkin_worker_state","model":"kev-4b","calls":4,"answered":4,"answered_rate":1.0,"latency_p95_ms":1200,"reviewed":0}
                ],
                "other_models":[
                    {"call_site":"finished_triage","model":"kev-0.8b","calls":12,"answered":12,"reviewed":12,"correct":6,"wrong":6,"accuracy":0.5}
                ]
            }}"#,
        )
        .expect("parse decision insights");

        assert!(!report_is_empty(&resp));
        let table = decision_table(&resp).expect("decision table");
        assert_eq!(table.take, "kev-4b · server-wide");
        assert_eq!(table.rows.len(), 3);
        assert!(!table.rows[0].small);
        assert_eq!(
            table.rows[0].cells,
            vec!["Finished work", "36", "94%", "1.9s", "82% of 34 reviewed"]
        );
        assert!(table.rows[1].small);
        assert_eq!(
            table.rows[1].cells,
            vec!["Error alerts", "6", "100%", "420ms", "too few reviewed (4)"]
        );
        assert!(table.rows[2].small);
        assert_eq!(
            table.rows[2].cells,
            vec![
                "Long-running check-ins",
                "4",
                "100%",
                "1.2s",
                "too few reviewed"
            ]
        );
        assert!(table.note.contains("Earlier models are kept separate"));
        assert!(table
            .note
            .contains("Timeouts and errors are excluded from accuracy."));

        // Unnamed timeouts stay visible as "unknown model" alongside the named model.
        let with_unknown: InsightsResponse = serde_json::from_str(
            r#"{"decision":{
                "scope":"server-wide",
                "min_reviewed":10,
                "calls":13,
                "answered":12,
                "timeouts":1,
                "errors":1,
                "sites":[
                    {"call_site":"finished_triage","model":"kev-4b","calls":12,"answered":12,"answered_rate":1.0,"latency_p95_ms":900,"reviewed":12,"correct":10,"wrong":2,"accuracy":0.833333}
                ],
                "other_models":[
                    {"call_site":"finished_triage","model":"unknown model","calls":1,"answered":0,"timeouts":1,"errors":1,"answered_rate":0.0,"latency_p95_ms":30000,"reviewed":0}
                ]
            }}"#,
        )
        .expect("parse decision insights with unknown model");
        let u_table = decision_table(&with_unknown).expect("unknown model table");
        assert_eq!(u_table.take, "kev-4b · server-wide");
        assert_eq!(u_table.rows.len(), 2);
        assert_eq!(
            u_table.rows[0].cells,
            vec!["Finished work", "12", "100%", "900ms", "83% of 12 reviewed"]
        );
        assert_eq!(
            u_table.rows[1].cells,
            vec![
                "Finished work (unknown model)",
                "1",
                "0%",
                "30.0s",
                "too few reviewed"
            ]
        );
        assert!(u_table
            .note
            .contains("Timeouts and errors are excluded from accuracy."));
        assert!(!u_table.note.contains("Earlier models are kept separate"));
    }
}
