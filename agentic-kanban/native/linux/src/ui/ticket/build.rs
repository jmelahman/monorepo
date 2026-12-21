use crate::terminal::PtyTerminalWidget;
use crate::ticket_view::{DiffLine, DiffLineKind};
use crate::ui::widgets::{underline_tabs, CLOSE_ICON, EXPAND_ICON};
use gtk4::gdk;
use gtk4::prelude::*;
use std::cell::{Cell, RefCell};
use std::collections::HashMap;
use std::rc::Rc;
use tokio::runtime::Handle as TokioHandle;

use super::model::{TicketWidgets, WorkerRequest};

fn pane_terminal(tokio: TokioHandle) -> Rc<PtyTerminalWidget> {
    let terminal = PtyTerminalWidget::new(tokio);
    terminal.widget().add_css_class("pty-terminal-ticket");
    terminal
}

pub fn build_ticket_pane(tokio: TokioHandle) -> TicketWidgets {
    let root = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .hexpand(true)
        .vexpand(true)
        .css_classes(["pane-ticket"])
        .build();

    let empty_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .halign(gtk4::Align::Center)
        .valign(gtk4::Align::Center)
        .hexpand(true)
        .vexpand(true)
        .spacing(6)
        .build();
    let empty_lbl = gtk4::Label::builder()
        .label("Select a ticket from the overview")
        .css_classes(["mono", "text-dim"])
        .build();
    empty_box.append(&empty_lbl);

    // Open ticket view
    let open_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .hexpand(true)
        .vexpand(true)
        .build();

    let header = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(12)
        .css_classes(["ticket-pane-header"])
        .build();

    let titles = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .hexpand(true)
        .spacing(2)
        .build();
    let meta_label = gtk4::Label::builder()
        .label("")
        .css_classes(["mono-tag"])
        // Fill, not Start: GTK sizes an ellipsized label without its CSS
        // letter-spacing, so a Start-aligned tag got cut to "Doin…".
        .halign(gtk4::Align::Fill)
        .xalign(0.0)
        .ellipsize(gtk4::pango::EllipsizeMode::End)
        .build();
    let title_label = gtk4::Label::builder()
        .label("")
        .css_classes(["ticket-pane-title"])
        .halign(gtk4::Align::Start)
        .ellipsize(gtk4::pango::EllipsizeMode::End)
        .build();
    let progress_label = gtk4::Label::builder()
        .label("")
        .css_classes(["ticket-progress-chip"])
        .halign(gtk4::Align::End)
        .valign(gtk4::Align::Center)
        .ellipsize(gtk4::pango::EllipsizeMode::End)
        .build();
    progress_label.set_visible(false);
    let meta_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(8)
        .build();
    meta_label.set_hexpand(true);
    meta_row.append(&meta_label);
    meta_row.append(&progress_label);
    titles.append(&meta_row);
    titles.append(&title_label);

    let expand_btn = gtk4::Button::builder()
        .child(&gtk4::Image::from_icon_name(EXPAND_ICON))
        .css_classes(["studio-btn-quiet", "studio-btn-icon"])
        .valign(gtk4::Align::Start)
        .tooltip_text("Open the full-width ticket view")
        .build();

    let close_btn = gtk4::Button::builder()
        .child(&gtk4::Image::from_icon_name(CLOSE_ICON))
        .css_classes(["studio-btn-quiet", "studio-btn-icon"])
        .valign(gtk4::Align::Start)
        .tooltip_text("Close ticket (Ctrl+Shift+W)")
        .action_name("win.close-ticket")
        .build();
    expand_btn.update_property(&[gtk4::accessible::Property::Label("Expand")]);
    close_btn.update_property(&[gtk4::accessible::Property::Label("Close")]);

    header.append(&titles);
    header.append(&expand_btn);
    header.append(&close_btn);

    // Ticket tabs bar
    let (tabs_bar, [tab_agent_btn, tab_terminal_btn, tab_diff_btn, tab_tasks_btn, tab_info_btn]) =
        underline_tabs(["AGENT", "TERMINAL", "DIFF", "TASKS", "INFO"]);
    tabs_bar.add_css_class("ticket-tabs-bar");
    tab_agent_btn.set_tooltip_text(Some("The worker's terminal: type to talk to it"));
    tab_terminal_btn.set_tooltip_text(Some("A shell in the ticket's worktree"));
    tab_diff_btn.set_tooltip_text(Some("Unified diff of the ticket branch against base"));
    tab_tasks_btn.set_tooltip_text(Some("Ticket jobs, task runs, and checks"));
    tab_info_btn.set_tooltip_text(Some("Stills, status and what changed"));

    // Agent tab: "driver · worktree" over the worker's terminal.
    let agent_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .hexpand(true)
        .vexpand(true)
        .build();
    let agent_line = gtk4::Label::builder()
        .label("")
        .css_classes(["mono-tag", "ticket-agent-bar"])
        .halign(gtk4::Align::Fill)
        .xalign(0.0)
        .ellipsize(gtk4::pango::EllipsizeMode::Middle)
        .selectable(true)
        .build();
    let terminal = pane_terminal(tokio.clone());
    terminal.widget().set_vexpand(true);
    agent_box.append(&agent_line);
    agent_box.append(terminal.widget());

    let shell = pane_terminal(tokio);
    shell.widget().add_css_class("pty-terminal-shell");

    let status_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .halign(gtk4::Align::Center)
        .valign(gtk4::Align::Center)
        .hexpand(true)
        .vexpand(true)
        .spacing(8)
        .margin_start(24)
        .margin_end(24)
        .build();
    let status_title = gtk4::Label::builder()
        .label("NO AGENT RUNNING")
        .css_classes(["section-label-white"])
        .build();
    let status_desc = gtk4::Label::builder()
        .label("")
        .css_classes(["mono", "text-dim"])
        .wrap(true)
        .max_width_chars(60)
        .justify(gtk4::Justification::Center)
        .build();
    let start_session_btn = gtk4::Button::builder()
        .label("Start Session")
        .css_classes(["studio-btn-primary"])
        .halign(gtk4::Align::Center)
        .margin_top(6)
        .build();
    status_box.append(&status_title);
    status_box.append(&status_desc);
    status_box.append(&start_session_btn);

    let diff_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(14)
        .css_classes(["ticket-info-body"])
        .build();
    let diff_scroll = gtk4::ScrolledWindow::builder()
        .vexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::Automatic)
        .child(&diff_box)
        .build();

    let tasks_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(14)
        .css_classes(["ticket-info-body"])
        .build();
    let tasks_scroll = gtk4::ScrolledWindow::builder()
        .vexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::Never)
        .child(&tasks_box)
        .build();

    let info_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(14)
        .css_classes(["ticket-info-body"])
        .build();
    let question_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(6)
        .css_classes(["ticket-info-body"])
        .visible(false)
        .build();
    let info_column = gtk4::Box::new(gtk4::Orientation::Vertical, 0);
    info_column.append(&question_box);
    info_column.append(&info_box);
    let info_scroll = gtk4::ScrolledWindow::builder()
        .vexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::Never)
        .child(&info_column)
        .build();

    let body_stack = gtk4::Stack::builder().hexpand(true).vexpand(true).build();
    body_stack.add_named(&agent_box, Some("agent"));
    body_stack.add_named(shell.widget(), Some("terminal"));
    body_stack.add_named(&status_box, Some("idle"));
    body_stack.add_named(&diff_scroll, Some("diff"));
    body_stack.add_named(&tasks_scroll, Some("tasks"));
    body_stack.add_named(&info_scroll, Some("info"));

    open_box.append(&header);
    open_box.append(&tabs_bar);
    open_box.append(&body_stack);

    let content_stack = gtk4::Stack::builder().hexpand(true).vexpand(true).build();
    content_stack.add_named(&empty_box, Some("empty"));
    content_stack.add_named(&open_box, Some("open"));
    content_stack.set_visible_child_name("empty");

    root.append(&content_stack);

    TicketWidgets {
        root,
        content_stack,
        meta_label,
        progress_label,
        title_label,
        expand_btn,
        tab_agent_btn,
        tab_terminal_btn,
        tab_diff_btn,
        tab_tasks_btn,
        tab_info_btn,
        body_stack,
        status_title,
        status_desc,
        start_session_btn,
        agent_line,
        worker_request: RefCell::new(WorkerRequest::default()),
        terminal,
        shell,
        diff_box,
        tasks_box,
        info_box,
        question_box,
        show_still_a: Cell::new(false),
        stills: RefCell::new(HashMap::new()),
        stills_loading: RefCell::new(Vec::new()),
        spawn_agent_for: Cell::new(None),
    }
}

