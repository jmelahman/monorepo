use super::staff::staff_availability_text;
use crate::api::ResearchReportSummary;
use crate::ui::director::StaffProbe;
use gtk4::prelude::*;

/// Narrow, collapsible report-list column beside the document.
pub const RESEARCH_SIDEBAR_WIDTH: i32 = 240;

/// A research report summary paired with the board it belongs to.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct BoardResearch {
    pub board_id: i64,
    pub board_label: String,
    pub summary: ResearchReportSummary,
}

/// One research topic in the left-hand list.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ResearchListItemKey {
    pub board_id: i64,
    pub slug: String,
    pub title: String,
    pub board_label: String,
    pub selected: bool,
}
pub struct ResearchWidgets {
    pub root: gtk4::Stack,
    pub retry: gtk4::Button,
    pub report_list_box: gtk4::Box,
    pub doc_stack: gtk4::Stack,
    pub title_label: gtk4::Label,
    pub meta_label: gtk4::Label,
    pub body_box: gtk4::Box,
    pub staff_dropdown: gtk4::DropDown,
    pub staff_status_label: gtk4::Label,
    pub question_entry: gtk4::Entry,
    pub send_btn: gtk4::Button,
    pub retry_send_btn: gtk4::Button,
    pub handoff_error_label: gtk4::Label,
}

