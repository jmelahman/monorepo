use gtk4::prelude::*;

use super::model::LAB_EXAMPLE_JSON;

pub struct LabsWidgets {
    pub root: gtk4::Stack,
    pub labs_list_box: gtk4::Box,
    pub title_label: gtk4::Label,
    pub baseline_picture: gtk4::Picture,
    pub baseline_empty_label: gtk4::Label,
    pub baseline_badge: gtk4::Label,
    pub try_picture: gtk4::Picture,
    pub try_empty_label: gtk4::Label,
    pub try_badge: gtk4::Label,
    pub params_box: gtk4::FlowBox,
    pub render_btn: gtk4::Button,
    pub status_label: gtk4::Label,
    pub error_label: gtk4::Label,
}

pub fn build_labs_page() -> LabsWidgets {
    let root = gtk4::Stack::builder()
        .transition_type(gtk4::StackTransitionType::None)
        .hhomogeneous(false)
        .vhomogeneous(false)
        .hexpand(true)
        .vexpand(true)
        .css_classes(["pane-labs"])
        .build();

    // Graceful empty state
    let empty_outer = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .halign(gtk4::Align::Center)
        .valign(gtk4::Align::Center)
        .hexpand(true)
        .vexpand(true)
        .spacing(14)
        .width_request(580)
        .css_classes(["studio-empty-state"])
        .build();

    let empty_heading = gtk4::Label::builder()
        .label("No labs yet")
        .css_classes(["placeholder-heading"])
        .halign(gtk4::Align::Start)
        .build();

    let empty_desc = gtk4::Label::builder()
        .label("A lab is a .board/labs/<name>.json file in a project: knobs, a job command and the shots it renders.")
        .css_classes(["text-dim", "mono"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .max_width_chars(68)
        .build();

    let empty_example = gtk4::Label::builder()
        .label(LAB_EXAMPLE_JSON)
        .css_classes(["studio-code-block", "mono"])
        .halign(gtk4::Align::Fill)
        .xalign(0.0)
        .selectable(true)
        .build();

    empty_outer.append(&empty_heading);
    empty_outer.append(&empty_desc);
    empty_outer.append(&empty_example);

    // Populated two-column layout: left labs list, right workspace
    let content = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(28)
        .hexpand(true)
        .vexpand(true)
        .css_classes(["labs-content"])
        .build();

    let sidebar = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(12)
        .width_request(220)
        .vexpand(true)
        .build();

    let sidebar_heading = gtk4::Label::builder()
        .label("LABS")
        .css_classes(["section-label"])
        .halign(gtk4::Align::Start)
        .build();

    let labs_list_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(0)
        .css_classes(["labs-list"])
        .build();

    sidebar.append(&sidebar_heading);
    sidebar.append(&labs_list_box);

    // Right workspace
    let workspace = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(16)
        .hexpand(true)
        .valign(gtk4::Align::Start)
        .build();

    let title_label = gtk4::Label::builder()
        .label("Lab")
        .css_classes(["screen-title"])
        .halign(gtk4::Align::Start)
        .build();

    // Baseline vs Your last try side-by-side comparison
    let compare_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .homogeneous(true)
        .spacing(16)
        .hexpand(true)
        .build();

    let baseline_picture = gtk4::Picture::builder()
        .can_shrink(true)
        .content_fit(gtk4::ContentFit::Cover)
        .hexpand(true)
        .vexpand(true)
        .build();
    let baseline_empty_label = gtk4::Label::builder()
        .label("No baseline still yet")
        .css_classes(["mono", "text-dim"])
        .halign(gtk4::Align::Center)
        .valign(gtk4::Align::Center)
        .build();
    let baseline_badge = gtk4::Label::builder()
        .label("Baseline")
        .css_classes(["image-caption-overlay", "mono"])
        .halign(gtk4::Align::Fill)
        .valign(gtk4::Align::End)
        .xalign(0.0)
        .build();
    let baseline_overlay = gtk4::Overlay::new();
    baseline_overlay.set_child(Some(&baseline_picture));
    baseline_overlay.add_overlay(&baseline_empty_label);
    baseline_overlay.add_overlay(&baseline_badge);
    baseline_overlay.add_css_class("still-frame");
    let baseline_aspect = gtk4::AspectFrame::builder()
        .ratio(16.0 / 9.0)
        .obey_child(false)
        .xalign(0.0)
        .yalign(0.0)
        .hexpand(true)
        .height_request(300)
        .child(&baseline_overlay)
        .build();

    let try_picture = gtk4::Picture::builder()
        .can_shrink(true)
        .content_fit(gtk4::ContentFit::Cover)
        .hexpand(true)
        .vexpand(true)
        .build();
    let try_empty_label = gtk4::Label::builder()
        .label("Click Render to try these parameters")
        .css_classes(["mono", "text-dim"])
        .halign(gtk4::Align::Center)
        .valign(gtk4::Align::Center)
        .build();
    let try_badge = gtk4::Label::builder()
        .label("Your last try")
        .css_classes(["image-caption-overlay", "mono"])
        .halign(gtk4::Align::Fill)
        .valign(gtk4::Align::End)
        .xalign(0.0)
        .build();
    let try_overlay = gtk4::Overlay::new();
    try_overlay.set_child(Some(&try_picture));
    try_overlay.add_overlay(&try_empty_label);
    try_overlay.add_overlay(&try_badge);
    try_overlay.add_css_class("still-frame");
    let try_aspect = gtk4::AspectFrame::builder()
        .ratio(16.0 / 9.0)
        .obey_child(false)
        .xalign(0.0)
        .yalign(0.0)
        .hexpand(true)
        .height_request(300)
        .child(&try_overlay)
        .build();

    compare_row.append(&baseline_aspect);
    compare_row.append(&try_aspect);

    // Parameter controls grid
    let params_box = gtk4::FlowBox::builder()
        .selection_mode(gtk4::SelectionMode::None)
        .homogeneous(true)
        .min_children_per_line(1)
        .max_children_per_line(3)
        .column_spacing(24)
        .row_spacing(16)
        .hexpand(true)
        .margin_top(4)
        .build();

    // Render button + status note
    let actions_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(12)
        .valign(gtk4::Align::Center)
        .margin_top(4)
        .build();

    let render_btn = gtk4::Button::builder()
        .label("Render")
        .css_classes(["studio-btn-primary"])
        .build();

    let status_label = gtk4::Label::builder()
        .label("about a minute, next to the baseline")
        .css_classes(["mono", "text-dim"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .build();

    actions_row.append(&render_btn);
    actions_row.append(&status_label);

    let error_label = gtk4::Label::builder()
        .label("")
        .css_classes(["mono", "text-error"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .visible(false)
        .build();

    workspace.append(&title_label);
    workspace.append(&compare_row);
    workspace.append(&params_box);
    workspace.append(&actions_row);
    workspace.append(&error_label);

    let workspace_scroll = gtk4::ScrolledWindow::builder()
        .hexpand(true)
        .vexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::Never)
        .child(&workspace)
        .build();

    content.append(&sidebar);
    content.append(&workspace_scroll);

    root.add_named(&empty_outer, Some("empty"));
    root.add_named(&content, Some("content"));
    root.set_visible_child_name("empty");

    LabsWidgets {
        root,
        labs_list_box,
        title_label,
        baseline_picture,
        baseline_empty_label,
        baseline_badge,
        try_picture,
        try_empty_label,
        try_badge,
        params_box,
        render_btn,
        status_label,
        error_label,
    }
}