impl TicketWidgets {
    pub(super) fn disconnect_terminals(&self) {
        self.terminal.disconnect();
        self.shell.disconnect();
    }

    pub(super) fn show_idle(&self, title: &str, desc: &str, offer_start: bool) {
        self.status_title.set_text(title);
        self.status_desc.set_text(desc);
        self.start_session_btn.set_visible(offer_start);
        self.body_stack.set_visible_child_name("idle");
    }
}

pub(super) fn section_heading(text: &str) -> gtk4::Label {
    gtk4::Label::builder()
        .label(text)
        .css_classes(["ticket-h2"])
        .halign(gtk4::Align::Start)
        .build()
}

pub(super) fn empty_tab_card(title: &str, subtitle: &str) -> gtk4::Box {
    let card = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(6)
        .halign(gtk4::Align::Fill)
        .valign(gtk4::Align::Start)
        .css_classes(["ticket-empty-card"])
        .build();
    let title_lbl = gtk4::Label::builder()
        .label(title)
        .css_classes(["ticket-still-empty"])
        .halign(gtk4::Align::Center)
        .build();
    card.append(&title_lbl);
    if !subtitle.trim().is_empty() {
        let sub_lbl = gtk4::Label::builder()
            .label(subtitle)
            .css_classes(["mono-tag"])
            .halign(gtk4::Align::Center)
            .wrap(true)
            .justify(gtk4::Justification::Center)
            .build();
        card.append(&sub_lbl);
    }
    card
}

