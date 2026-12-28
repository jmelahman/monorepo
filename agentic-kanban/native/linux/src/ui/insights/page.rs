use super::formatting::{empty_report_text, window_scope_text};
use super::view_model::{
    cost_table, daily, decision_table, friction_table, harness_colors, harness_donut, kpis,
    model_donut, model_split_available, no_landed_text, quality_table, quota, quota_note,
    report_is_empty, time_notes, time_shares, time_table, unattributed_done, Donut, Kpi,
    COST_COLUMNS, COST_WEEK_COLUMNS, DECISION_COLUMNS, FRICTION_DAY_COLUMNS, FRICTION_FIX_COLUMNS,
    NARROW_WIDTH, PALETTE, QUALITY_COLUMNS, TIME_COLUMNS,
};
use super::{insights_window_index, DEFAULT_INSIGHTS_HOURS, INSIGHTS_WINDOWS};
use crate::api::{harness_short_label, InsightsResponse};
use crate::theme::Accent;
use crate::ui::chart::{
    compact_date, hex_rgb, BarRow, Bullet, CairoChart, Column, Figure, Segment,
};
use crate::ui::widgets::studio_dropdown;
use crate::ui::{clear_box, StudioWindow, TopView};
use gtk4::prelude::*;
use libadwaita as adw;
use libadwaita::prelude::*;
use std::rc::Rc;

const NO_REPORT: (&str, &str) = (
    "No insights yet",
    "Connect to a kanban server to see Done tickets, cycle time, review outcomes and weekly quota over the last 24 hours to 90 days.",
);
const PREPARING: (&str, &str) = (
    "Preparing the report",
    "The server is building this report for the first time. It appears here when it is ready.",
);

