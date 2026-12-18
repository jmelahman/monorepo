use super::chart::BarChart;
use super::progress::format_short_date;
use crate::api::{format_human_duration, format_percent, format_rate, InsightsResponse};
use crate::theme::Accent;
use crate::ui::widgets::studio_dropdown;
use crate::ui::{clear_box, StudioWindow, TopView};
use gtk4::prelude::*;
use std::collections::BTreeMap;
use std::rc::Rc;

pub struct InsightsWidgets {
    pub root: gtk4::Stack,
    pub window_dropdown: gtk4::DropDown,
    pub sections_box: gtk4::Box,
}

fn section_card(label: &str, note: Option<&str>) -> (gtk4::Box, gtk4::Box) {
    let card = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(10)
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
        .spacing(8)
        .hexpand(true)
        .build();
    card.append(&body);
    (card, body)
}

fn metric_row(body: &gtk4::Box, label: &str, value: &str, detail: Option<&str>) {
    let row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(12)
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
        .label("Connect to a kanban server to see throughput, spend, quality loop, workforce and reliability over the last 24 hours or 7 days.")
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
        .spacing(20)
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
    window_dropdown.set_selected(0);

    header_row.append(&title_label);
    header_row.append(&subtitle_label);
    header_row.append(&header_spacer);
    header_row.append(&window_dropdown);

    let sections_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(18)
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
        let (key, hours, accent, response) = {
            let st = self.state.borrow();
            let hours = st.insights_hours;
            let key = (st.selected_project_filter.unwrap_or(0), hours);
            (
                key,
                hours,
                st.config.accent,
                st.insights_by_board.get(&key).cloned(),
            )
        };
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
        let spend_section = build_spend_section(&resp);
        let quality_section = build_quality_section(&resp);
        let workforce_section = build_workforce_section(&resp);
        let reliability_section = build_reliability_section(&resp);
        self.insights.sections_box.append(&throughput_section);
        self.insights.sections_box.append(&spend_section);
        self.insights.sections_box.append(&quality_section);
        self.insights.sections_box.append(&workforce_section);
        self.insights.sections_box.append(&reliability_section);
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
    body.append(landed_chart.widget());

    let done_chart = BarChart::new();
    done_chart.set_accent(accent);
    done_chart.set_chart("Tickets done / day", &series_data(&t.done_tickets_per_day));
    body.append(done_chart.widget());
    card
}

fn build_spend_section(resp: &InsightsResponse) -> gtk4::Box {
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
    }
    card
}

fn build_quality_section(resp: &InsightsResponse) -> gtk4::Box {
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
    card
}

fn build_workforce_section(resp: &InsightsResponse) -> gtk4::Box {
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

    #[test]
    fn sections_render_from_response() {
        let resp: InsightsResponse = serde_json::from_str(
            r#"{
                "generated_at": "2026-12-17T12:00:00Z",
                "window": {"hours": 24, "since": "2026-12-16T12:00:00Z",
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
                "workforce": {"worker_seconds": 9000, "worker_hours": 2.5,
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
        .expect("parse insights");
        // Building the sections requires a display connection, so this test
        // only exercises the parsed values and pure helpers used by them.
        assert_eq!(resp.window.hours, 24);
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
        assert_eq!(format_human_duration(9000.0), "2h 30m");
        assert_eq!(format_rate(0.126), "0.13");
    }
}
