use super::chart::{BarChart, ChartValueFormat};
use super::progress::format_short_date;
use crate::api::{
    format_cost, format_human_duration, format_percent, format_rate, format_tokens,
    InsightsHarnessSpend, InsightsHarnessWorkforce, InsightsResponse,
};
use crate::theme::Accent;
use crate::ui::widgets::studio_dropdown;
use crate::ui::{clear_box, StudioWindow, TopView};
use gtk4::prelude::*;
use std::collections::BTreeMap;
use std::rc::Rc;

/// Default Insights report window: 7 days, so per-day charts carry a week of
/// buckets instead of two partial days at 24h.
pub const DEFAULT_INSIGHTS_HOURS: i64 = 7 * 24;

pub struct InsightsWidgets {
    pub root: gtk4::Stack,
    pub retry: gtk4::Button,
    pub window_dropdown: gtk4::DropDown,
    pub sections_box: gtk4::Box,
}

fn section_card(label: &str, note: Option<&str>) -> (gtk4::Box, gtk4::Box) {
    let card = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(4)
        .hexpand(true)
        .css_classes(["insights-section"])
        .build();

    let heading = gtk4::Label::builder()
        .label(label)
        .css_classes(["section-label"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .build();
    card.append(&heading);

    if let Some(note) = note {
        let note_label = gtk4::Label::builder()
            .label(note)
            .css_classes(["mono", "text-dim", "insights-section-note"])
            .halign(gtk4::Align::Start)
            .xalign(0.0)
            .build();
        card.append(&note_label);
    }

    let body = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(4)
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
        .build();
    row.append(&label_widget);

    if let Some(detail) = detail {
        if !detail.is_empty() {
            let detail_widget = gtk4::Label::builder()
                .label(detail)
                .css_classes(["mono", "text-dim", "insights-row-detail"])
                .halign(gtk4::Align::End)
                .xalign(1.0)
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
        .spacing(12)
        .hexpand(true)
        .build();
    row.append(left);
    row.append(right);
    row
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
        .label("Connect to a kanban server to see throughput, spend, quality loop, workforce and reliability over the last 7 days or 24 hours.")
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
        .label("throughput, spend, quality, workforce, reliability")
        .css_classes(["screen-subtitle"])
        .halign(gtk4::Align::Start)
        .build();

    let header_spacer = gtk4::Box::builder().hexpand(true).build();

    let window_dropdown = studio_dropdown(&["24h", "7d"]);
    window_dropdown.set_tooltip_text(Some("Report window"));
    window_dropdown.set_selected(if DEFAULT_INSIGHTS_HOURS == 7 * 24 {
        1
    } else {
        0
    });

    header_row.append(&title_label);
    header_row.append(&subtitle_label);
    header_row.append(&header_spacer);
    header_row.append(&window_dropdown);

    let sections_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(10)
        .hexpand(true)
        .build();

    content.append(&header_row);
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
        window_dropdown,
        sections_box,
    }
}

impl StudioWindow {
    pub(super) fn render_insights_page(self: &Rc<Self>) {
        if self.state.borrow().top_view != TopView::Insights {
            return;
        }
        let (key, hours, accent, response, warning) = {
            let st = self.state.borrow();
            let hours = st.insights_hours;
            let key = (st.selected_project_filter.unwrap_or(0), hours);
            (
                key,
                hours,
                st.config.accent,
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

        let render_key = (key.0, key.1, resp.clone());
        if self.last_rendered_insights.borrow().as_ref() == Some(&render_key) {
            return;
        }
        *self.last_rendered_insights.borrow_mut() = Some(render_key);

        clear_box(&self.insights.sections_box);
        let throughput_section = build_throughput_section(&resp, accent);
        let efficiency_section = build_efficiency_section(&resp);
        let spend_card = build_spend_section(&resp, accent);
        let quality_card = build_quality_section(&resp, accent);
        let spend_quality_row = chart_pair(&spend_card, &quality_card);
        let workforce_card = build_workforce_section(&resp, accent);
        let reliability_card = build_reliability_section(&resp);
        let workforce_reliability_row = chart_pair(&workforce_card, &reliability_card);
        self.insights.sections_box.append(&throughput_section);
        self.insights.sections_box.append(&efficiency_section);
        self.insights.sections_box.append(&spend_quality_row);
        self.insights
            .sections_box
            .append(&workforce_reliability_row);
    }
}

fn series_data(series: &BTreeMap<String, i64>) -> Vec<(String, i64)> {
    series
        .iter()
        .map(|(day, count)| (day.clone(), *count))
        .collect()
}

fn build_throughput_section(resp: &InsightsResponse, accent: Accent) -> gtk4::Box {
    let (card, body) = section_card("THROUGHPUT", None);
    let t = &resp.throughput;
    metric_row(
        &body,
        "Done tickets",
        &t.done_tickets.to_string(),
        Some(&format!("{}/h", format_rate(t.done_per_hour))),
    );
    let per_day = if t.landed_commits_per_day.is_empty() {
        String::new()
    } else {
        t.landed_commits_per_day
            .iter()
            .map(|(day, count)| format!("{}: {}", format_short_date(day), count))
            .collect::<Vec<_>>()
            .join(" · ")
    };
    metric_row(
        &body,
        "Landed commits",
        &t.landed_commits.to_string(),
        (!per_day.is_empty()).then_some(per_day.as_str()),
    );
    let median = t
        .median_ready_to_done_seconds
        .map(format_human_duration)
        .unwrap_or_else(|| "—".to_string());
    metric_row(&body, "Median Ready → Done", &median, None);

    let landed_chart = BarChart::new();
    landed_chart.set_accent(accent);
    landed_chart.set_chart(
        "Landed commits / day",
        &series_data(&t.landed_commits_per_day),
    );

    let done_chart = BarChart::new();
    done_chart.set_accent(accent);
    done_chart.set_chart("Tickets done / day", &series_data(&t.done_tickets_per_day));
    body.append(&chart_pair(landed_chart.widget(), done_chart.widget()));

    let worker_chart = BarChart::new();
    worker_chart.set_accent(accent);
    worker_chart.set_chart(
        "Worker hours / day",
        &series_data(&resp.workforce.worker_seconds_per_day),
    );
    worker_chart.set_value_format(ChartValueFormat::SecondsAsHours);
    body.append(worker_chart.widget());
    card
}

/// Builds the horizontal spend rows. Harnesses that report percentages get
/// weekly/session percent bars; token-only harnesses get a token row scaled
/// relative to the largest token total.
fn spend_chart_data(
    harnesses: &[InsightsHarnessSpend],
) -> (Vec<(String, i64)>, Vec<String>, Option<i64>) {
    let max_tokens = harnesses
        .iter()
        .filter(|h| h.weekly_percent.is_none() && h.session_percent.is_none())
        .filter_map(|h| h.tokens.as_ref().map(|t| t.total.max(0)))
        .filter(|total| *total > 0)
        .max()
        .unwrap_or(0);
    let max_cost = harnesses
        .iter()
        .filter(|h| {
            h.weekly_percent.is_none()
                && h.session_percent.is_none()
                && h.tokens.as_ref().map(|t| t.total <= 0).unwrap_or(true)
        })
        .filter_map(|h| h.cost_usd.filter(|c| *c > 0.0))
        .fold(0.0_f64, f64::max);

    let mut rows = Vec::new();
    let mut labels = Vec::new();
    let mut any_percent = false;
    for harness in harnesses {
        let name = harness.display_label();
        let has_percent = harness.weekly_percent.is_some() || harness.session_percent.is_some();
        if has_percent {
            any_percent = true;
            if let Some(pct) = harness.weekly_percent {
                rows.push((format!("{name} wk"), pct.round() as i64));
                labels.push(format_percent(pct));
            }
            if let Some(pct) = harness.session_percent {
                rows.push((format!("{name} ses"), pct.round() as i64));
                labels.push(format_percent(pct));
            }
        } else if let Some(tokens) = &harness.tokens {
            let bar = if max_tokens > 0 {
                ((tokens.total.max(0) as f64 / max_tokens as f64) * 100.0).round() as i64
            } else {
                0
            };
            rows.push((format!("{name} tokens"), bar));
            labels.push(format!("{} tok", format_tokens(tokens.total)));
        } else if let Some(cost) = harness.cost_usd.filter(|c| *c > 0.0) {
            let bar = if max_cost > 0.0 {
                ((cost / max_cost) * 100.0).round() as i64
            } else {
                100
            };
            rows.push((format!("{name} cost"), bar));
            labels.push(format_cost(cost));
        } else {
            rows.push((name, 0));
            labels.push("—".to_string());
        }
    }
    let scale_max = if any_percent || !rows.is_empty() {
        Some(100)
    } else {
        None
    };
    (rows, labels, scale_max)
}

fn build_spend_section(resp: &InsightsResponse, accent: Accent) -> gtk4::Box {
    let note = if resp.spend.window_days > 0 {
        format!("machine-wide · last {}d", resp.spend.window_days)
    } else {
        "machine-wide".to_string()
    };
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
        let (rows, labels, scale_max) = spend_chart_data(&resp.spend.harnesses);
        let chart = BarChart::new();
        chart.set_accent(accent);
        chart.set_horizontal_chart("Spend / harness usage", &rows);
        chart.set_scale_max(scale_max);
        chart.set_value_labels(&labels);
        body.append(chart.widget());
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
            _ => None,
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
    let (card, body) = section_card("RELIABILITY", None);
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

    fn sample_response() -> InsightsResponse {
        serde_json::from_str(
            r#"{
                "generated_at": "2026-12-17T12:00:00Z",
                "window": {"hours": 168, "since": "2026-12-10T12:00:00Z",
                           "until": "2026-12-17T12:00:00Z"},
                "throughput": {"done_tickets": 3, "done_per_hour": 0.125,
                               "done_tickets_per_day": {"2026-12-17": 3},
                               "landed_commits": 4,
                               "landed_commits_per_day": {"2026-12-17": 4},
                               "median_ready_to_done_seconds": 8100},
                "spend": {"window_days": 1, "harnesses": [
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
                "reliability": {"error_board_id": 29, "error_tickets_filed": 8,
                                "error_tickets_closed_as_noise": 3,
                                "error_tickets_noise_total": 5}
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
    fn chart_data_helpers_shape_spend_quality_and_workforce() {
        let resp = sample_response();
        let (rows, labels, scale_max) = spend_chart_data(&resp.spend.harnesses);
        assert_eq!(
            rows,
            vec![
                ("Claude wk".to_string(), 40),
                ("Claude ses".to_string(), 12),
                ("OpenCode tokens".to_string(), 100),
            ]
        );
        assert_eq!(labels, vec!["40%", "12%", "2.5k tok"]);
        assert_eq!(scale_max, Some(100));

        let (rows, labels) = workforce_slot_data(&resp.workforce.harnesses);
        assert_eq!(rows, vec![("Claude".to_string(), 50)]);
        assert_eq!(labels, vec!["1 / 2"]);
    }

    #[test]
    fn default_window_is_seven_days() {
        assert_eq!(DEFAULT_INSIGHTS_HOURS, 168);
    }
}