pub struct InsightsWidgets {
    pub root: gtk4::Stack,
    pub retry: gtk4::Button,
    pub scope_label: gtk4::Label,
    empty_heading: gtk4::Label,
    empty_text: gtk4::Label,
    pub window_dropdown: gtk4::DropDown,
    kpi_flow: gtk4::FlowBox,
    no_landed_label: gtk4::Label,
    chart_flow: gtk4::FlowBox,
    quality_box: gtk4::Box,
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
        .label(NO_REPORT.0)
        .css_classes(["placeholder-heading"])
        .halign(gtk4::Align::Start)
        .build();
    empty_outer.append(&empty_heading);
    let empty_text = gtk4::Label::builder()
        .label(NO_REPORT.1)
        .css_classes(["text-dim", "mono"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .max_width_chars(68)
        .build();
    empty_outer.append(&empty_text);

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
    header_row.append(
        &gtk4::Label::builder()
            .label("Insights")
            .css_classes(["screen-title"])
            .halign(gtk4::Align::Start)
            .build(),
    );
    let scope_label = gtk4::Label::builder()
        .label("")
        .css_classes(["mono", "text-dim"])
        .halign(gtk4::Align::Start)
        .build();
    header_row.append(&scope_label);
    header_row.append(&gtk4::Box::builder().hexpand(true).build());
    let window_labels: Vec<&str> = INSIGHTS_WINDOWS.iter().map(|(label, _)| *label).collect();
    let window_dropdown = studio_dropdown(&window_labels);
    window_dropdown.set_tooltip_text(Some("Report window"));
    window_dropdown.set_selected(insights_window_index(DEFAULT_INSIGHTS_HOURS));
    header_row.append(&window_dropdown);

    let kpi_flow = gtk4::FlowBox::builder()
        .homogeneous(true)
        .min_children_per_line(4)
        .max_children_per_line(4)
        .column_spacing(10)
        .row_spacing(10)
        .selection_mode(gtk4::SelectionMode::None)
        .hexpand(true)
        .css_classes(["insights-kpis"])
        .build();
    // Not homogeneous: that would make every card as tall as the tallest.
    let chart_flow = gtk4::FlowBox::builder()
        .homogeneous(false)
        .min_children_per_line(2)
        .max_children_per_line(2)
        .column_spacing(28)
        .row_spacing(18)
        .selection_mode(gtk4::SelectionMode::None)
        .valign(gtk4::Align::Start)
        .hexpand(true)
        .build();
    let sections_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(18)
        .hexpand(true)
        .build();
    let quality_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(18)
        .hexpand(true)
        .build();
    let no_landed_label = label("", &["mono", "text-dim", "insights-empty"]);
    no_landed_label.set_wrap(true);
    no_landed_label.set_visible(false);
    sections_box.append(&kpi_flow);
    sections_box.append(&no_landed_label);
    sections_box.append(&chart_flow);
    sections_box.append(&quality_box);

    content.append(&header_row);
    content.append(&sections_box);

    let scroll = gtk4::ScrolledWindow::builder()
        .hexpand(true)
        .vexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::Never)
        .child(&content)
        .build();

    // Below 900 logical px KPIs wrap two per line and charts stack.
    let bin = adw::BreakpointBin::builder()
        .width_request(360)
        .height_request(240)
        .child(&scroll)
        .build();
    let narrow = adw::Breakpoint::new(adw::BreakpointCondition::new_length(
        adw::BreakpointConditionLengthType::MaxWidth,
        f64::from(NARROW_WIDTH - 1),
        adw::LengthUnit::Px,
    ));
    let (kpi_narrow, chart_narrow) = super::view_model::layout_columns(NARROW_WIDTH - 1);
    for (flow, columns) in [(&kpi_flow, kpi_narrow), (&chart_flow, chart_narrow)] {
        narrow.add_setter(flow, "min-children-per-line", Some(&columns.to_value()));
        narrow.add_setter(flow, "max-children-per-line", Some(&columns.to_value()));
    }
    bin.add_breakpoint(narrow);

    root.add_named(&empty_outer, Some("empty"));
    root.add_named(&bin, Some("content"));
    root.set_visible_child_name("empty");

    InsightsWidgets {
        empty_heading,
        empty_text,
        retry: gtk4::Button::new(),
        root,
        scope_label,
        window_dropdown,
        kpi_flow,
        no_landed_label,
        chart_flow,
        quality_box,
    }
}

/// A start-aligned label that keeps its full text: titles, values and legends.
fn label(text: &str, classes: &[&str]) -> gtk4::Label {
    gtk4::Label::builder()
        .label(text)
        .css_classes(classes.to_vec())
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .build()
}

/// A secondary label (caption or note) that ellipsizes when space runs out.
/// Titles must not: their letter-spacing makes Pango under-measure them, so
/// an ellipsizing title loses its last letters even when there is room.
fn soft_label(text: &str, classes: &[&str]) -> gtk4::Label {
    let label = label(text, classes);
    label.set_ellipsize(gtk4::pango::EllipsizeMode::End);
    label.set_hexpand(true);
    label
}

fn kpi_card(kpi: &Kpi) -> gtk4::Box {
    let card = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(2)
        .hexpand(true)
        .css_classes(["insights-kpi", kpi.tone.css_class()])
        .focusable(true)
        .build();
    card.append(&label(kpi.label, &["insights-kpi-label"]));
    card.append(&label(&kpi.value, &["insights-kpi-value"]));
    card.append(&soft_label(
        &kpi.caption,
        &["mono", "text-dim", "insights-kpi-caption"],
    ));
    let status = kpi.tone.status();
    card.append(&label(
        if status.is_empty() { " " } else { status },
        &["mono", "insights-kpi-status"],
    ));
    let summary = format!("{} {} ({}) {status}", kpi.label, kpi.value, kpi.caption);
    card.set_tooltip_text(Some(summary.trim()));
    card.update_property(&[gtk4::accessible::Property::Label(summary.trim())]);
    card
}

fn chart_card(title: &str, note: Option<&str>) -> (gtk4::Box, gtk4::Box) {
    let card = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(6)
        .hexpand(true)
        .valign(gtk4::Align::Start)
        .css_classes(["insights-section"])
        .build();
    let head = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(10)
        .css_classes(["insights-section-head"])
        .build();
    head.append(&label(title, &["insights-section-label"]));
    if let Some(note) = note {
        head.append(&soft_label(
            note,
            &["mono", "text-dim", "insights-section-note"],
        ));
    }
    card.append(&head);
    let body = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(6)
        .hexpand(true)
        .build();
    card.append(&body);
    (card, body)
}

/// A wrapping legend: colored swatch plus visible text per entry.
fn legend(entries: &[(String, String)]) -> gtk4::FlowBox {
    let flow = gtk4::FlowBox::builder()
        .selection_mode(gtk4::SelectionMode::None)
        .max_children_per_line(4)
        .column_spacing(10)
        .row_spacing(2)
        .css_classes(["insights-legend"])
        .build();
    for (text, color) in entries {
        let item = gtk4::Box::new(gtk4::Orientation::Horizontal, 6);
        let swatch = gtk4::DrawingArea::builder()
            .content_width(10)
            .content_height(10)
            .valign(gtk4::Align::Center)
            .build();
        let rgb = hex_rgb(color);
        swatch.set_draw_func(move |_, cr, w, h| {
            cr.set_source_rgb(rgb.0, rgb.1, rgb.2);
            cr.rectangle(0.0, 0.0, f64::from(w), f64::from(h));
            let _ = cr.fill();
        });
        item.append(&swatch);
        item.append(&label(text, &["mono", "insights-legend-text"]));
        flow.insert(&item, -1);
    }
    flow
}

fn donut_figure(donut: &Donut) -> (CairoChart, gtk4::FlowBox) {
    let figure = Figure::Donut {
        center: donut.total.to_string(),
        caption: "Done".to_string(),
        segments: donut
            .slices
            .iter()
            .map(|s| Segment {
                value: s.count as f64,
                color: hex_rgb(&s.color),
            })
            .collect(),
    };
    let entries: Vec<(String, String)> = donut
        .slices
        .iter()
        .map(|s| (s.legend.clone(), s.color.clone()))
        .collect();
    let summary = std::iter::once(format!("{} Done", donut.total))
        .chain(entries.iter().map(|(t, _)| t.clone()))
        .collect::<Vec<_>>()
        .join("\n");
    (CairoChart::new(figure, &summary), legend(&entries))
}

fn harness_card(resp: &InsightsResponse) -> Option<gtk4::Box> {
    let by_harness = harness_donut(resp);
    if by_harness.total == 0 {
        return None;
    }
    let unattributed = unattributed_done(resp);
    let note = if unattributed > 0 {
        format!("workload share · {unattributed} without a harness left out")
    } else {
        "workload share".to_string()
    };
    let (card, body) = chart_card("Done by harness", Some(&note));
    let holder = gtk4::Box::new(gtk4::Orientation::Vertical, 6);
    let show = {
        let holder = holder.clone();
        move |donut: &Donut| {
            clear_box(&holder);
            let (chart, legend) = donut_figure(donut);
            holder.append(&chart);
            holder.append(&legend);
        }
    };
    show(&by_harness);
    if model_split_available(resp) {
        let toggle = gtk4::Box::builder()
            .css_classes(["linked"])
            .halign(gtk4::Align::End)
            .build();
        let harness_btn = gtk4::ToggleButton::with_label("Harness");
        let model_btn = gtk4::ToggleButton::with_label("Model");
        model_btn.set_group(Some(&harness_btn));
        harness_btn.set_active(true);
        toggle.append(&harness_btn);
        toggle.append(&model_btn);
        let by_model = model_donut(resp);
        let show = Rc::new(show);
        {
            let show = show.clone();
            harness_btn.connect_toggled(move |b| {
                if b.is_active() {
                    show(&by_harness);
                }
            });
        }
        model_btn.connect_toggled(move |b| {
            if b.is_active() {
                show(&by_model);
            }
        });
        body.append(&toggle);
    }
    body.append(&holder);
    Some(card)
}

fn daily_card(resp: &InsightsResponse) -> Option<gtk4::Box> {
    let d = daily(resp);
    if d.columns.iter().all(|c| c.total == 0) {
        return None;
    }
    let colors = harness_colors(resp);
    let title = if d.bucket == "week" {
        "Done per week by harness"
    } else {
        "Done per day by harness"
    };
    let (card, body) = chart_card(title, Some("UTC · faded = partial"));
    let columns = d
        .columns
        .iter()
        .map(|c| Column {
            label: compact_date(&c.start),
            total: c.total,
            partial: c.partial,
            segments: c
                .segments
                .iter()
                .map(|(h, n)| Segment {
                    value: *n as f64,
                    color: hex_rgb(colors.get(h).map_or(PALETTE[0], String::as_str)),
                })
                .collect(),
        })
        .collect();
    let summary = d
        .columns
        .iter()
        .map(|c| {
            let parts = c
                .segments
                .iter()
                .map(|(h, n)| format!("{} {n}", harness_label(h)))
                .collect::<Vec<_>>()
                .join(", ");
            let partial = if c.partial { " (partial)" } else { "" };
            format!("{}{partial}: {}  {parts}", c.start, c.total)
        })
        .collect::<Vec<_>>()
        .join("\n");
    body.append(&CairoChart::new(Figure::Columns { columns }, &summary));
    let entries: Vec<(String, String)> = harness_donut(resp)
        .slices
        .into_iter()
        .map(|s| (s.label, s.color))
        .collect();
    body.append(&legend(&entries));
    Some(card)
}

fn harness_label(id: &str) -> String {
    harness_short_label(id, id)
}

fn time_card(resp: &InsightsResponse, accent: Accent) -> Option<gtk4::Box> {
    let rows = time_shares(resp);
    if rows.is_empty() {
        return None;
    }
    let (card, body) = chart_card("Where the time went", Some("Doing → Done · all tickets"));
    let summary = rows
        .iter()
        .map(|s| format!("{}: {}", s.label, s.text))
        .collect::<Vec<_>>()
        .join("\n");
    let figure = Figure::Bars {
        rows: rows
            .into_iter()
            .map(|s| BarRow {
                label: s.label.to_string(),
                value: s.percent,
                text: s.text,
            })
            .collect(),
        color: accent.rgb(),
    };
    body.append(&CairoChart::new(figure, &summary));
    for note in time_notes(resp) {
        let line = label(&note, &["mono", "text-dim", "insights-section-note"]);
        line.set_wrap(true);
        body.append(&line);
    }
    Some(card)
}

fn quota_card(resp: &InsightsResponse, accent: Accent) -> Option<gtk4::Box> {
    let rows = quota(resp);
    if rows.is_empty() {
        return None;
    }
    let (card, body) = chart_card("Weekly quota", Some(quota_note(&rows)));
    let summary = rows
        .iter()
        .map(|q| format!("{}: {}", q.label, q.text))
        .collect::<Vec<_>>()
        .join("\n");
    let figure = Figure::Bullets {
        rows: rows
            .into_iter()
            .map(|q| Bullet {
                label: q.label,
                used: q.used,
                tick: q.elapsed,
                text: q.text,
                ahead: q.ahead,
            })
            .collect(),
        color: accent.rgb(),
    };
    body.append(&CairoChart::new(figure, &summary));
    Some(card)
}

fn data_table<'a>(
    columns: &[(&str, &str)],
    rows: impl Iterator<Item = (&'a [String], bool)>,
) -> gtk4::ScrolledWindow {
    let grid = gtk4::Grid::builder()
        .hexpand(true)
        .column_spacing(18)
        .row_spacing(3)
        .css_classes(["insights-quality-grid"])
        .build();
    for (col, (text, title)) in (0..).zip(columns) {
        let head = label(text, &["mono", "insights-quality-head-label"]);
        head.set_tooltip_text(Some(title));
        grid.attach(&head, col, 0, 1, 1);
    }
    for (line, (cells, small)) in (1..).zip(rows) {
        let class = if small {
            "insights-quality-cell-dim"
        } else {
            "insights-quality-cell"
        };
        for (col, text) in (0..).zip(cells) {
            grid.attach(&label(text, &["mono", class]), col, line, 1, 1);
        }
    }
    gtk4::ScrolledWindow::builder()
        .hexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::Automatic)
        .vscrollbar_policy(gtk4::PolicyType::Never)
        .propagate_natural_height(true)
        .child(&grid)
        .build()
}

