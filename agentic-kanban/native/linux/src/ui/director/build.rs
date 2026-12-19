use super::model::{
    director_fullscreen_button, DirectorWidgets, StaffPane, StaffProbe, NEEDS_YOU_WIDTH,
};
use crate::terminal::PtyTerminalWidget;
use crate::ui::director_prefs::DRIVERS;
use crate::ui::widgets::{flush_dropdown, set_active, style_dropdown, underline_tabs};
use gtk4::prelude::*;
use std::cell::{Cell, RefCell};
use std::rc::Rc;
use tokio::runtime::Handle as TokioHandle;

pub(super) fn staff_page_name(name: &str) -> String {
    format!("staff:{name}")
}

pub(super) fn build_staff_pane(tokio: TokioHandle, name: &str) -> Rc<StaffPane> {
    let button = gtk4::Button::builder()
        .label(name.to_ascii_uppercase())
        .valign(gtk4::Align::Fill)
        .css_classes(["tab"])
        .tooltip_text(format!("{name}'s terminal"))
        .build();

    let terminal = PtyTerminalWidget::new(tokio);
    terminal.widget().add_css_class("pty-terminal-director");
    terminal.widget().add_css_class("pty-terminal-staff");

    let placeholder_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .halign(gtk4::Align::Center)
        .valign(gtk4::Align::Center)
        .hexpand(true)
        .vexpand(true)
        .spacing(8)
        .margin_start(24)
        .margin_end(24)
        .build();
    let placeholder_title = gtk4::Label::builder()
        .label(format!("{} · NOT RUNNING", name.to_ascii_uppercase()))
        .css_classes(["section-label-white"])
        .build();
    let placeholder_desc = gtk4::Label::builder()
        .label("The staff agent isn't running. Start the director to attach here.")
        .css_classes(["text-dim", "mono"])
        .wrap(true)
        .max_width_chars(60)
        .justify(gtk4::Justification::Center)
        .build();
    placeholder_box.append(&placeholder_title);
    placeholder_box.append(&placeholder_desc);

    let stack = gtk4::Stack::builder()
        .hexpand(true)
        .vexpand(true)
        .hhomogeneous(false)
        .vhomogeneous(false)
        .build();
    stack.add_named(terminal.widget(), Some("terminal"));
    stack.add_named(&placeholder_box, Some("placeholder"));
    stack.set_visible_child_name("placeholder");

    let input_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(8)
        .css_classes(["director-staff-input"])
        .visible(false)
        .build();
    let entry = gtk4::Entry::builder()
        .placeholder_text(format!("Message {name}…"))
        .css_classes(["studio-entry"])
        .hexpand(true)
        .build();
    let send_btn = gtk4::Button::builder()
        .label("Send")
        .css_classes(["studio-btn-primary"])
        .build();
    input_row.append(&entry);
    input_row.append(&send_btn);

    let page = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .hexpand(true)
        .vexpand(true)
        .build();
    page.append(&stack);
    page.append(&input_row);

    Rc::new(StaffPane {
        name: name.to_string(),
        button,
        page,
        stack,
        terminal,
        input_row,
        entry,
        send_btn,
        placeholder_title,
        placeholder_desc,
        probe: Cell::new(StaffProbe::Unchecked),
    })
}