pub(super) fn build_diff_file_code(lines: &[DiffLine]) -> gtk4::TextView {
    let buf = gtk4::TextBuffer::new(None);
    let table = buf.tag_table();

    let mk_tag = |name: &str, fg: &str, bg: Option<&str>| {
        let tag = gtk4::TextTag::new(Some(name));
        if let Ok(rgba) = gdk::RGBA::parse(fg) {
            tag.set_foreground_rgba(Some(&rgba));
        }
        if let Some(bg_str) = bg {
            if let Ok(rgba) = gdk::RGBA::parse(bg_str) {
                tag.set_paragraph_background_rgba(Some(&rgba));
            }
        }
        table.add(&tag);
        tag
    };

    let tag_hunk = mk_tag("hunk", "#7dd3fc", None);
    let tag_ctx = mk_tag("ctx", "#d4d4d8", None);
    let tag_add = mk_tag("add", "#dcfce7", Some("rgba(34, 197, 94, 0.12)"));
    let tag_del = mk_tag("del", "#fee2e2", Some("rgba(239, 68, 68, 0.12)"));
    let tag_meta = mk_tag("meta", "#8a8a93", None);

    let mut iter = buf.end_iter();
    for (idx, line) in lines.iter().enumerate() {
        let start_offset = iter.offset();
        if idx > 0 {
            buf.insert(&mut iter, "\n");
        }
        let line_start_offset = if idx > 0 {
            start_offset + 1
        } else {
            start_offset
        };
        buf.insert(&mut iter, &line.text);
        let start_it = buf.iter_at_offset(line_start_offset);
        let tag = match line.kind {
            DiffLineKind::Hunk => &tag_hunk,
            DiffLineKind::Add => &tag_add,
            DiffLineKind::Del => &tag_del,
            DiffLineKind::Context => &tag_ctx,
            DiffLineKind::Meta => &tag_meta,
        };
        buf.apply_tag(tag, &start_it, &iter);
    }

    gtk4::TextView::builder()
        .buffer(&buf)
        .editable(false)
        .cursor_visible(false)
        .monospace(true)
        .wrap_mode(gtk4::WrapMode::None)
        .left_margin(12)
        .right_margin(12)
        .top_margin(4)
        .bottom_margin(4)
        .pixels_above_lines(2)
        .pixels_below_lines(2)
        .css_classes(["diff-code"])
        .build()
}
