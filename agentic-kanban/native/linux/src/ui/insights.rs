use super::chart::{BarChart, ChartValueFormat, LineSeries, WARNING_RGB};
use crate::api::{
    format_cost, format_human_duration, format_percent, format_rate, format_tokens,
    InsightsHarnessSpend, InsightsHarnessWorkforce, InsightsResponse, InsightsTrendBucket,
    InsightsTrendTotals, InsightsTrends, InsightsWindow, ModelComparison, ModelDistribution,
};
use crate::theme::Accent;
use crate::ui::widgets::studio_dropdown;
use crate::ui::{clear_box, StudioWindow, TopView};
use gtk4::prelude::*;
use std::cell::RefCell;
use std::collections::{BTreeMap, BTreeSet};
use std::rc::Rc;

/// Default Insights report window: 7 days, so per-day charts carry a week of
/// buckets instead of two partial days at 24h.
pub const DEFAULT_INSIGHTS_HOURS: i64 = 7 * 24;

/// Report windows offered by the picker, as (label, hours). 90d is the
/// server's maximum window.
pub const INSIGHTS_WINDOWS: [(&str, i64); 4] = [
    ("24h", 24),
    ("7d", 7 * 24),
    ("30d", 30 * 24),
    ("90d", 90 * 24),
];

/// Hours for the picker's selected index (unknown indexes fall back to the
/// default window).
pub fn insights_window_hours(index: u32) -> i64 {
    INSIGHTS_WINDOWS
        .get(index as usize)
        .map_or(DEFAULT_INSIGHTS_HOURS, |(_, hours)| *hours)
}

/// Picker index showing `hours`, or the default window's index.
pub fn insights_window_index(hours: i64) -> u32 {
    let find = |h: i64| INSIGHTS_WINDOWS.iter().position(|(_, wh)| *wh == h);
    find(hours)
        .or_else(|| find(DEFAULT_INSIGHTS_HOURS))
        .unwrap_or(0) as u32
}