fn time_table_card(resp: &InsightsResponse) -> Option<gtk4::Box> {
    let table = time_table(resp)?;
    let note = format!("groups of {} or more", resp.time.min_group_tickets);
    let (card, body) = chart_card("Time by model and size", Some(&note));
    if !table.rows.is_empty() {
        let rows = table.rows.iter().map(|cells| (cells.as_slice(), false));
        body.append(&data_table(&TIME_COLUMNS, rows));
    }
    let excluded = label(&table.note, &["mono", "text-dim", "insights-section-note"]);
    excluded.set_wrap(true);
    body.append(&excluded);
    Some(card)
}

fn cost_card(resp: &InsightsResponse) -> Option<gtk4::Box> {
    let table = cost_table(resp)?;
    let note = format!(
        "list prices · groups under {} greyed",
        resp.cost.min_group_tickets
    );
    let (card, body) = chart_card("Estimated cost of Done tickets", Some(&note));
    for (columns, rows) in [
        (&COST_COLUMNS[..], &table.rows),
        (&COST_WEEK_COLUMNS[..], &table.week_rows),
    ] {
        if !rows.is_empty() {
            let rows = rows.iter().map(|r| (r.cells.as_slice(), r.small));
            body.append(&data_table(columns, rows));
        }
    }
    for note in &table.notes {
        let line = label(note, &["mono", "text-dim", "insights-section-note"]);
        line.set_wrap(true);
        body.append(&line);
    }
    Some(card)
}

