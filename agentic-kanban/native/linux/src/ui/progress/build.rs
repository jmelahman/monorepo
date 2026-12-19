mod page;
pub use self::page::build_progress_page;

use gtk4::prelude::*;

/// A small mono tag over a still (`A · v1`).
fn compare_tag(halign: gtk4::Align) -> gtk4::Label {
    gtk4::Label::builder()
        .css_classes(["progress-compare-tag", "mono"])
        .halign(halign)
        .valign(gtk4::Align::Start)
        .margin_start(8)
        .margin_end(8)
        .margin_top(8)
        .build()
}

fn segmented(labels: &[&str]) -> (gtk4::Box, Vec<gtk4::ToggleButton>) {
    let row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .css_classes(["linked", "progress-segmented"])
        .build();
    let mut btns: Vec<gtk4::ToggleButton> = Vec::new();
    for label in labels {
        let btn = gtk4::ToggleButton::builder()
            .label(*label)
            .css_classes(["studio-btn", "progress-mode-btn"])
            .build();
        if let Some(first) = btns.first() {
            btn.set_group(Some(first));
        }
        row.append(&btn);
        btns.push(btn);
    }
    (row, btns)
}

fn labeled_scale(
    label: &str,
    lo: f64,
    hi: f64,
    value: f64,
    width: i32,
) -> (gtk4::Box, gtk4::Scale) {
    let row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(8)
        .valign(gtk4::Align::Center)
        .build();
    let scale = gtk4::Scale::with_range(gtk4::Orientation::Horizontal, lo, hi, 1.0);
    scale.set_draw_value(false);
    scale.set_round_digits(0);
    scale.set_value(value);
    scale.set_width_request(width);
    scale.add_css_class("studio-scale");
    row.append(
        &gtk4::Label::builder()
            .label(label)
            .css_classes(["mono", "text-dim"])
            .build(),
    );
    row.append(&scale);
    (row, scale)
}

fn version_dropdown() -> (gtk4::DropDown, gtk4::StringList) {
    let model = gtk4::StringList::new(&[]);
    let dd = gtk4::DropDown::builder()
        .model(&model)
        .css_classes(["progress-version-dropdown"])
        .build();
    (dd, model)
}

fn build_empty_state() -> gtk4::Box {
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
        .label("No progress yet")
        .css_classes(["placeholder-heading"])
        .halign(gtk4::Align::Start)
        .build();

    let empty_desc = gtk4::Label::builder()
        .label("When a ticket attaches stills of the same view (for example the coast descent) across versions, they line up here as a timeline.")
        .css_classes(["text-dim", "mono"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .max_width_chars(68)
        .build();

    let empty_hint = gtk4::Label::builder()
        .label("Attach images to a ticket with the same caption and a group per version:")
        .css_classes(["text-dim", "mono"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .max_width_chars(68)
        .build();

    let empty_cmd = gtk4::Label::builder()
        .label("kanban files attach SLUG PATH --caption \"coast descent\" --group v12")
        .css_classes(["studio-code-block", "mono"])
        .halign(gtk4::Align::Fill)
        .xalign(0.0)
        .selectable(true)
        .wrap(true)
        .build();

    empty_outer.append(&empty_heading);
    empty_outer.append(&empty_desc);
    empty_outer.append(&empty_hint);
    empty_outer.append(&empty_cmd);
    empty_outer
}

fn screen_header(title: &gtk4::Label, subtitle: &str) -> gtk4::Box {
    let header_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(14)
        .valign(gtk4::Align::Center)
        .build();
    let subtitle_label = gtk4::Label::builder()
        .label(subtitle)
        .css_classes(["screen-subtitle"])
        .halign(gtk4::Align::Start)
        .build();
    header_row.append(title);
    header_row.append(&subtitle_label);
    header_row
}

fn scroll_page(child: &impl IsA<gtk4::Widget>) -> gtk4::ScrolledWindow {
    gtk4::ScrolledWindow::builder()
        .hexpand(true)
        .vexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::Never)
        .child(child)
        .build()
}