/// Short window label (`7d`, `24h`) used in "vs prev" captions.
fn window_label(hours: i64) -> String {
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

pub struct InsightsWidgets {
    pub root: gtk4::Stack,
    pub retry: gtk4::Button,
    pub scope_label: gtk4::Label,
    pub window_dropdown: gtk4::DropDown,
    pub sections_box: gtk4::Box,
    model_category: Rc<RefCell<String>>,
    model_box: gtk4::Box,
}

fn section_card(label: &str, note: Option<&str>) -> (gtk4::Box, gtk4::Box) {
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

fn metric_row(body: &gtk4::Box, label: &str, value: &str, detail: Option<&str>) {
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

fn chart_pair(left: &impl IsA<gtk4::Widget>, right: &impl IsA<gtk4::Widget>) -> gtk4::Box {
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

/// Whether a KPI moving up is good news, bad news, or neither.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Better {
    Up,
    Down,
}

/// How a period-over-period delta reads: improving, regressing or flat.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum DeltaTone {
    Good,
    Bad,
    Flat,
}

impl DeltaTone {
    fn css_class(self) -> &'static str {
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
fn count_delta(current: i64, previous: i64, better: Better) -> (String, DeltaTone) {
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
fn rate_delta(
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
fn duration_delta(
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

fn ratio(numerator: i64, denominator: i64) -> Option<f64> {
    (denominator > 0).then(|| numerator as f64 / denominator as f64)
}

/// One headline stat card: value, caption, delta vs the previous window and a
/// sparkline over the trend buckets.
#[derive(Clone, Debug, PartialEq)]
struct Kpi {
    label: &'static str,
    value: String,
    caption: String,
    delta: Option<(String, DeltaTone)>,
    spark: Vec<Option<f64>>,
    spark_max: Option<f64>,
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

fn kpi_cards(resp: &InsightsResponse) -> Vec<Kpi> {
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

fn build_kpi_row(resp: &InsightsResponse, accent: Accent) -> gtk4::FlowBox {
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

fn bucket_noun(trends: &InsightsTrends) -> &'static str {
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
fn bucket_bars(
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
fn review_rate_series(trends: &InsightsTrends, accent: Accent) -> Vec<LineSeries> {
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

fn build_trends_section(resp: &InsightsResponse, accent: Accent) -> gtk4::Box {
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

pub fn build_insights_page() -> InsightsWidgets {
    let root = gtk4::Stack::builder()
        .transition_type(gtk4::StackTransitionType::None)
        .hhomogeneous(false)
        .vhomogeneous(false)
        .hexpand(true)
        .vexpand(true)
        .css_classes(["pane-insights"])
        .build();

    // Graceful empty/loading state
    let empty_outer = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .halign(gtk4::Align::Center)
        .valign(gtk4::Align::Center)
        .hexpand(true)
        .vexpand(true)
        .spacing(12)
        .width_request(560)
        .css_classes(["studio-empty-state"])
        .build();

    let empty_heading = gtk4::Label::builder()
        .label("No insights yet")
        .css_classes(["placeholder-heading"])
        .halign(gtk4::Align::Start)
        .build();

    let empty_desc = gtk4::Label::builder()
        .label("Connect to a kanban server to see trends in landed tickets, review outcomes, worker time and cycle time, plus spend, workforce and reliability, over the last 24 hours to 90 days.")
        .css_classes(["text-dim", "mono"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .max_width_chars(68)
        .build();

    empty_outer.append(&empty_heading);
    empty_outer.append(&empty_desc);

    // Populated content view
    let content = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(10)
        .hexpand(true)
        .vexpand(true)
        .css_classes(["insights-content"])
        .build();

    let header_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(14)
        .valign(gtk4::Align::Center)
        .build();

    let title_label = gtk4::Label::builder()
        .label("Insights")
        .css_classes(["screen-title"])
        .halign(gtk4::Align::Start)
        .build();

    let subtitle_label = gtk4::Label::builder()
        .label("trends, review loop, spend, workforce, reliability")
        .css_classes(["screen-subtitle"])
        .halign(gtk4::Align::Start)
        .build();

    let scope_label = gtk4::Label::builder()
        .label("")
        .css_classes(["mono", "text-dim"])
        .halign(gtk4::Align::Start)
        .build();

    let header_spacer = gtk4::Box::builder().hexpand(true).build();

    let window_labels: Vec<&str> = INSIGHTS_WINDOWS.iter().map(|(label, _)| *label).collect();
    let window_dropdown = studio_dropdown(&window_labels);
    window_dropdown.set_tooltip_text(Some("Report window"));
    window_dropdown.set_selected(insights_window_index(DEFAULT_INSIGHTS_HOURS));

    header_row.append(&title_label);
    header_row.append(&subtitle_label);
    header_row.append(&scope_label);
    header_row.append(&header_spacer);
    header_row.append(&window_dropdown);

    let sections_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(18)
        .hexpand(true)
        .build();

    content.append(&header_row);
    let model_box = gtk4::Box::new(gtk4::Orientation::Vertical, 0);
    content.append(&model_box);
    content.append(&sections_box);

    let scroll = gtk4::ScrolledWindow::builder()
        .hexpand(true)
        .vexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::Never)
        .child(&content)
        .build();

    root.add_named(&empty_outer, Some("empty"));
    root.add_named(&scroll, Some("content"));
    root.set_visible_child_name("empty");

    InsightsWidgets {
        retry: gtk4::Button::new(),
        root,
        scope_label,
        window_dropdown,
        sections_box,
        model_category: Rc::new(RefCell::new(String::new())),
        model_box,
    }
}

impl StudioWindow {
    pub(super) fn render_insights_page(self: &Rc<Self>) {
        if self.state.borrow().top_view != TopView::Insights {
            return;
        }
        let (key, hours, accent, filtered, response, warning) = {
            let st = self.state.borrow();
            let hours = st.insights_hours;
            let filtered = st.selected_project_filter.is_some();
            let key = (st.selected_project_filter.unwrap_or(0), hours);
            (
                key,
                hours,
                st.config.accent,
                filtered,
                st.insights_by_board.get(&key).and_then(|l| l.value.clone()),
                st.insights_by_board
                    .get(&key)
                    .and_then(|l| l.warning("Insights")),
            )
        };
        super::show_report_warning(&self.insights.retry, warning.into_iter().collect());
        let Some(resp) = response.filter(|r| r.window.hours == hours) else {
            self.insights.root.set_visible_child_name("empty");
            *self.last_rendered_insights.borrow_mut() = None;
            return;
        };
        self.insights.root.set_visible_child_name("content");
        self.insights
            .scope_label
            .set_text(&window_scope_text(&resp.window, filtered));

        let render_key = (key.0, key.1, resp.clone());
        if self.last_rendered_insights.borrow().as_ref() == Some(&render_key) {
            return;
        }
        let rebuild_models =
            self.last_rendered_insights
                .borrow()
                .as_ref()
                .is_none_or(|(board, hours, prev)| {
                    (*board, *hours) != key || prev.model_efficiency != resp.model_efficiency
                });
        *self.last_rendered_insights.borrow_mut() = Some(render_key);
        if rebuild_models {
            clear_box(&self.insights.model_box);
            self.insights
                .model_box
                .append(&self.build_model_comparisons(&resp));
        }

        clear_box(&self.insights.sections_box);
        let sections = &self.insights.sections_box;
        sections.append(&build_kpi_row(&resp, accent));
        sections.append(&build_trends_section(&resp, accent));
        // Two independent columns so a long section doesn't leave a gap
        // beside a short one.
        let column = |cards: &[gtk4::Box]| {
            let col = gtk4::Box::builder()
                .orientation(gtk4::Orientation::Vertical)
                .spacing(18)
                .hexpand(true)
                .build();
            for card in cards {
                col.append(card);
            }
            col
        };
        let left = column(&[
            build_throughput_section(&resp),
            build_quality_section(&resp, accent),
            build_spend_section(&resp, accent),
        ]);
        let right = column(&[
            build_efficiency_section(&resp),
            build_workforce_section(&resp, accent),
            build_reliability_section(&resp),
        ]);
        sections.append(&chart_pair(&left, &right));
    }
}

impl StudioWindow {
    fn build_model_comparisons(self: &Rc<Self>, resp: &InsightsResponse) -> gtk4::Box {
        let (card, body) = section_card("MODEL EFFICIENCY & TURNAROUND", Some("Landed cohort"));
        let evidence = &resp.model_efficiency;
        let Some(groups) = evidence.comparisons.as_ref() else {
            model_note(&body, "Model comparisons are unavailable on this server.");
            return card;
        };
        model_note(
            &body,
            &format!(
                "{} landed · {} with turns · {} mixed-model (landed or unfinished) · {} unfinished",
                evidence.landed_tickets,
                evidence.tickets_with_turn_evidence,
                evidence.mixed_model_tickets,
                evidence.unfinished_tickets,
            ),
        );
        if groups.is_empty() {
            model_note(&body, "No tickets landed in this window.");
            return card;
        }
        model_note(&body, "Compare only within a project, category and window. Median / p90 (n = measured tickets).");
        model_note(&body, "Waiting is elapsed time not covered by observed activity. Token averages include known usage only.");
        let categories: Vec<_> = groups
            .iter()
            .map(|g| g.task_category.as_str())
            .collect::<BTreeSet<_>>()
            .into_iter()
            .map(str::to_string)
            .collect();
        let mut options = vec!["All categories (shown separately)"];
        options.extend(categories.iter().map(String::as_str));
        let dropdown = studio_dropdown(&options);
        dropdown.set_tooltip_text(Some("Task category"));
        dropdown.update_property(&[gtk4::accessible::Property::Label("Task category")]);
        let selected = self.insights.model_category.borrow().clone();
        dropdown.set_selected(
            categories
                .iter()
                .position(|c| c == &selected)
                .map_or(0, |index| index as u32 + 1),
        );
        body.append(&dropdown);

        let content = gtk4::Box::new(gtk4::Orientation::Vertical, 12);
        body.append(&content);
        let groups = groups.clone();
        let category = self.insights.model_category.clone();
        let weak = Rc::downgrade(self);
        let render = move |dropdown: &gtk4::DropDown| {
            clear_box(&content);
            let filter = dropdown
                .selected()
                .checked_sub(1)
                .and_then(|index| categories.get(index as usize))
                .map(String::as_str);
            *category.borrow_mut() = filter.unwrap_or_default().to_string();
            let Some(s) = weak.upgrade() else { return };
            for group in groups
                .iter()
                .filter(|g| filter.is_none_or(|c| c == g.task_category))
            {
                content.append(&s.model_comparison_card(group));
            }
        };
        render(&dropdown);
        dropdown.connect_selected_notify(render);
        card
    }

    fn model_comparison_card(self: &Rc<Self>, g: &ModelComparison) -> gtk4::Box {
        let project = {
            let st = self.state.borrow();
            st.boards.iter().find(|b| b.id == g.board_id).map_or_else(
                || format!("Board {}", g.board_id),
                |b| crate::protocol::project_label(b, st.director_board.as_ref()),
            )
        };
        let (card, body) = section_card(&format!("{project} / {}", g.task_category), None);
        let driver = if g.mixed_harness {
            "Mixed harnesses"
        } else {
            g.harness.as_deref().unwrap_or("Unknown harness")
        };
        let model = if g.mixed_model {
            "Mixed models"
        } else {
            g.observed_model.as_deref().unwrap_or("Unattributed model")
        };
        let small = if g.small_sample {
            " · Small sample"
        } else {
            ""
        };
        metric_row(
            &body,
            &format!("{driver} · {model}"),
            &format!("{} landed{small}", g.sample_size),
            None,
        );
        model_note(
            &body,
            &format!(
                "{}/{} reviewed · {}/{} reviewer timeouts · {}/{} needed rework",
                g.reviewed_tickets,
                g.sample_size,
                g.reviewer_timeouts,
                g.reviewed_tickets,
                g.changes_requested,
                g.reviewed_tickets,
            ),
        );
        model_note(&body, &format!(
            "{} without turns · {} missing some/all model evidence · {} missing some/all token evidence",
            g.missing_turn_evidence_tickets, g.incomplete_model_tickets, g.incomplete_token_tickets,
        ));
        for (label, d, render) in [
            (
                "Dispatch → landed",
                &g.turnaround_seconds,
                format_human_duration as fn(f64) -> String,
            ),
            ("Active", &g.active_seconds, format_human_duration),
            ("Waiting", &g.waiting_seconds, format_human_duration),
            ("Review rounds", &g.review_rounds, |n| format!("{n}")),
        ] {
            metric_row(&body, label, &distribution_text(d, render), None);
        }
        metric_row(
            &body,
            "Tokens per landed ticket",
            &format_tokens_per_landed_ticket(g.tokens_per_landed_ticket),
            Some(&format!("{}/{} with usage", g.token_tickets, g.sample_size)),
        );

        let expander =
            gtk4::Expander::new(Some(&format!("Supporting tickets ({})", g.sample_size)));
        let weak = Rc::downgrade(self);
        let tickets = g.tickets.clone();
        let board_id = g.board_id;
        expander.connect_expanded_notify(move |expander| {
            if !expander.is_expanded() || expander.child().is_some() {
                return;
            }
            let rows = gtk4::Box::new(gtk4::Orientation::Vertical, 6);
            for ticket in &tickets {
                let slug = ticket.slug.clone();
                let ticket_id = weak.upgrade().and_then(|s| {
                    let st = s.state.borrow();
                    st.board_states.get(&board_id)?.tickets.iter().find(|t| t.slug == slug).map(|t| t.id)
                });
                if let Some(ticket_id) = ticket_id {
                    let link = gtk4::Button::with_label(&slug);
                    link.set_halign(gtk4::Align::Start);
                    let weak = weak.clone();
                    link.connect_clicked(move |_| {
                        if let Some(s) = weak.upgrade() {
                            s.set_top_view(TopView::Board);
                            s.open_ticket(board_id, ticket_id, Some(super::TicketTab::Info));
                        }
                    });
                    rows.append(&link);
                } else {
                    model_note(&rows, &slug);
                }
                model_note(&rows, &format!(
                    "{} → {}  |  Wall {} · active {} · waiting {} · rounds {}{}{}",
                    ticket.first_dispatch_at.as_deref().unwrap_or("Dispatch unavailable"),
                    ticket.landed_at, model_duration(ticket.turnaround_seconds), model_duration(ticket.active_seconds),
                    model_duration(ticket.waiting_seconds),
                    ticket.review_rounds.map_or_else(|| "unreviewed".into(), |n| n.to_string()),
                    if ticket.reviewer_timeout { " · Timeout" } else { "" },
                    if ticket.changes_requested { " · Rework" } else { "" },
                ));
                model_note(&rows, &format!(
                    "Requested: {} · Observed: {} · Tokens: {} ({}/{} turns) · {}/{} turns lack model",
                    join_models(&ticket.requested_models), join_models(&ticket.observed_models),
                    ticket.total_tokens.map_or_else(|| "—".into(), |n| n.to_string()),
                    ticket.turns_with_tokens, ticket.turns, ticket.turns_without_model, ticket.turns,
                ));
            }
            expander.set_child(Some(&rows));
        });
        body.append(&expander);
        card
    }
}

fn join_models(models: &[String]) -> String {
    if models.is_empty() {
        "—".into()
    } else {
        models.join(", ")
    }
}

fn model_duration(seconds: Option<f64>) -> String {
    seconds.map_or_else(|| "—".into(), format_human_duration)
}

fn format_tokens_per_landed_ticket(value: Option<f64>) -> String {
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

fn distribution_text(d: &ModelDistribution, render: fn(f64) -> String) -> String {
    let fmt = |v: Option<f64>| v.map_or_else(|| "—".into(), render);
    format!("{} / {} (n={})", fmt(d.median), fmt(d.p90), d.n)
}

fn model_note(body: &gtk4::Box, text: &str) {
    body.append(
        &gtk4::Label::builder()
            .label(text)
            .halign(gtk4::Align::Start)
            .xalign(0.0)
            .wrap(true)
            .selectable(true)
            .css_classes(["mono", "text-dim", "insights-row"])
            .build(),
    );
}

fn window_scope_text(window: &InsightsWindow, filtered: bool) -> String {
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

fn median_sample_text(seconds: Option<f64>, n: i64) -> String {
    match seconds {
        Some(seconds) => format!("{} (n={})", format_human_duration(seconds), n),
        None => "—".to_string(),
    }
}

fn series_data(series: &BTreeMap<String, i64>) -> Vec<(String, i64)> {
    series
        .iter()
        .map(|(day, count)| (day.clone(), *count))
        .collect()
}

fn build_throughput_section(resp: &InsightsResponse) -> gtk4::Box {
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
fn quota_chart_data(harnesses: &[InsightsHarnessSpend]) -> (Vec<(String, i64)>, Vec<String>) {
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

fn token_chart_data(harnesses: &[InsightsHarnessSpend]) -> (Vec<(String, i64)>, Vec<String>) {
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

fn cost_chart_data(harnesses: &[InsightsHarnessSpend]) -> (Vec<(String, i64)>, Vec<String>) {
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

fn spend_scope_note(resp: &InsightsResponse) -> String {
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

fn reliability_scope_note(resp: &InsightsResponse) -> String {
    let scope = if resp.reliability.scope.is_empty() {
        "server-wide"
    } else {
        resp.reliability.scope.as_str()
    };
    format!("global ({scope}) · Errors board")
}

fn build_spend_section(resp: &InsightsResponse, accent: Accent) -> gtk4::Box {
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

fn build_quality_section(resp: &InsightsResponse, accent: Accent) -> gtk4::Box {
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

fn format_rate_with_n(rate: Option<f64>, numerator: i64, denominator: i64) -> String {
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

fn format_rounds_per_ticket(rate: Option<f64>, rounds: i64, tickets: i64) -> String {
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

fn format_median_with_n(seconds: Option<f64>, n: i64) -> String {
    match seconds {
        Some(seconds) => format!("{} (n={})", format_human_duration(seconds), n),
        None => format!("— (n={})", n),
    }
}

fn format_exception_value(metric: &str, value: f64) -> String {
    if metric.ends_with("_rate") {
        format_percent(value * 100.0)
    } else if metric.ends_with("_seconds") {
        format_human_duration(value)
    } else {
        format_rate(value)
    }
}

fn build_efficiency_section(resp: &InsightsResponse) -> gtk4::Box {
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
fn workforce_slot_data(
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

fn build_workforce_section(resp: &InsightsResponse, accent: Accent) -> gtk4::Box {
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

fn build_reliability_section(resp: &InsightsResponse) -> gtk4::Box {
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

#[cfg(test)]
mod tests {
    use super::*;
    use crate::api::InsightsResponse;

    #[test]
    fn tokens_per_landed_ticket_is_rounded_with_thousands_separators() {
        assert_eq!(format_tokens_per_landed_ticket(None), "—");
        assert_eq!(format_tokens_per_landed_ticket(Some(40_000.0)), "40,000");
        assert_eq!(format_tokens_per_landed_ticket(Some(40_000.6)), "40,001");
        assert_eq!(format_tokens_per_landed_ticket(Some(999.4)), "999");
        assert_eq!(
            format_tokens_per_landed_ticket(Some(1_234_567.0)),
            "1,234,567"
        );
    }

    #[test]
    fn model_evidence_decodes_partial_and_mixed_without_inventing_zeros() {
        let response: InsightsResponse = serde_json::from_str(
            r#"{
            "model_efficiency": {"landed_tickets":1, "comparisons":[{
                "board_id":4, "task_category":"bug", "harness":"codex", "mixed_model":true,
                "sample_size":1, "small_sample":true,
                "turnaround_seconds":{"n":1,"median":120,"p90":120},
                "active_seconds":{"n":0},
                "tickets":[{"slug":"fix","observed_models":["a","b"],"review_rounds":0}]
            }]}
        }"#,
        )
        .expect("parse model comparison");
        let groups = response
            .model_efficiency
            .comparisons
            .expect("comparison rows");
        let group = &groups[0];
        assert!(group.mixed_model && group.small_sample);
        assert_eq!(group.tickets[0].review_rounds, Some(0));
        assert_eq!(
            distribution_text(&group.active_seconds, format_human_duration),
            "— / — (n=0)"
        );
        assert_eq!(
            distribution_text(&group.turnaround_seconds, format_human_duration),
            "2m / 2m (n=1)"
        );

        let empty: InsightsResponse =
            serde_json::from_str(r#"{"model_efficiency":{"comparisons":[]}}"#)
                .expect("parse empty evidence");
        assert_eq!(empty.model_efficiency.comparisons, Some(vec![]));
        assert_eq!(
            InsightsResponse::default().model_efficiency.comparisons,
            None
        );
    }

    fn sample_response() -> InsightsResponse {
        serde_json::from_str(
            r#"{
                "generated_at": "2026-12-17T12:00:00Z",
                "window": {"hours": 168, "since": "2026-12-10T12:00:00Z",
                           "until": "2026-12-17T12:00:00Z", "scope": "boards",
                           "board_ids": [30]},
                "throughput": {"done_tickets": 3, "done_per_hour": 0.125,
                               "done_tickets_per_day": {"2026-12-17": 3},
                               "landed_commits": 4,
                               "landed_commits_per_day": {"2026-12-17": 4},
                               "ready_to_done_tickets": 3,
                               "median_ready_to_done_seconds": 8100},
                "spend": {"scope": "machine-wide", "window_days": 1, "harnesses": [
                    {"id": "claude", "label": "Claude Code", "percent_only": true,
                     "weekly_percent": 40, "session_percent": 12},
                    {"id": "opencode", "label": "OpenCode", "window_days": 7,
                     "cost_usd": 1.5,
                     "tokens": {"total": 2500}}
                ]},
                "quality_loop": {"auto_review_rounds": 5, "auto_review_lgtm": 3,
                                 "auto_review_changes_needed": 1,
                                 "auto_review_errors": 1, "auto_review_max_round": 2,
                                 "review_notes": 4},
                "efficiency": {"landed_tickets": 10, "timeout_tickets": 1,
                               "timeout_rate": 0.1, "changes_needed_tickets": 1,
                               "changes_needed_rate": 0.1, "first_pass_lgtm_tickets": 8,
                               "first_pass_lgtm_rate": 0.8, "rounds": 10,
                               "rounds_per_ticket": 1.0,
                               "median_ready_to_doing_seconds": 3600,
                               "ready_to_doing_tickets": 10,
                               "median_doing_to_review_seconds": 7200,
                               "doing_to_review_tickets": 10,
                               "median_review_to_done_seconds": 10800,
                               "review_to_done_tickets": 10,
                               "exceptions": [{"metric": "timeout_rate", "current": 0.1,
                                               "baseline": 0.0, "delta": 0.1,
                                               "current_n": 10, "baseline_n": 10,
                                               "ticket_slugs": ["cur-timeout"]}]},
                "workforce": {"worker_seconds": 9000, "worker_hours": 2.5,
                              "worker_seconds_per_day": {"2026-12-16": 3600, "2026-12-17": 5400},
                              "sessions_started": 6, "sessions_stopped": 5,
                              "harnesses": [
                                  {"id": "claude", "label": "Claude Code",
                                   "used": 1, "limit": 2}
                              ]},
                "reliability": {"scope": "server-wide", "error_board_id": 30,
                                "error_tickets_filed": 8,
                                "error_tickets_closed_as_noise": 3,
                                "error_tickets_noise_total": 5},
                "trends": {"bucket": "day",
                           "buckets": [
                               {"start": "2026-12-16", "days": 1, "landed_tickets": 0,
                                "worker_seconds": 3600},
                               {"start": "2026-12-17", "days": 1, "landed_tickets": 4,
                                "first_pass_lgtm_tickets": 3, "changes_needed_tickets": 1,
                                "worker_seconds": 5400, "cycle_tickets": 4,
                                "median_cycle_seconds": 7200}
                           ],
                           "current": {"landed_tickets": 4, "first_pass_lgtm_tickets": 3,
                                       "changes_needed_tickets": 1, "cycle_tickets": 4,
                                       "median_cycle_seconds": 7200},
                           "previous": {"landed_tickets": 2, "first_pass_lgtm_tickets": 1,
                                        "changes_needed_tickets": 1, "cycle_tickets": 2,
                                        "median_cycle_seconds": 9000}}
            }"#,
        )
        .expect("parse insights")
    }

    #[test]
    fn sections_render_from_response() {
        let resp = sample_response();
        // Building the sections requires a display connection, so this test
        // only exercises the parsed values and pure helpers used by them.
        assert_eq!(resp.window.hours, DEFAULT_INSIGHTS_HOURS);
        assert_eq!(resp.throughput.done_tickets, 3);
        assert_eq!(
            series_data(&resp.throughput.done_tickets_per_day),
            vec![("2026-12-17".to_string(), 3)]
        );
        assert_eq!(
            resp.throughput
                .median_ready_to_done_seconds
                .map(format_human_duration),
            Some("2h 15m".to_string())
        );
        assert_eq!(
            median_sample_text(
                resp.throughput.median_ready_to_done_seconds,
                resp.throughput.ready_to_done_tickets
            ),
            "2h 15m (n=3)"
        );
        assert_eq!(window_scope_text(&resp.window, false), "visible projects");
        assert_eq!(window_scope_text(&resp.window, true), "");
        assert_eq!(spend_scope_note(&resp), "global (machine-wide) · last 1d");
        assert_eq!(
            reliability_scope_note(&resp),
            "global (server-wide) · Errors board"
        );
        assert_eq!(resp.spend.harnesses[0].display_label(), "Claude");
        assert!(resp.spend.harnesses[0]
            .summary_text()
            .contains("percent only"));
        assert_eq!(
            resp.spend.harnesses[1].summary_text(),
            "$1.50 · 2.5k tokens"
        );
        assert_eq!(resp.workforce.harnesses[0].usage_text(), "1 / 2");
        assert_eq!(resp.workforce.harnesses[0].usage_fraction(), 0.5);
        assert_eq!(resp.reliability.error_tickets_noise_total, 5);
        assert_eq!(
            format_rate_with_n(
                resp.efficiency.timeout_rate,
                resp.efficiency.timeout_tickets,
                resp.efficiency.landed_tickets
            ),
            "10% (1/10)"
        );
        assert_eq!(
            format_rounds_per_ticket(
                resp.efficiency.rounds_per_ticket,
                resp.efficiency.rounds,
                resp.efficiency.landed_tickets
            ),
            "1 (10 rounds / 10 tickets)"
        );
        assert_eq!(
            format_median_with_n(
                resp.efficiency.median_review_to_done_seconds,
                resp.efficiency.review_to_done_tickets
            ),
            "3h (n=10)"
        );
        assert_eq!(
            resp.efficiency.exceptions[0].ticket_slugs,
            vec!["cur-timeout".to_string()]
        );
        assert_eq!(format_human_duration(9000.0), "2h 30m");
        assert_eq!(format_rate(0.126), "0.13");
    }

    #[test]
    fn chart_data_helpers_separate_quota_tokens_and_dollars() {
        let resp = sample_response();
        let (quota_rows, quota_labels) = quota_chart_data(&resp.spend.harnesses);
        assert_eq!(
            quota_rows,
            vec![
                ("Claude wk".to_string(), 40),
                ("Claude ses".to_string(), 12),
            ]
        );
        assert_eq!(quota_labels, vec!["40%", "12%"]);

        // One token source is charted in tokens, not as a fake 100% quota bar.
        let (token_rows, token_labels) = token_chart_data(&resp.spend.harnesses);
        assert_eq!(token_rows, vec![("OpenCode tokens".to_string(), 2500)]);
        assert_eq!(token_labels, vec!["2.5k tok"]);

        let (cost_rows, cost_labels) = cost_chart_data(&resp.spend.harnesses);
        assert_eq!(cost_rows, vec![("OpenCode cost".to_string(), 100)]);
        assert_eq!(cost_labels, vec!["$1.50"]);
    }

    #[test]
    fn workforce_helpers_distinguish_uncapped_and_zero_capacity() {
        let harnesses: Vec<InsightsHarnessWorkforce> = serde_json::from_str(
            r#"[
                {"id":"claude","label":"Claude Code","used":1,"limit":2},
                {"id":"agy","label":"Antigravity CLI","used":1,"limit":0},
                {"id":"opencode","label":"OpenCode","used":3},
                {"id":"codex","label":"Codex","used":1}
            ]"#,
        )
        .expect("parse workforce harnesses");
        let (rows, labels) = workforce_slot_data(&harnesses);
        assert_eq!(
            rows,
            vec![
                ("Claude".to_string(), 50),
                ("agy".to_string(), 0),
                ("OpenCode".to_string(), 100),
                ("Codex".to_string(), 33),
            ]
        );
        assert_eq!(
            labels,
            vec![
                "1 / 2",
                "1 / 0 (no capacity)",
                "3 (uncapped)",
                "1 (uncapped)",
            ]
        );
        assert_eq!(harnesses[1].usage_fraction(), 0.0);
        assert_eq!(harnesses[2].usage_fraction(), 0.0);
    }

    #[test]
    fn window_scope_identifies_server_wide_view() {
        let server: InsightsWindow = serde_json::from_str(
            r#"{"hours":24,"since":"2026-12-16T12:00:00Z","until":"2026-12-17T12:00:00Z","scope":"server"}"#,
        )
        .expect("parse server window");
        assert_eq!(window_scope_text(&server, false), "server-wide view");

        // An older server omits scope; no board filter still means server-wide.
        let legacy: InsightsWindow =
            serde_json::from_str(r#"{"hours":24}"#).expect("parse legacy window");
        assert_eq!(window_scope_text(&legacy, false), "server-wide view");
    }

    #[test]
    fn default_window_is_seven_days() {
        assert_eq!(DEFAULT_INSIGHTS_HOURS, 168);
        assert_eq!(insights_window_index(DEFAULT_INSIGHTS_HOURS), 1);
    }

    #[test]
    fn window_picker_maps_indexes_to_hours() {
        assert_eq!(
            (0..4).map(insights_window_hours).collect::<Vec<_>>(),
            vec![24, 168, 720, 2160]
        );
        assert_eq!(insights_window_hours(9), DEFAULT_INSIGHTS_HOURS);
        assert_eq!(insights_window_index(720), 2);
        assert_eq!(insights_window_index(5), 1);
        assert_eq!(window_label(2160), "90d");
        assert_eq!(window_label(48), "2d");
        assert_eq!(window_label(5), "5h");
    }

    #[test]
    fn deltas_respect_direction_and_empty_windows() {
        assert_eq!(
            count_delta(4, 2, Better::Up),
            ("▲ 100%".to_string(), DeltaTone::Good)
        );
        assert_eq!(
            count_delta(1, 2, Better::Up),
            ("▼ 50%".to_string(), DeltaTone::Bad)
        );
        assert_eq!(
            count_delta(3, 0, Better::Up),
            ("▲ 3".to_string(), DeltaTone::Good)
        );
        assert_eq!(
            count_delta(2, 2, Better::Up),
            ("■ 0%".to_string(), DeltaTone::Flat)
        );
        // Changes-needed going up is bad news.
        assert_eq!(
            rate_delta(Some(0.5), Some(0.25), Better::Down),
            Some(("▲ 25 pts".to_string(), DeltaTone::Bad))
        );
        assert_eq!(rate_delta(None, Some(0.5), Better::Up), None);
        // Faster cycle time is good news.
        assert_eq!(
            duration_delta(Some(7200.0), Some(9000.0), Better::Down),
            Some(("▼ 20%".to_string(), DeltaTone::Good))
        );
        assert_eq!(duration_delta(Some(1.0), Some(0.0), Better::Down), None);
    }

    #[test]
    fn kpis_and_trend_series_come_from_trend_buckets() {
        let resp = sample_response();
        let kpis = kpi_cards(&resp);
        let labels: Vec<_> = kpis.iter().map(|k| k.label).collect();
        assert_eq!(
            labels,
            vec![
                "LANDED TICKETS",
                "WORKER HOURS",
                "FIRST-PASS LGTM",
                "CHANGES NEEDED",
                "MEDIAN CYCLE"
            ]
        );
        assert_eq!(kpis[0].value, "4");
        assert_eq!(
            kpis[0].delta,
            Some(("▲ 100% vs prev 7d".to_string(), DeltaTone::Good))
        );
        assert_eq!(kpis[0].spark, vec![Some(0.0), Some(4.0)]);
        assert_eq!(kpis[1].value, "2.5h");
        assert_eq!(kpis[1].delta, None);
        assert_eq!(kpis[2].value, "75%");
        assert_eq!(kpis[2].caption, "3 of 4 landed");
        assert_eq!(
            kpis[2].delta,
            Some(("▲ 25 pts vs prev 7d".to_string(), DeltaTone::Good))
        );
        // A bucket with no landed tickets has no rate, not a 0% dip.
        assert_eq!(kpis[2].spark, vec![None, Some(0.75)]);
        assert_eq!(
            kpis[3].delta,
            Some(("▼ 25 pts vs prev 7d".to_string(), DeltaTone::Good))
        );
        assert_eq!(kpis[4].value, "2h");
        assert_eq!(kpis[4].spark, vec![None, Some(7200.0)]);

        assert_eq!(bucket_noun(&resp.trends), "day");
        assert_eq!(
            bucket_bars(&resp.trends, |b| b.landed_tickets),
            vec![("2026-12-16".to_string(), 0), ("2026-12-17".to_string(), 4)]
        );
        let series = review_rate_series(&resp.trends, Accent::default());
        assert_eq!(series[1].values, vec![None, Some(0.25)]);
        assert_eq!(series[1].color, Some(WARNING_RGB));
    }

    #[test]
    fn kpis_fall_back_to_efficiency_without_trends() {
        let mut resp = sample_response();
        resp.trends = InsightsTrends::default();
        let kpis = kpi_cards(&resp);
        assert_eq!(kpis[0].value, "10");
        assert_eq!(kpis[0].delta, None);
        assert_eq!(kpis[2].value, "80%");
        assert_eq!(kpis[4].value, "2h 15m");
        assert!(kpis.iter().all(|k| k.spark.is_empty()));
    }
}