fn quality_card(resp: &InsightsResponse) -> Option<gtk4::Box> {
    let table = quality_table(resp)?;
    let (card, body) = chart_card(
        "Quality by model",
        Some("landed tickets · groups under 5 greyed"),
    );
    let rows = table.rows.iter().map(|r| (r.cells.as_slice(), r.small));
    body.append(&data_table(&QUALITY_COLUMNS, rows));
    if !table.note.is_empty() {
        body.append(&label(
            &table.note,
            &["mono", "text-dim", "insights-section-note"],
        ));
    }
    Some(card)
}

fn friction_card(resp: &InsightsResponse) -> Option<gtk4::Box> {
    let table = friction_table(resp)?;
    let (card, body) = chart_card(
        "Friction",
        Some("recorded worker turns only · unestimated counted separately"),
    );
    if !table.day_rows.is_empty() {
        let rows = table.day_rows.iter().map(|cells| (cells.as_slice(), false));
        body.append(&data_table(&FRICTION_DAY_COLUMNS, rows));
    }
    if !table.fix_rows.is_empty() {
        let rows = table.fix_rows.iter().map(|cells| (cells.as_slice(), false));
        body.append(&data_table(&FRICTION_FIX_COLUMNS, rows));
    }
    if !table.note.is_empty() {
        let note = label(&table.note, &["mono", "text-dim", "insights-section-note"]);
        note.set_wrap(true);
        body.append(&note);
    }
    Some(card)
}

