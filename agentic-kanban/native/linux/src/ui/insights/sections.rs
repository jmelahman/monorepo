use super::formatting::*;
use crate::api::{
    format_cost, format_human_duration, format_percent, format_rate, format_tokens,
    InsightsHarnessSpend, InsightsHarnessWorkforce, InsightsResponse, InsightsTrendBucket,
    InsightsTrendTotals, InsightsTrends,
};
use crate::theme::Accent;
use crate::ui::chart::{BarChart, ChartValueFormat, LineSeries, WARNING_RGB};
use gtk4::prelude::*;

pub(super) fn section_card(label: &str, note: Option<&str>) -> (gtk4::Box, gtk4::Box) {
    let card = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(2)
        .hexpand(true)
        .valign(gtk4::Align::Start)
        .css_classes(["insights-section"])
        .build();

    // Heading and scope note share one line to save a row per section.
    let heading_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(10)
        .css_classes(["insights-section-head"])
        .build();
    let heading = gtk4::Label::builder()
        .label(label)
        .css_classes(["insights-section-label"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .build();
    heading_row.append(&heading);

    if let Some(note) = note {
        let note_label = gtk4::Label::builder()
            .label(note)
            .css_classes(["mono", "text-dim", "insights-section-note"])
            .halign(gtk4::Align::Start)
            .xalign(0.0)
            .ellipsize(gtk4::pango::EllipsizeMode::End)
            .build();
        heading_row.append(&note_label);
    }
    card.append(&heading_row);

    let body = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(0)
        .hexpand(true)
        .build();
    card.append(&body);
    (card, body)
}

pub(super) fn metric_row(body: &gtk4::Box, label: &str, value: &str, detail: Option<&str>) {
    let row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(10)
        .valign(gtk4::Align::Center)
        .css_classes(["insights-row"])
        .build();

    let label_widget = gtk4::Label::builder()
        .label(label)
        .css_classes(["insights-row-label"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .hexpand(true)
        .ellipsize(gtk4::pango::EllipsizeMode::End)
        .build();
    row.append(&label_widget);

    if let Some(detail) = detail {
        if !detail.is_empty() {
            let detail_widget = gtk4::Label::builder()
                .label(detail)
                .css_classes(["mono", "text-dim", "insights-row-detail"])
                .halign(gtk4::Align::End)
                .xalign(1.0)
                .ellipsize(gtk4::pango::EllipsizeMode::Middle)
                .tooltip_text(detail)
                .build();
            row.append(&detail_widget);
        }
    }

    let value_widget = gtk4::Label::builder()
        .label(value)
        .css_classes(["insights-row-value"])
        .halign(gtk4::Align::End)
        .xalign(1.0)
        .build();
    row.append(&value_widget);
    body.append(&row);
}

pub(super) fn chart_pair(
    left: &impl IsA<gtk4::Widget>,
    right: &impl IsA<gtk4::Widget>,
) -> gtk4::Box {
    let row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .homogeneous(true)
        .spacing(28)
        .hexpand(true)
        .build();
    row.append(left);
    row.append(right);
    row
}

/// One headline stat card: value, caption, delta vs the previous window and a
/// sparkline over the trend buckets.
#[derive(Clone, Debug, PartialEq)]
pub(super) struct Kpi {
    pub(super) label: &'static str,
    pub(super) value: String,
    pub(super) caption: String,
    pub(super) delta: Option<(String, DeltaTone)>,
    pub(super) spark: Vec<Option<f64>>,
    pub(super) spark_max: Option<f64>,
}

fn rate_spark(
    buckets: &[InsightsTrendBucket],
    pick: fn(&InsightsTrendBucket) -> i64,
) -> Vec<Option<f64>> {
    buckets
        .iter()
        .map(|b| ratio(pick(b), b.landed_tickets))
        .collect()
}

fn totals_rate(t: &InsightsTrendTotals, pick: fn(&InsightsTrendTotals) -> i64) -> Option<f64> {
    ratio(pick(t), t.landed_tickets)
}

pub(super) fn kpi_cards(resp: &InsightsResponse) -> Vec<Kpi> {
    let trends = &resp.trends;
    let (cur, prev) = (&trends.current, &trends.previous);
    let buckets = &trends.buckets;
    let has_trends = !trends.bucket.is_empty();
    // Older servers send no trends: fall back to the efficiency cohort.
    let e = &resp.efficiency;
    let landed = if has_trends {
        cur.landed_tickets
    } else {
        e.landed_tickets
    };
    let first_pass = if has_trends {
        cur.first_pass_lgtm_tickets
    } else {
        e.first_pass_lgtm_tickets
    };
    let changes = if has_trends {
        cur.changes_needed_tickets
    } else {
        e.changes_needed_tickets
    };
    let cycle = if has_trends {
        cur.median_cycle_seconds
    } else {
        resp.throughput.median_ready_to_done_seconds
    };
    let cycle_n = if has_trends {
        cur.cycle_tickets
    } else {
        resp.throughput.ready_to_done_tickets
    };
    let prev_label = format!("vs prev {}", window_label(resp.window.hours));
    let with_prev = |delta: Option<(String, DeltaTone)>| {
        delta
            .filter(|_| has_trends)
            .map(|(text, tone)| (format!("{text} {prev_label}"), tone))
    };
    let rate_text =
        |rate: Option<f64>| rate.map_or("—".to_string(), |r| format_percent(r * 100.0));

    vec![
        Kpi {
            label: "LANDED TICKETS",
            value: landed.to_string(),
            caption: format!(
                "{} commits · {} done",
                resp.throughput.landed_commits, resp.throughput.done_tickets
            ),
            delta: with_prev(Some(count_delta(landed, prev.landed_tickets, Better::Up))),
            spark: buckets
                .iter()
                .map(|b| Some(b.landed_tickets as f64))
                .collect(),
            spark_max: None,
        },
        Kpi {
            label: "WORKER HOURS",
            value: format!("{:.1}h", resp.workforce.worker_seconds as f64 / 3600.0),
            caption: format!(
                "{} sessions · {}/landed",
                resp.workforce.sessions_started,
                ratio(resp.workforce.worker_seconds, landed)
                    .map_or("—".to_string(), format_human_duration)
            ),
            delta: None,
            spark: buckets
                .iter()
                .map(|b| Some(b.worker_seconds as f64))
                .collect(),
            spark_max: None,
        },
        Kpi {
            label: "FIRST-PASS LGTM",
            value: rate_text(ratio(first_pass, landed)),
            caption: format!("{first_pass} of {landed} landed"),
            delta: with_prev(rate_delta(
                totals_rate(cur, |t| t.first_pass_lgtm_tickets),
                totals_rate(prev, |t| t.first_pass_lgtm_tickets),
                Better::Up,
            )),
            spark: rate_spark(buckets, |b| b.first_pass_lgtm_tickets),
            spark_max: Some(1.0),
        },
        Kpi {
            label: "CHANGES NEEDED",
            value: rate_text(ratio(changes, landed)),
            caption: format!("{changes} of {landed} landed"),
            delta: with_prev(rate_delta(
                totals_rate(cur, |t| t.changes_needed_tickets),
                totals_rate(prev, |t| t.changes_needed_tickets),
                Better::Down,
            )),
            spark: rate_spark(buckets, |b| b.changes_needed_tickets),
            spark_max: Some(1.0),
        },
        Kpi {
            label: "MEDIAN CYCLE",
            value: cycle.map_or("—".to_string(), format_human_duration),
            caption: format!("Ready → Done · n={cycle_n}"),
            delta: with_prev(duration_delta(
                cycle,
                prev.median_cycle_seconds,
                Better::Down,
            )),
            spark: buckets.iter().map(|b| b.median_cycle_seconds).collect(),
            spark_max: None,
        },
    ]
}

fn kpi_card(kpi: &Kpi, accent: Accent) -> gtk4::Box {
    let card = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(2)
        .hexpand(true)
        .css_classes(["insights-kpi"])
        .build();
    card.append(
        &gtk4::Label::builder()
            .label(kpi.label)
            .css_classes(["insights-kpi-label"])
            .halign(gtk4::Align::Start)
            .build(),
    );
    card.append(
        &gtk4::Label::builder()
            .label(&kpi.value)
            .css_classes(["insights-kpi-value"])
            .halign(gtk4::Align::Start)
            .build(),
    );
    // The delta gets its own line so five cards fit one row at ~1100px.
    let (delta_text, delta_class) = match &kpi.delta {
        Some((text, tone)) => (text.as_str(), tone.css_class()),
        None => ("", DeltaTone::Flat.css_class()),
    };
    card.append(
        &gtk4::Label::builder()
            .label(delta_text)
            .css_classes(["mono", "insights-delta", delta_class])
            .halign(gtk4::Align::Start)
            .ellipsize(gtk4::pango::EllipsizeMode::End)
            .build(),
    );
    card.append(
        &gtk4::Label::builder()
            .label(&kpi.caption)
            .css_classes(["mono", "text-dim", "insights-kpi-caption"])
            .halign(gtk4::Align::Start)
            .ellipsize(gtk4::pango::EllipsizeMode::End)
            .build(),
    );
    let spark = BarChart::new();
    spark.set_accent(accent);
    spark.set_sparkline(&kpi.spark);
    spark.set_line_scale_max(kpi.spark_max);
    spark.widget().add_css_class("insights-kpi-spark");
    card.append(spark.widget());
    card
}

pub(super) fn build_kpi_row(resp: &InsightsResponse, accent: Accent) -> gtk4::FlowBox {
    let flow = gtk4::FlowBox::builder()
        .homogeneous(true)
        .min_children_per_line(2)
        .max_children_per_line(5)
        .column_spacing(10)
        .row_spacing(10)
        .selection_mode(gtk4::SelectionMode::None)
        .hexpand(true)
        .css_classes(["insights-kpis"])
        .build();
    for kpi in kpi_cards(resp) {
        flow.insert(&kpi_card(&kpi, accent), -1);
    }
    flow
}

pub(super) fn bucket_noun(trends: &InsightsTrends) -> &'static str {
    if trends.bucket == "week" {
        "week"
    } else {
        "day"
    }
}

fn bucket_labels(trends: &InsightsTrends) -> Vec<String> {
    trends.buckets.iter().map(|b| b.start.clone()).collect()
}

/// Bars per bucket for one counter of the trend series.
pub(super) fn bucket_bars(
    trends: &InsightsTrends,
    pick: fn(&InsightsTrendBucket) -> i64,
) -> Vec<(String, i64)> {
    trends
        .buckets
        .iter()
        .map(|b| (b.start.clone(), pick(b)))
        .collect()
}

/// The two review-rate lines (first-pass LGTM, changes needed) per bucket.
pub(super) fn review_rate_series(trends: &InsightsTrends, accent: Accent) -> Vec<LineSeries> {
    vec![
        LineSeries {
            label: "first-pass".to_string(),
            values: rate_spark(&trends.buckets, |b| b.first_pass_lgtm_tickets),
            color: Some(accent.rgb()),
        },
        LineSeries {
            label: "changes".to_string(),
            values: rate_spark(&trends.buckets, |b| b.changes_needed_tickets),
            color: Some(WARNING_RGB),
        },
    ]
}

const TREND_CHART_HEIGHT: i32 = 150;

pub(super) fn build_trends_section(resp: &InsightsResponse, accent: Accent) -> gtk4::Box {
    let trends = &resp.trends;
    let noun = bucket_noun(trends);
    let (card, body) = section_card(
        "TRENDS",
        Some(&format!(
            "per {noun} · landed tickets, review loop, worker time, cycle"
        )),
    );
    body.set_spacing(14);
    let chart = |title: String, data: Vec<(String, i64)>, format: ChartValueFormat| {
        let c = BarChart::new();
        c.set_accent(accent);
        c.set_chart(&title, &data);
        c.set_value_format(format);
        c.set_height(TREND_CHART_HEIGHT);
        c
    };

    if trends.buckets.is_empty() {
        // Server predates trends: chart its per-day maps instead.
        let done = chart(
            "Tickets done / day".to_string(),
            series_data(&resp.throughput.done_tickets_per_day),
            ChartValueFormat::Count,
        );
        let worker = chart(
            "Worker hours / day".to_string(),
            series_data(&resp.workforce.worker_seconds_per_day),
            ChartValueFormat::SecondsAsHours,
        );
        body.append(&chart_pair(done.widget(), worker.widget()));
        return card;
    }

    let labels = bucket_labels(trends);
    let landed = chart(
        format!("Landed tickets / {noun}"),
        bucket_bars(trends, |b| b.landed_tickets),
        ChartValueFormat::Count,
    );
    let rates = BarChart::new();
    rates.set_accent(accent);
    rates.set_line_chart(
        &format!("Review outcome rate / {noun}"),
        &labels,
        &review_rate_series(trends, accent),
    );
    rates.set_line_scale_max(Some(1.0));
    rates.set_value_format(ChartValueFormat::Percent);
    rates.set_height(TREND_CHART_HEIGHT);
    body.append(&chart_pair(landed.widget(), rates.widget()));

    let worker = chart(
        format!("Worker hours / {noun}"),
        bucket_bars(trends, |b| b.worker_seconds),
        ChartValueFormat::SecondsAsHours,
    );
    let cycle = BarChart::new();
    cycle.set_accent(accent);
    cycle.set_line_chart(
        &format!("Median cycle time / {noun}"),
        &labels,
        &[LineSeries {
            label: "Ready → Done".to_string(),
            values: trends
                .buckets
                .iter()
                .map(|b| b.median_cycle_seconds)
                .collect(),
            color: None,
        }],
    );
    cycle.set_value_format(ChartValueFormat::Duration);
    cycle.set_height(TREND_CHART_HEIGHT);
    body.append(&chart_pair(worker.widget(), cycle.widget()));
    card
}

pub(super) fn build_throughput_section(resp: &InsightsResponse) -> gtk4::Box {
    let (card, body) = section_card("THROUGHPUT", None);
    let t = &resp.throughput;
    metric_row(
        &body,
        "Done tickets",
        &t.done_tickets.to_string(),
        Some(&format!("{}/h", format_rate(t.done_per_hour))),
    );
    metric_row(&body, "Landed commits", &t.landed_commits.to_string(), None);
    let median = median_sample_text(t.median_ready_to_done_seconds, t.ready_to_done_tickets);
    metric_row(&body, "Median Ready → Done", &median, None);
    card
}

/// Quota percentages are absolute provider limits (0-100%) and are charted
/// separately from tokens and dollars, which are relative across harnesses.
pub(super) fn quota_chart_data(
    harnesses: &[InsightsHarnessSpend],
) -> (Vec<(String, i64)>, Vec<String>) {
    let mut rows = Vec::new();
    let mut labels = Vec::new();
    for harness in harnesses {
        let name = harness.display_label();
        for (suffix, pct) in [
            ("wk", harness.weekly_percent),
            ("ses", harness.session_percent),
            ("mo", harness.monthly_percent),
        ] {
            if let Some(pct) = pct {
                rows.push((format!("{name} {suffix}"), pct.round() as i64));
                labels.push(format_percent(pct));
            }
        }
    }
    (rows, labels)
}

pub(super) fn token_chart_data(
    harnesses: &[InsightsHarnessSpend],
) -> (Vec<(String, i64)>, Vec<String>) {
    let mut rows = Vec::new();
    let mut labels = Vec::new();
    for harness in harnesses {
        if let Some(tokens) = &harness.tokens {
            rows.push((
                format!("{} tokens", harness.display_label()),
                tokens.total.max(0),
            ));
            labels.push(format!("{} tok", format_tokens(tokens.total)));
        }
    }
    (rows, labels)
}

pub(super) fn cost_chart_data(
    harnesses: &[InsightsHarnessSpend],
) -> (Vec<(String, i64)>, Vec<String>) {
    let max_cost = harnesses
        .iter()
        .filter_map(|h| h.cost_usd.filter(|c| *c > 0.0))
        .fold(0.0_f64, f64::max);
    let mut rows = Vec::new();
    let mut labels = Vec::new();
    for harness in harnesses {
        if let Some(cost) = harness.cost_usd.filter(|c| *c >= 0.0) {
            let bar = if max_cost > 0.0 {
                ((cost / max_cost) * 100.0).round() as i64
            } else {
                0
            };
            rows.push((format!("{} cost", harness.display_label()), bar));
            labels.push(format_cost(cost));
        }
    }
    (rows, labels)
}

pub(super) fn spend_scope_note(resp: &InsightsResponse) -> String {
    let scope = if resp.spend.scope.is_empty() {
        "machine-wide"
    } else {
        resp.spend.scope.as_str()
    };
    if resp.spend.window_days > 0 {
        format!("global ({scope}) · last {}d", resp.spend.window_days)
    } else {
        format!("global ({scope})")
    }
}

pub(super) fn reliability_scope_note(resp: &InsightsResponse) -> String {
    let scope = if resp.reliability.scope.is_empty() {
        "server-wide"
    } else {
        resp.reliability.scope.as_str()
    };
    format!("global ({scope}) · Errors board")
}

pub(super) fn build_spend_section(resp: &InsightsResponse, accent: Accent) -> gtk4::Box {
    let note = spend_scope_note(resp);
    let (card, body) = section_card("SPEND", Some(&note));
    if resp.spend.harnesses.is_empty() {
        metric_row(&body, "Harnesses", "—", None);
    } else {
        for harness in &resp.spend.harnesses {
            metric_row(
                &body,
                &harness.display_label(),
                &harness.summary_text(),
                None,
            );
        }
        let (quota_rows, quota_labels) = quota_chart_data(&resp.spend.harnesses);
        if !quota_rows.is_empty() {
            let chart = BarChart::new();
            chart.set_accent(accent);
            chart.set_horizontal_chart("Quota usage (%)", &quota_rows);
            chart.set_scale_max(Some(100));
            chart.set_value_labels(&quota_labels);
            body.append(chart.widget());
        }
        let (token_rows, token_labels) = token_chart_data(&resp.spend.harnesses);
        if !token_rows.is_empty() {
            let chart = BarChart::new();
            chart.set_accent(accent);
            chart.set_horizontal_chart("Tokens (relative to largest source)", &token_rows);
            chart.set_value_labels(&token_labels);
            body.append(chart.widget());
        }
        let (cost_rows, cost_labels) = cost_chart_data(&resp.spend.harnesses);
        if !cost_rows.is_empty() {
            let chart = BarChart::new();
            chart.set_accent(accent);
            chart.set_horizontal_chart("Cost (relative to largest source)", &cost_rows);
            chart.set_scale_max(Some(100));
            chart.set_value_labels(&cost_labels);
            body.append(chart.widget());
        }
    }
    card
}

pub(super) fn build_quality_section(resp: &InsightsResponse, accent: Accent) -> gtk4::Box {
    let (card, body) = section_card("QUALITY LOOP", None);
    let q = &resp.quality_loop;
    metric_row(
        &body,
        "Auto-review rounds",
        &q.auto_review_rounds.to_string(),
        (q.auto_review_max_round > 0)
            .then(|| format!("max round {}", q.auto_review_max_round))
            .as_deref(),
    );
    metric_row(&body, "LGTM", &q.auto_review_lgtm.to_string(), None);
    metric_row(
        &body,
        "Changes needed",
        &q.auto_review_changes_needed.to_string(),
        None,
    );
    metric_row(
        &body,
        "Auto-review errors",
        &q.auto_review_errors.to_string(),
        None,
    );
    metric_row(&body, "Review notes", &q.review_notes.to_string(), None);

    let outcome_chart = BarChart::new();
    outcome_chart.set_accent(accent);
    outcome_chart.set_stacked_chart(
        "Auto-review outcomes",
        &[
            ("LGTM".to_string(), q.auto_review_lgtm),
            ("Changes".to_string(), q.auto_review_changes_needed),
            ("Errors".to_string(), q.auto_review_errors),
        ],
    );
    body.append(outcome_chart.widget());
    card
}

pub(super) fn build_efficiency_section(resp: &InsightsResponse) -> gtk4::Box {
    let (card, body) = section_card(
        "EFFICIENCY",
        Some("review loop · per landed ticket · exceptions: 7d vs prior 28d"),
    );
    let e = &resp.efficiency;
    metric_row(&body, "Landed tickets", &e.landed_tickets.to_string(), None);
    metric_row(
        &body,
        "Review timeout",
        &format_rate_with_n(e.timeout_rate, e.timeout_tickets, e.landed_tickets),
        None,
    );
    metric_row(
        &body,
        "Changes needed",
        &format_rate_with_n(
            e.changes_needed_rate,
            e.changes_needed_tickets,
            e.landed_tickets,
        ),
        None,
    );
    metric_row(
        &body,
        "First-pass LGTM",
        &format_rate_with_n(
            e.first_pass_lgtm_rate,
            e.first_pass_lgtm_tickets,
            e.landed_tickets,
        ),
        None,
    );
    metric_row(
        &body,
        "Rounds / ticket",
        &format_rounds_per_ticket(e.rounds_per_ticket, e.rounds, e.landed_tickets),
        None,
    );
    metric_row(
        &body,
        "Ready → Doing",
        &format_median_with_n(e.median_ready_to_doing_seconds, e.ready_to_doing_tickets),
        None,
    );
    metric_row(
        &body,
        "Doing → Review",
        &format_median_with_n(e.median_doing_to_review_seconds, e.doing_to_review_tickets),
        None,
    );
    metric_row(
        &body,
        "Review → Done",
        &format_median_with_n(e.median_review_to_done_seconds, e.review_to_done_tickets),
        None,
    );
    for ex in &e.exceptions {
        let detail = format!(
            "n {}/{} · {}",
            ex.baseline_n,
            ex.current_n,
            ex.ticket_slugs.join(", ")
        );
        let value = format!(
            "{} → {}",
            format_exception_value(&ex.metric, ex.baseline),
            format_exception_value(&ex.metric, ex.current)
        );
        metric_row(
            &body,
            &format!("Exception {}", ex.metric),
            &value,
            Some(&detail),
        );
    }
    card
}

/// Builds compact horizontal harness-slot rows: capped harnesses use
/// `used / limit`, uncapped ones scale against the busiest uncapped harness.
pub(super) fn workforce_slot_data(
    harnesses: &[InsightsHarnessWorkforce],
) -> (Vec<(String, i64)>, Vec<String>) {
    let max_uncapped = harnesses
        .iter()
        .filter(|h| h.limit.is_none())
        .map(|h| h.used.max(0))
        .max()
        .unwrap_or(0);
    let mut rows = Vec::new();
    let mut labels = Vec::new();
    for harness in harnesses {
        let value = match harness.limit {
            Some(limit) if limit > 0 => (harness.usage_fraction() * 100.0).round() as i64,
            Some(_) => 0,
            None if max_uncapped > 0 => {
                ((harness.used.max(0) as f64 / max_uncapped as f64) * 100.0).round() as i64
            }
            None => 0,
        };
        rows.push((harness.display_label(), value));
        labels.push(harness.usage_text());
    }
    (rows, labels)
}

pub(super) fn build_workforce_section(resp: &InsightsResponse, accent: Accent) -> gtk4::Box {
    let (card, body) = section_card("WORKFORCE", None);
    let w = &resp.workforce;
    metric_row(
        &body,
        "Worker hours",
        &format_human_duration(w.worker_seconds as f64),
        Some(&format!("{:.1}h", w.worker_hours)),
    );
    metric_row(
        &body,
        "Sessions started",
        &w.sessions_started.to_string(),
        None,
    );
    metric_row(
        &body,
        "Sessions stopped",
        &w.sessions_stopped.to_string(),
        None,
    );
    for harness in &w.harnesses {
        let detail = match harness.limit {
            Some(limit) if limit > 0 => Some(format_percent(harness.usage_fraction() * 100.0)),
            Some(_) => Some("0%".to_string()),
            None => None,
        };
        metric_row(
            &body,
            &harness.display_label(),
            &harness.usage_text(),
            detail.as_deref(),
        );
    }
    let (rows, labels) = workforce_slot_data(&w.harnesses);
    let slots_chart = BarChart::new();
    slots_chart.set_accent(accent);
    slots_chart.set_horizontal_chart("Harness slots", &rows);
    slots_chart.set_scale_max(Some(100));
    slots_chart.set_value_labels(&labels);
    body.append(slots_chart.widget());
    card
}

pub(super) fn build_reliability_section(resp: &InsightsResponse) -> gtk4::Box {
    let note = reliability_scope_note(resp);
    let (card, body) = section_card("RELIABILITY", Some(&note));
    let r = &resp.reliability;
    metric_row(
        &body,
        "Error tickets filed",
        &r.error_tickets_filed.to_string(),
        None,
    );
    metric_row(
        &body,
        "Closed as noise",
        &format!(
            "{} / {}",
            r.error_tickets_closed_as_noise, r.error_tickets_noise_total
        ),
        Some("closed / noise-tagged"),
    );
    card
}
