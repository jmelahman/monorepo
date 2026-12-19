use super::formatting::window_scope_text;
use super::sections::{
    build_efficiency_section, build_kpi_row, build_quality_section, build_reliability_section,
    build_spend_section, build_throughput_section, build_trends_section, build_workforce_section,
    chart_pair,
};
use super::{insights_window_index, DEFAULT_INSIGHTS_HOURS, INSIGHTS_WINDOWS};
use crate::ui::widgets::studio_dropdown;
use crate::ui::{clear_box, StudioWindow, TopView};
use gtk4::prelude::*;
use std::cell::RefCell;
use std::rc::Rc;

pub struct InsightsWidgets {
    pub root: gtk4::Stack,
    pub retry: gtk4::Button,
    pub scope_label: gtk4::Label,
    pub window_dropdown: gtk4::DropDown,
    pub sections_box: gtk4::Box,
    pub(super) model_category: Rc<RefCell<String>>,
    model_box: gtk4::Box,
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
    pub(crate) fn render_insights_page(self: &Rc<Self>) {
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
        super::super::show_report_warning(&self.insights.retry, warning.into_iter().collect());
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