fn decision_card(resp: &InsightsResponse) -> Option<gtk4::Box> {
    let table = decision_table(resp)?;
    let (card, body) = chart_card("Decision models", Some(&table.take));
    if !table.rows.is_empty() {
        let rows = table.rows.iter().map(|r| (r.cells.as_slice(), r.small));
        body.append(&data_table(&DECISION_COLUMNS, rows));
    }
    if !table.note.is_empty() {
        let note = label(&table.note, &["mono", "text-dim", "insights-section-note"]);
        note.set_wrap(true);
        body.append(&note);
    }
    Some(card)
}

impl StudioWindow {
    pub(crate) fn render_insights_page(self: &Rc<Self>) {
        if self.state.borrow().top_view != TopView::Insights {
            return;
        }
        let (key, hours, accent, filtered, response, warning, preparing) = {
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
                st.insights_by_board.get(&key).is_some_and(|l| l.preparing),
            )
        };
        super::super::show_report_warning(&self.insights.retry, warning.into_iter().collect());
        let Some(resp) = response.filter(|r| r.window.hours == hours) else {
            let (heading, text) = if preparing { PREPARING } else { NO_REPORT };
            self.insights.empty_heading.set_text(heading);
            self.insights.empty_text.set_text(text);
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
        *self.last_rendered_insights.borrow_mut() = Some(render_key);

        let (kpi_flow, chart_flow) = (&self.insights.kpi_flow, &self.insights.chart_flow);
        kpi_flow.remove_all();
        chart_flow.remove_all();
        clear_box(&self.insights.quality_box);
        if report_is_empty(&resp) {
            kpi_flow.set_visible(false);
            self.insights.no_landed_label.set_visible(false);
            let message = label(
                &empty_report_text(&resp.window, filtered),
                &["mono", "text-dim", "insights-empty"],
            );
            message.set_wrap(true);
            chart_flow.insert(&message, -1);
            return;
        }
        let has_landed = resp.throughput.done_tickets > 0 || resp.efficiency.landed_tickets > 0;
        if has_landed {
            self.insights.no_landed_label.set_visible(false);
            kpi_flow.set_visible(true);
            for kpi in kpis(&resp) {
                kpi_flow.insert(&kpi_card(&kpi), -1);
            }
        } else {
            kpi_flow.set_visible(false);
            self.insights
                .no_landed_label
                .set_text(&no_landed_text(&resp));
            self.insights.no_landed_label.set_visible(true);
        }
        let cards = [
            harness_card(&resp),
            daily_card(&resp),
            time_card(&resp, accent),
            quota_card(&resp, accent),
        ];
        for card in cards.into_iter().flatten() {
            chart_flow.insert(&card, -1);
        }
        if let Some(card) = time_table_card(&resp) {
            self.insights.quality_box.append(&card);
        }
        if let Some(card) = cost_card(&resp) {
            self.insights.quality_box.append(&card);
        }
        if let Some(card) = quality_card(&resp) {
            self.insights.quality_box.append(&card);
        }
        if let Some(card) = friction_card(&resp) {
            self.insights.quality_box.append(&card);
        }
        if let Some(card) = decision_card(&resp) {
            self.insights.quality_box.append(&card);
        }
    }
}