pub fn build_director_pane(tokio: TokioHandle) -> DirectorWidgets {
    // Hidden state: a thin full-width bar that still shows the director's state.
    let folded_strip = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .hexpand(true)
        .vexpand(false)
        .visible(false)
        .css_classes(["pane-director-strip"])
        .build();

    let strip_inner = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(14)
        .build();
    let strip_title = gtk4::Label::builder()
        .label("DIRECTOR")
        .css_classes(["section-label-white"])
        .build();
    let strip_state_label = gtk4::Label::builder()
        .label("Stopped")
        .css_classes(["mono-tag"])
        .build();
    let strip_count_label = gtk4::Label::builder()
        .label("")
        .css_classes(["mono-tag", "text-primary"])
        .visible(false)
        .build();
    let strip_spacer = gtk4::Box::builder().hexpand(true).build();
    let strip_show = gtk4::Label::builder()
        .label("Show")
        .css_classes(["mono-tag"])
        .build();
    strip_inner.append(&strip_title);
    strip_inner.append(&strip_state_label);
    strip_inner.append(&strip_count_label);
    strip_inner.append(&strip_spacer);
    strip_inner.append(&strip_show);

    let strip_btn = gtk4::Button::builder()
        .child(&strip_inner)
        .tooltip_text("Show the director (Ctrl+Shift+D)")
        .css_classes(["director-strip-btn"])
        .hexpand(true)
        .build();
    folded_strip.append(&strip_btn);

    // Expanded full-width director pane along the bottom of the window.
    let expanded_pane = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .hexpand(true)
        .vexpand(true)
        .css_classes(["pane-director"])
        .build();

    // Header: DIRECTOR | [Driver ▾] | state ... Hide
    let header = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(12)
        .height_request(36)
        .css_classes(["pane-header", "pane-header-director"])
        .build();

    let (tabs_box, [tab_director_btn, tab_terminal_btn]) = underline_tabs(["DIRECTOR", "TERMINAL"]);
    tab_director_btn.set_tooltip_text(Some("The director's terminal: type to talk to it"));
    tab_terminal_btn.set_tooltip_text(Some("A shell at the board's checkout"));
    set_active(
        &[tab_director_btn.clone(), tab_terminal_btn.clone()],
        Some(0),
    );

    // Driver chip popover holds director controls (harness switch, workers, start/stop)
    let popover_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(10)
        .margin_top(6)
        .margin_bottom(6)
        .margin_start(6)
        .margin_end(6)
        .width_request(260)
        .build();

    let harness_hdr_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(8)
        .build();
    let harness_hdr = gtk4::Label::builder()
        .label("HARNESS")
        .css_classes(["mono-tag"])
        .halign(gtk4::Align::Start)
        .hexpand(true)
        .build();
    let harness_current_label = gtk4::Label::builder()
        .label("agy")
        .css_classes(["mono-tag", "text-primary"])
        .halign(gtk4::Align::End)
        .build();
    harness_hdr_row.append(&harness_hdr);
    harness_hdr_row.append(&harness_current_label);

    let harness_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(8)
        .homogeneous(true)
        .build();
    let harness_btns: Vec<gtk4::Button> = DRIVERS
        .iter()
        .map(|(id, label)| {
            let btn = gtk4::Button::builder()
                .label(*label)
                .css_classes(["studio-btn"])
                .hexpand(true)
                .tooltip_text(format!("Switch director harness to {id}"))
                .build();
            harness_row.append(&btn);
            btn
        })
        .collect();

    let workers_label = gtk4::Label::builder()
        .label("")
        .css_classes(["mono-tag"])
        .halign(gtk4::Align::Start)
        .visible(false)
        .build();

    let actions_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(8)
        .build();
    let start_btn = gtk4::Button::builder()
        .label("Start")
        .css_classes(["studio-btn-primary"])
        .hexpand(true)
        .build();
    let stop_btn = gtk4::Button::builder()
        .label("Stop")
        .css_classes(["studio-btn"])
        .hexpand(true)
        .visible(false)
        .build();
    actions_row.append(&start_btn);
    actions_row.append(&stop_btn);

    let popover_error_label = gtk4::Label::builder()
        .css_classes(["text-error", "mono"])
        .halign(gtk4::Align::Start)
        .wrap(true)
        .xalign(0.0)
        .visible(false)
        .build();

    popover_box.append(&harness_hdr_row);
    popover_box.append(&harness_row);
    popover_box.append(&workers_label);
    popover_box.append(&actions_row);
    popover_box.append(&popover_error_label);

    let driver_popover = gtk4::Popover::builder()
        .child(&popover_box)
        .has_arrow(false)
        .build();

    let driver_chip_label = gtk4::Label::builder()
        .label("Antigravity ▾")
        .css_classes(["mono"])
        .xalign(0.0)
        .build();

    let driver_chip_btn = gtk4::MenuButton::builder()
        .child(&driver_chip_label)
        .popover(&driver_popover)
        .tooltip_text("Director controls")
        .build();
    style_dropdown(&driver_chip_btn);
    flush_dropdown(&driver_chip_btn);

    let (fs_icon, fs_tooltip) = director_fullscreen_button(false);
    let fullscreen_btn = gtk4::Button::builder()
        .child(&gtk4::Image::from_icon_name(fs_icon))
        .css_classes(["studio-btn-quiet", "studio-btn-icon"])
        .valign(gtk4::Align::Center)
        .tooltip_text(fs_tooltip)
        .build();

    let hide_btn = gtk4::Button::builder()
        .child(&gtk4::Image::from_icon_name("window-minimize-symbolic"))
        .css_classes(["studio-btn-quiet", "studio-btn-icon"])
        .valign(gtk4::Align::Center)
        .tooltip_text("Hide the director (Ctrl+Shift+D)")
        .build();

    let header_spacer = gtk4::Box::builder().hexpand(true).build();

    header.append(&tabs_box);
    header.append(&driver_chip_btn);
    header.append(&header_spacer);
    header.append(&fullscreen_btn);
    header.append(&hide_btn);

    // Waiting-on-you inbox: a column to the right of the terminal.
    let needs_you_frame = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(8)
        .width_request(NEEDS_YOU_WIDTH)
        .hexpand(false)
        .visible(false)
        .css_classes(["needs-you-section"])
        .build();

    let needs_you_hdr = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(8)
        .build();
    let needs_you_lbl = gtk4::Label::builder()
        .label("WAITING ON YOU")
        .css_classes(["section-label-white"])
        .build();
    let needs_you_count = gtk4::Label::builder()
        .label("0")
        .css_classes(["mono-tag", "text-primary"])
        .build();
    needs_you_hdr.append(&needs_you_lbl);
    needs_you_hdr.append(&needs_you_count);

    let needs_you_list = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(8)
        .build();
    let needs_you_scroll = gtk4::ScrolledWindow::builder()
        .vexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::Never)
        .child(&needs_you_list)
        .build();

    needs_you_frame.append(&needs_you_hdr);
    needs_you_frame.append(&needs_you_scroll);

    // Body: VTE terminal (the director's TUI is the only input), the plain
    // shell at the board checkout, or stopped state
    let terminal = PtyTerminalWidget::new(tokio.clone());
    terminal.widget().add_css_class("pty-terminal-director");
    let shell = PtyTerminalWidget::new(tokio);
    shell.widget().add_css_class("pty-terminal-director");
    shell.widget().add_css_class("pty-terminal-shell");

    let stopped_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .halign(gtk4::Align::Center)
        .valign(gtk4::Align::Center)
        .hexpand(true)
        .vexpand(true)
        .spacing(10)
        .margin_start(24)
        .margin_end(24)
        .build();

    let stopped_title = gtk4::Label::builder()
        .label("Director is stopped")
        .css_classes(["section-label-white"])
        .build();
    let stopped_desc = gtk4::Label::builder()
        .label("Start the director to attach to its terminal here.")
        .css_classes(["text-dim", "mono"])
        .wrap(true)
        .max_width_chars(60)
        .justify(gtk4::Justification::Center)
        .build();
    let stopped_btn = gtk4::Button::builder()
        .label("Start Director")
        .css_classes(["studio-btn-primary"])
        .halign(gtk4::Align::Center)
        .margin_top(6)
        .build();
    stopped_box.append(&stopped_title);
    stopped_box.append(&stopped_desc);
    stopped_box.append(&stopped_btn);

    let body_stack = gtk4::Stack::builder()
        .hexpand(true)
        .vexpand(true)
        .hhomogeneous(false)
        .vhomogeneous(false)
        .build();
    body_stack.add_named(terminal.widget(), Some("terminal"));
    body_stack.add_named(shell.widget(), Some("shell"));
    body_stack.add_named(&stopped_box, Some("stopped"));
    body_stack.set_visible_child_name("stopped");

    let body_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .hexpand(true)
        .vexpand(true)
        .build();
    body_row.append(&body_stack);
    body_row.append(&needs_you_frame);

    expanded_pane.append(&header);
    expanded_pane.append(&body_row);

    DirectorWidgets {
        expanded_pane,
        folded_strip,
        strip_btn,
        strip_state_label,
        strip_count_label,
        tabs_box,
        tab_director_btn,
        tab_terminal_btn,
        staff_tabs: RefCell::new(Vec::new()),
        driver_chip_btn,
        driver_chip_label,
        fullscreen_btn,
        hide_btn,
        harness_current_label,
        harness_btns,
        popover_error_label,
        workers_label,
        start_btn,
        stop_btn,
        needs_you_frame,
        needs_you_count,
        needs_you_list,
        body_stack,
        stopped_title,
        stopped_desc,
        stopped_btn,
        terminal,
        shell,
    }
}