pub fn build_research_page() -> ResearchWidgets {
    let root = gtk4::Stack::builder()
        .transition_type(gtk4::StackTransitionType::None)
        .hhomogeneous(false)
        .vhomogeneous(false)
        .hexpand(true)
        .vexpand(true)
        .css_classes(["pane-research"])
        .build();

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
        .label("No research yet")
        .css_classes(["placeholder-heading"])
        .halign(gtk4::Align::Start)
        .build();

    let empty_desc = gtk4::Label::builder()
        .label("Ask the researcher staff agent to research a topic. Reports are markdown files in the project's .board/research/<slug>.md.")
        .css_classes(["text-dim", "mono"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .max_width_chars(68)
        .build();

    empty_outer.append(&empty_heading);
    empty_outer.append(&empty_desc);

    let content = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(0)
        .hexpand(true)
        .vexpand(true)
        .css_classes(["research-content"])
        .build();

    let sidebar = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(0)
        .width_request(RESEARCH_SIDEBAR_WIDTH)
        .hexpand(false)
        .vexpand(true)
        .css_classes(["pane-overview", "research-sidebar"])
        .build();

    let sidebar_header = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .height_request(44)
        .css_classes(["pane-header", "research-sidebar-header"])
        .build();

    let sidebar_heading = gtk4::Label::builder()
        .label("RESEARCH")
        .css_classes(["section-label"])
        .halign(gtk4::Align::Start)
        .valign(gtk4::Align::Center)
        .build();
    sidebar_header.append(&sidebar_heading);

    let report_list_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(0)
        .margin_top(8)
        .margin_bottom(16)
        .css_classes(["research-list"])
        .build();

    let list_scroll = gtk4::ScrolledWindow::builder()
        .vexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::Never)
        .vscrollbar_policy(gtk4::PolicyType::Automatic)
        .min_content_height(0)
        .child(&report_list_box)
        .build();

    // Ask-staff composer stays pinned below the scrolling report list.
    let handoff_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(6)
        .margin_top(8)
        .margin_bottom(10)
        .css_classes(["research-handoff"])
        .build();
    let handoff_heading = gtk4::Label::builder()
        .label("ASK PROJECT STAFF")
        .css_classes(["section-label"])
        .halign(gtk4::Align::Start)
        .build();
    let staff_dropdown = gtk4::DropDown::from_strings(&[]);
    staff_dropdown.set_tooltip_text(Some("Ask a staff agent on the selected project"));
    let staff_status_label = gtk4::Label::builder()
        .label(staff_availability_text(StaffProbe::Unchecked))
        .css_classes(["text-dim", "mono", "research-staff-status"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .build();
    let question_entry = gtk4::Entry::builder()
        .placeholder_text("Question for project staff…")
        .css_classes(["studio-entry"])
        .hexpand(true)
        .build();
    let send_btn = gtk4::Button::builder()
        .label("Send")
        .css_classes(["studio-btn-primary"])
        .build();
    let entry_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(6)
        .build();
    entry_row.append(&question_entry);
    entry_row.append(&send_btn);
    let handoff_error_label = gtk4::Label::builder()
        .css_classes(["text-error", "mono"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .visible(false)
        .build();
    let retry_send_btn = gtk4::Button::builder()
        .label("Retry")
        .css_classes(["studio-btn"])
        .halign(gtk4::Align::Start)
        .visible(false)
        .build();
    handoff_box.append(&handoff_heading);
    handoff_box.append(&staff_dropdown);
    handoff_box.append(&staff_status_label);
    handoff_box.append(&entry_row);
    handoff_box.append(&handoff_error_label);
    handoff_box.append(&retry_send_btn);

    sidebar.append(&sidebar_header);
    sidebar.append(&list_scroll);
    sidebar.append(&handoff_box);

    let document = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(0)
        .hexpand(true)
        .vexpand(true)
        .css_classes(["research-document"])
        .build();

    let doc_header = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(12)
        .css_classes(["research-doc-header"])
        .build();

    let doc_titles = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .hexpand(true)
        .spacing(2)
        .build();

    let meta_label = gtk4::Label::builder()
        .label("")
        .css_classes(["mono-tag", "research-meta"])
        .halign(gtk4::Align::Fill)
        .xalign(0.0)
        .wrap(true)
        .build();

    let title_label = gtk4::Label::builder()
        .label("")
        .css_classes(["research-title"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .selectable(true)
        .build();

    let sidebar_toggle = gtk4::Button::builder()
        .label("Hide list")
        .css_classes(["studio-btn-quiet"])
        .valign(gtk4::Align::Start)
        .tooltip_text("Hide the report list")
        .build();
    let sidebar_for_toggle = sidebar.clone();
    let toggle_for_label = sidebar_toggle.clone();
    sidebar_toggle.connect_clicked(move |_| {
        let show = !sidebar_for_toggle.is_visible();
        sidebar_for_toggle.set_visible(show);
        toggle_for_label.set_label(if show { "Hide list" } else { "Show list" });
        toggle_for_label.set_tooltip_text(Some(if show {
            "Hide the report list"
        } else {
            "Show the report list"
        }));
    });

    doc_titles.append(&meta_label);
    doc_titles.append(&title_label);
    doc_header.append(&doc_titles);
    doc_header.append(&sidebar_toggle);
    document.append(&doc_header);

    let body_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(12)
        .hexpand(true)
        .css_classes(["research-doc-body"])
        .build();

    let scroll = gtk4::ScrolledWindow::builder()
        .hexpand(true)
        .vexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::Never)
        .child(&body_box)
        .build();

    document.append(&scroll);

    let doc_stack = gtk4::Stack::builder()
        .transition_type(gtk4::StackTransitionType::None)
        .hhomogeneous(false)
        .vhomogeneous(false)
        .hexpand(true)
        .vexpand(true)
        .build();
    doc_stack.add_named(&document, Some("document"));
    doc_stack.add_named(&empty_outer, Some("empty"));
    doc_stack.set_visible_child_name("empty");

    content.append(&sidebar);
    content.append(&doc_stack);

    root.add_named(&content, Some("content"));
    root.set_visible_child_name("content");

    ResearchWidgets {
        retry: gtk4::Button::new(),
        root,
        report_list_box,
        doc_stack,
        title_label,
        meta_label,
        body_box,
        staff_dropdown,
        staff_status_label,
        question_entry,
        send_btn,
        retry_send_btn,
        handoff_error_label,
    }
}
