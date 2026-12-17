use crate::api::DirectorStatus;
use crate::terminal::PtyTerminalWidget;
use crate::ui::director_prefs::DRIVERS;
use crate::ui::{clear_box, DirectorTab, StudioWindow, TicketTab};
use gtk4::glib;
use gtk4::prelude::*;
use std::rc::Rc;
use tokio::runtime::Handle as TokioHandle;

/// Height of the bottom director pane before the user drags its divider.
pub const DIRECTOR_DEFAULT_HEIGHT: i32 = 320;
/// Smallest height the remembered director pane height is clamped to.
pub const DIRECTOR_MIN_HEIGHT: i32 = 120;
/// Width of the "waiting on you" column beside the director terminal.
pub const NEEDS_YOU_WIDTH: i32 = 380;

pub struct DirectorWidgets {
    /// Full-width bottom pane: header, then terminal beside the inbox.
    pub expanded_pane: gtk4::Box,
    /// Thin full-width bar shown instead of the pane while it is hidden.
    pub folded_strip: gtk4::Box,
    pub strip_btn: gtk4::Button,
    pub strip_state_label: gtk4::Label,
    pub strip_count_label: gtk4::Label,
    pub header_state_label: gtk4::Label,
    pub tab_director_btn: gtk4::Button,
    pub tab_terminal_btn: gtk4::Button,
    pub driver_chip_btn: gtk4::MenuButton,
    pub driver_chip_label: gtk4::Label,
    pub fullscreen_btn: gtk4::Button,
    pub hide_btn: gtk4::Button,
    pub board_dropdown: gtk4::DropDown,
    pub harness_current_label: gtk4::Label,
    pub harness_btns: Vec<gtk4::Button>,
    pub popover_error_label: gtk4::Label,
    pub status_label: gtk4::Label,
    pub workers_label: gtk4::Label,
    pub start_btn: gtk4::Button,
    pub pause_btn: gtk4::Button,
    pub needs_you_frame: gtk4::Box,
    pub needs_you_count: gtk4::Label,
    pub needs_you_list: gtk4::Box,
    pub body_stack: gtk4::Stack,
    pub stopped_title: gtk4::Label,
    pub stopped_desc: gtk4::Label,
    pub stopped_btn: gtk4::Button,
    pub terminal: Rc<PtyTerminalWidget>,
    pub shell: Rc<PtyTerminalWidget>,
}

/// Formats the raw director agent identifier into the Studio driver chip label.
pub fn format_driver_chip(agent: &str) -> String {
    let label = match agent.trim().to_ascii_lowercase().as_str() {
        "claude" | "claude-code" => "Claude Code",
        "agy" | "antigravity" | "" => "Antigravity",
        other => return format!("{other} ▾"),
    };
    format!("{label} ▾")
}

/// Returns the `DRIVERS` index matching a director agent identifier.
pub fn selected_driver_index(agent: &str) -> Option<usize> {
    let lower = agent.trim().to_ascii_lowercase();
    let id = match lower.as_str() {
        "claude" | "claude-code" => "claude",
        "agy" | "antigravity" | "" => "agy",
        other => other,
    };
    DRIVERS.iter().position(|(k, _)| *k == id)
}

/// One-line director state for the pane header and the hidden bar,
/// e.g. `Running · 2 workers`.
pub fn director_state_text(running: bool, paused: bool, busy: bool, workers: usize) -> String {
    let state = match (running, paused, busy) {
        (true, _, true) => "Pausing…",
        (true, _, false) => "Running",
        (false, _, true) => "Starting…",
        (false, true, false) => "Paused",
        (false, false, false) => "Stopped",
    };
    match workers {
        0 => state.to_string(),
        1 => format!("{state} · 1 worker"),
        n => format!("{state} · {n} workers"),
    }
}

/// Label and tooltip for the director fullscreen toggle button.
pub fn director_fullscreen_button(fullscreen: bool) -> (&'static str, &'static str) {
    if fullscreen {
        ("Restore", "Restore split view (Ctrl+Shift+F)")
    } else {
        ("Fullscreen", "Fullscreen the director (Ctrl+Shift+F)")
    }
}

/// Clamps a remembered director height so the pane stays usable and the
/// main section above keeps at least `DIRECTOR_MIN_HEIGHT` too.
pub fn clamp_director_height(height: i32, available: i32) -> i32 {
    let max = (available - DIRECTOR_MIN_HEIGHT).max(DIRECTOR_MIN_HEIGHT);
    height.clamp(DIRECTOR_MIN_HEIGHT, max)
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

    let tabs_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(16)
        .valign(gtk4::Align::Center)
        .build();
    let director_tab = |label: &str, tip: &str, active: bool| {
        let mut classes = vec!["director-tab"];
        if active {
            classes.push("active");
        }
        gtk4::Button::builder()
            .label(label)
            .tooltip_text(tip)
            .css_classes(classes)
            .build()
    };
    let tab_director_btn = director_tab(
        "DIRECTOR",
        "The director's terminal: type to talk to it",
        true,
    );
    let tab_terminal_btn = director_tab("TERMINAL", "A shell at the board's checkout", false);
    tabs_box.append(&tab_director_btn);
    tabs_box.append(&tab_terminal_btn);

    // Driver chip popover holds director controls (board selector, harness switch, status, start/pause)
    let popover_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(10)
        .margin_top(6)
        .margin_bottom(6)
        .margin_start(6)
        .margin_end(6)
        .width_request(260)
        .build();

    let board_hdr = gtk4::Label::builder()
        .label("BOARD")
        .css_classes(["mono-tag"])
        .halign(gtk4::Align::Start)
        .build();
    let board_dropdown = gtk4::DropDown::from_strings(&["No board"]);
    board_dropdown.add_css_class("overview-filter-dropdown");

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

    let status_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(8)
        .build();
    let status_label = gtk4::Label::builder()
        .label("Stopped")
        .css_classes(["mono-tag"])
        .halign(gtk4::Align::Start)
        .hexpand(true)
        .build();
    let workers_label = gtk4::Label::builder()
        .label("")
        .css_classes(["mono-tag"])
        .visible(false)
        .build();
    status_row.append(&status_label);
    status_row.append(&workers_label);

    let actions_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(8)
        .build();
    let start_btn = gtk4::Button::builder()
        .label("Start")
        .css_classes(["studio-btn-primary"])
        .hexpand(true)
        .build();
    let pause_btn = gtk4::Button::builder()
        .label("Pause")
        .css_classes(["studio-btn"])
        .hexpand(true)
        .visible(false)
        .build();
    actions_row.append(&start_btn);
    actions_row.append(&pause_btn);

    let popover_error_label = gtk4::Label::builder()
        .css_classes(["text-error", "mono"])
        .halign(gtk4::Align::Start)
        .wrap(true)
        .xalign(0.0)
        .visible(false)
        .build();

    popover_box.append(&board_hdr);
    popover_box.append(&board_dropdown);
    popover_box.append(&harness_hdr_row);
    popover_box.append(&harness_row);
    popover_box.append(&status_row);
    popover_box.append(&actions_row);
    popover_box.append(&popover_error_label);

    let driver_popover = gtk4::Popover::builder()
        .child(&popover_box)
        .has_arrow(false)
        .build();

    let driver_chip_label = gtk4::Label::builder()
        .label("Antigravity ▾")
        .css_classes(["mono", "text-primary"])
        .ellipsize(gtk4::pango::EllipsizeMode::End)
        .max_width_chars(18)
        .xalign(0.0)
        .build();

    let driver_chip_btn = gtk4::MenuButton::builder()
        .child(&driver_chip_label)
        .popover(&driver_popover)
        .css_classes(["driver-chip"])
        .valign(gtk4::Align::Center)
        .tooltip_text("Director controls and board")
        .build();

    let header_state_label = gtk4::Label::builder()
        .label("Stopped")
        .css_classes(["mono-tag"])
        .valign(gtk4::Align::Center)
        .hexpand(true)
        .halign(gtk4::Align::Fill)
        .ellipsize(gtk4::pango::EllipsizeMode::End)
        .max_width_chars(24)
        .xalign(0.0)
        .build();

    let (fs_label, fs_tooltip) = director_fullscreen_button(false);
    let fullscreen_btn = gtk4::Button::builder()
        .label(fs_label)
        .css_classes(["studio-btn-quiet"])
        .valign(gtk4::Align::Center)
        .tooltip_text(fs_tooltip)
        .build();

    let hide_btn = gtk4::Button::builder()
        .label("Hide")
        .css_classes(["studio-btn-quiet"])
        .valign(gtk4::Align::Center)
        .tooltip_text("Hide the director (Ctrl+Shift+D)")
        .build();

    header.append(&tabs_box);
    header.append(&driver_chip_btn);
    header.append(&header_state_label);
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
        header_state_label,
        tab_director_btn,
        tab_terminal_btn,
        driver_chip_btn,
        driver_chip_label,
        fullscreen_btn,
        hide_btn,
        board_dropdown,
        harness_current_label,
        harness_btns,
        popover_error_label,
        status_label,
        workers_label,
        start_btn,
        pause_btn,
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

impl StudioWindow {
    pub(super) fn set_director_fullscreen(self: &Rc<Self>, fullscreen: bool) {
        let was_folded = {
            let mut st = self.state.borrow_mut();
            st.director_fullscreen = fullscreen;
            if fullscreen && st.director_folded {
                st.director_folded = false;
                true
            } else {
                false
            }
        };
        let (label, tooltip) = director_fullscreen_button(fullscreen);
        self.director.fullscreen_btn.set_label(label);
        self.director.fullscreen_btn.set_tooltip_text(Some(tooltip));

        if fullscreen {
            if was_folded {
                self.director.folded_strip.set_visible(false);
                self.director.expanded_pane.set_visible(true);
            }
            self.main_overlay.set_visible(false);
            self.focus_director_visible_terminal();
        } else {
            self.main_overlay.set_visible(true);
            if !self.state.borrow().director_folded {
                self.apply_director_height();
                let weak = Rc::downgrade(self);
                glib::idle_add_local_once(move || {
                    if let Some(s) = weak.upgrade() {
                        let should_apply = {
                            let st = s.state.borrow();
                            !st.director_folded && !st.director_fullscreen
                        };
                        if should_apply {
                            s.apply_director_height();
                        }
                    }
                });
            }
        }
    }

    pub(super) fn set_director_folded(self: &Rc<Self>, folded: bool) {
        let exited_fullscreen = {
            let mut st = self.state.borrow_mut();
            st.director_folded = folded;
            if folded && st.director_fullscreen {
                st.director_fullscreen = false;
                true
            } else {
                false
            }
        };
        if exited_fullscreen {
            let (label, tooltip) = director_fullscreen_button(false);
            self.director.fullscreen_btn.set_label(label);
            self.director.fullscreen_btn.set_tooltip_text(Some(tooltip));
            self.main_overlay.set_visible(true);
        }
        let folded_height = self.studio_paned.height();
        self.director.expanded_pane.set_visible(!folded);
        self.director.folded_strip.set_visible(folded);
        if !folded {
            self.apply_director_height();
            // Hiding the bar gives its height back to the paned a frame or
            // two later, and the paned hands it to the director; place the
            // divider again once that has happened.
            let weak = Rc::downgrade(self);
            let frames = std::cell::Cell::new(0);
            self.studio_paned.add_tick_callback(move |paned, _| {
                let Some(s) = weak.upgrade() else {
                    return glib::ControlFlow::Break;
                };
                frames.set(frames.get() + 1);
                if paned.height() == folded_height && frames.get() < 10 {
                    return glib::ControlFlow::Continue;
                }
                let should_apply = {
                    let st = s.state.borrow();
                    !st.director_folded && !st.director_fullscreen
                };
                if should_apply {
                    s.apply_director_height();
                }
                glib::ControlFlow::Break
            });
            self.focus_director_visible_terminal();
        }
    }

    pub(super) fn focus_director_visible_terminal(&self) {
        match self.director.body_stack.visible_child_name().as_deref() {
            Some("terminal") => self.director.terminal.focus_deferred(),
            Some("shell") => self.director.shell.focus_deferred(),
            _ => {}
        }
    }

    pub(super) fn set_director_tab(self: &Rc<Self>, tab: DirectorTab) {
        self.state.borrow_mut().director_tab = tab;
        self.render_director();
        if !self.state.borrow().director_folded {
            self.focus_director_visible_terminal();
        }
    }

    fn set_director_tab_active(&self, tab: DirectorTab) {
        for (btn, t) in [
            (&self.director.tab_director_btn, DirectorTab::Director),
            (&self.director.tab_terminal_btn, DirectorTab::Terminal),
        ] {
            if t == tab {
                btn.add_css_class("active");
            } else {
                btn.remove_css_class("active");
            }
        }
    }

    pub(super) fn render_director(self: &Rc<Self>) {
        let (dir_board, status, inbox, base_url, has_selected_ticket, tab, folded) = {
            let st = self.state.borrow();
            (
                st.director_board.clone(),
                st.director_status.clone(),
                st.inbox.clone(),
                st.api.as_ref().map(|a| a.base_url().to_string()),
                st.selected_ticket.is_some(),
                st.director_tab,
                st.director_folded,
            )
        };

        let running = status.as_ref().map(|s| s.running).unwrap_or(false);
        let paused = status.as_ref().map(|s| s.paused).unwrap_or(false);
        let agent = status
            .as_ref()
            .map(DirectorStatus::agent_label)
            .unwrap_or("agy");
        let busy = self.director_busy.get();

        // Driver chip label & harness switch inside popover
        self.director
            .driver_chip_label
            .set_text(&format_driver_chip(agent));
        self.director
            .driver_chip_btn
            .set_tooltip_text(Some(&format!("Director agent: {agent}")));
        self.director.harness_current_label.set_text(agent);
        let chosen_driver = selected_driver_index(agent);
        let connected = status.is_some();
        for (i, btn) in self.director.harness_btns.iter().enumerate() {
            if Some(i) == chosen_driver {
                btn.add_css_class("studio-btn-on");
            } else {
                btn.remove_css_class("studio-btn-on");
            }
            btn.set_sensitive(connected && !busy);
        }

        // Status + controls inside popover
        if running {
            self.director
                .status_label
                .set_text(if busy { "Pausing…" } else { "Running" });
            self.director.start_btn.set_visible(false);
            self.director.pause_btn.set_visible(true);
            self.director.pause_btn.set_sensitive(!busy);
        } else if paused {
            self.director
                .status_label
                .set_text(if busy { "Starting…" } else { "Paused" });
            self.director.start_btn.set_label("Resume");
            self.director.start_btn.set_visible(true);
            self.director.start_btn.set_sensitive(!busy);
            self.director.pause_btn.set_visible(false);
        } else {
            self.director
                .status_label
                .set_text(if busy { "Starting…" } else { "Stopped" });
            self.director.start_btn.set_label("Start");
            self.director.start_btn.set_visible(true);
            self.director.start_btn.set_sensitive(!busy);
            self.director.pause_btn.set_visible(false);
        }

        self.director.stopped_btn.set_sensitive(!busy);
        self.director.stopped_btn.set_label(if paused {
            "Resume Director"
        } else {
            "Start Director"
        });

        self.render_director_settings();

        let workers = status.as_ref().map(|s| s.workers.as_slice()).unwrap_or(&[]);
        let state_text = director_state_text(running, paused, busy, workers.len());
        self.director.header_state_label.set_text(&state_text);
        self.director.strip_state_label.set_text(&state_text);
        if workers.is_empty() {
            self.director.workers_label.set_visible(false);
        } else {
            let label = if workers.len() == 1 {
                "1 worker".to_string()
            } else {
                format!("{} workers", workers.len())
            };
            self.director.workers_label.set_text(&label);
            self.director.workers_label.set_visible(true);
        }

        // Update waiting counters (top bar + folded strip)
        self.update_waiting_counter(inbox.len());

        // Needs you inbox list (only rebuild when board or items actually change)
        let inbox_key = (dir_board.as_ref().map(|b| b.id), inbox.clone());
        if *self.last_rendered_inbox.borrow() != inbox_key {
            *self.last_rendered_inbox.borrow_mut() = inbox_key;
            clear_box(&self.director.needs_you_list);
            if inbox.is_empty() {
                self.director.needs_you_frame.set_visible(false);
            } else {
                self.director
                    .needs_you_count
                    .set_text(&inbox.len().to_string());
                self.director.needs_you_frame.set_visible(true);
                let dir_id = dir_board.as_ref().map(|b| b.id).unwrap_or(0);

                for item in inbox {
                    let card = gtk4::Box::builder()
                        .orientation(gtk4::Orientation::Vertical)
                        .spacing(6)
                        .css_classes(["needs-you-card"])
                        .build();

                    let title_btn = gtk4::Button::builder()
                        .label(&item.title)
                        .halign(gtk4::Align::Start)
                        .css_classes(["studio-btn-quiet", "text-primary"])
                        .build();
                    {
                        let weak = Rc::downgrade(self);
                        let slug = item.slug.clone();
                        title_btn.connect_clicked(move |_| {
                            if let Some(s) = weak.upgrade() {
                                s.open_ticket_by_slug(&slug, TicketTab::Info);
                            }
                        });
                    }

                    let q_lbl = gtk4::Label::builder()
                        .label(&item.question)
                        .css_classes(["text-term"])
                        .halign(gtk4::Align::Start)
                        .wrap(true)
                        .max_width_chars(44)
                        .xalign(0.0)
                        .build();

                    card.append(&title_btn);
                    card.append(&q_lbl);

                    if !item.options.is_empty() {
                        let opts_box = gtk4::Box::builder()
                            .orientation(gtk4::Orientation::Vertical)
                            .spacing(6)
                            .build();
                        for opt in &item.options {
                            let is_rec = item.recommended.as_deref() == Some(opt.as_str());
                            let label = if is_rec {
                                format!("{opt} (Recommended)")
                            } else {
                                opt.clone()
                            };
                            let btn = gtk4::Button::with_label(&label);
                            btn.add_css_class(if is_rec {
                                "studio-btn-primary"
                            } else {
                                "studio-btn"
                            });
                            let weak = Rc::downgrade(self);
                            let item_board_id = if item.board_id > 0 {
                                item.board_id
                            } else {
                                dir_id
                            };
                            let slug = item.slug.clone();
                            let answer_text = opt.clone();
                            btn.connect_clicked(move |_| {
                                if let Some(s) = weak.upgrade() {
                                    s.answer_inbox_question(
                                        item_board_id,
                                        slug.clone(),
                                        answer_text.clone(),
                                    );
                                }
                            });
                            opts_box.append(&btn);
                        }
                        card.append(&opts_box);
                    } else {
                        let form = gtk4::Box::builder()
                            .orientation(gtk4::Orientation::Horizontal)
                            .spacing(6)
                            .build();
                        let entry = gtk4::Entry::builder()
                            .placeholder_text("Type your answer…")
                            .css_classes(["studio-entry"])
                            .hexpand(true)
                            .build();
                        let send_btn = gtk4::Button::builder()
                            .label("Answer")
                            .css_classes(["studio-btn-primary"])
                            .build();
                        let submit = {
                            let weak = Rc::downgrade(self);
                            let item_board_id = if item.board_id > 0 {
                                item.board_id
                            } else {
                                dir_id
                            };
                            let slug = item.slug.clone();
                            let e = entry.clone();
                            move || {
                                let text = e.text().trim().to_string();
                                if text.is_empty() {
                                    return;
                                }
                                e.set_text("");
                                if let Some(s) = weak.upgrade() {
                                    s.answer_inbox_question(item_board_id, slug.clone(), text);
                                }
                            }
                        };
                        {
                            let f = submit.clone();
                            send_btn.connect_clicked(move |_| f());
                        }
                        entry.connect_activate(move |_| submit());
                        form.append(&entry);
                        form.append(&send_btn);
                        card.append(&form);
                    }

                    self.director.needs_you_list.append(&card);
                }
            }
        }

        self.set_director_tab_active(tab);

        if !running {
            self.director.stopped_title.set_text(if paused {
                "DIRECTOR IS PAUSED"
            } else {
                "DIRECTOR IS STOPPED"
            });
            self.director.stopped_desc.set_text(&if paused {
                format!("Resume the director ({agent}) to reconnect to its terminal here.")
            } else {
                format!("Start the director ({agent}) to attach to its terminal here.")
            });
        }

        // Only the visible tab's WebSocket stays attached. Switching tabs
        // disconnects the outgoing terminal so both sockets aren't live at
        // once and a hidden shell can't linger on a stale board.
        match tab {
            DirectorTab::Director => {
                self.director.shell.disconnect();
                if running {
                    if let (Some(board), Some(base)) = (dir_board.as_ref(), base_url.as_deref()) {
                        let ws_path = format!("/ws/boards/{}/director", board.id);
                        let was_connected =
                            self.director.terminal.current_path().as_deref() == Some(&ws_path);
                        self.director.terminal.connect(base, &ws_path);
                        if !was_connected && !has_selected_ticket && !folded {
                            self.director.terminal.focus_deferred();
                        }
                        self.director.body_stack.set_visible_child_name("terminal");
                    } else {
                        self.director.terminal.disconnect();
                        self.director.body_stack.set_visible_child_name("stopped");
                    }
                } else {
                    self.director.terminal.disconnect();
                    self.director.body_stack.set_visible_child_name("stopped");
                }
            }
            DirectorTab::Terminal => {
                self.director.terminal.disconnect();
                if let (Some(board), Some(base)) = (dir_board.as_ref(), base_url.as_deref()) {
                    let ws_path = format!("/ws/boards/{}/shell", board.id);
                    let was_connected =
                        self.director.shell.current_path().as_deref() == Some(&ws_path);
                    self.director.shell.connect(base, &ws_path);
                    self.director.body_stack.set_visible_child_name("shell");
                    if !was_connected && !has_selected_ticket && !folded {
                        self.director.shell.focus_deferred();
                    }
                } else {
                    self.director.shell.disconnect();
                    self.director.body_stack.set_visible_child_name("stopped");
                }
            }
        }
    }

    pub(super) fn start_director(self: &Rc<Self>) {
        if self.director_busy.get() {
            return;
        }
        let (api, dir_id) = {
            let st = self.state.borrow();
            let Some(api) = st.api.clone() else { return };
            let Some(dir) = st.director_board.as_ref() else {
                return;
            };
            (api, dir.id)
        };
        self.director_busy.set(true);
        self.render_director();
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.start_director(dir_id).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            s.director_busy.set(false);
            if let Ok(Ok(status)) = res {
                s.state.borrow_mut().director_status = Some(status);
                s.render_director();
                if !s.state.borrow().director_folded {
                    s.focus_director_visible_terminal();
                }
            } else {
                s.render_director();
            }
        });
    }

    pub(super) fn pause_director(self: &Rc<Self>) {
        if self.director_busy.get() {
            return;
        }
        let (api, dir_id) = {
            let st = self.state.borrow();
            let Some(api) = st.api.clone() else { return };
            let Some(dir) = st.director_board.as_ref() else {
                return;
            };
            (api, dir.id)
        };
        self.director_busy.set(true);
        self.render_director();
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.stop_director(dir_id, true).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            s.director_busy.set(false);
            if let Ok(Ok(status)) = res {
                s.state.borrow_mut().director_status = Some(status);
            }
            s.render_director();
        });
    }

    pub(super) fn switch_director_agent(self: &Rc<Self>, agent: &'static str) {
        if self.director_busy.get() {
            return;
        }
        let (api, dir_id, current) = {
            let st = self.state.borrow();
            let Some(api) = st.api.clone() else { return };
            let Some(dir) = st.director_board.as_ref() else {
                return;
            };
            let cur = st
                .director_status
                .as_ref()
                .map(|s| s.agent_label().to_string());
            (api, dir.id, cur)
        };
        if current.as_deref() == Some(agent) {
            return;
        }
        self.director.popover_error_label.set_visible(false);
        self.director_busy.set(true);
        self.render_director();
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.set_director_agent(dir_id, agent).await })
                .await
                .map_err(|e| e.to_string())
                .and_then(|r| r);
            let Some(s) = weak.upgrade() else { return };
            s.director_busy.set(false);
            match res {
                Ok(status) => {
                    s.state.borrow_mut().director_status = Some(status);
                    s.director.terminal.disconnect();
                    s.director.popover_error_label.set_visible(false);
                }
                Err(err) => {
                    s.director.popover_error_label.set_text(&err);
                    s.director.popover_error_label.set_visible(true);
                }
            }
            s.render_director();
        });
    }

    pub(super) fn answer_inbox_question(
        self: &Rc<Self>,
        board_id: i64,
        slug: String,
        answer: String,
    ) {
        let Some(api) = self.state.borrow().api.clone() else {
            return;
        };
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.answer_question(board_id, &slug, &answer).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            if let Ok(Ok(())) = res {
                s.refresh_director_and_inbox();
                s.refresh_single_board(board_id);
            }
        });
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn formats_driver_chip_labels() {
        assert_eq!(format_driver_chip("claude"), "Claude Code ▾");
        assert_eq!(format_driver_chip("claude-code"), "Claude Code ▾");
        assert_eq!(format_driver_chip("agy"), "Antigravity ▾");
        assert_eq!(format_driver_chip("antigravity"), "Antigravity ▾");
        assert_eq!(format_driver_chip(""), "Antigravity ▾");
        assert_eq!(format_driver_chip("codex"), "codex ▾");
    }

    #[test]
    fn selected_driver_index_matches_claude_and_agy() {
        assert_eq!(selected_driver_index("claude"), Some(0));
        assert_eq!(selected_driver_index("claude-code"), Some(0));
        assert_eq!(selected_driver_index("agy"), Some(1));
        assert_eq!(selected_driver_index("antigravity"), Some(1));
        assert_eq!(selected_driver_index(""), Some(1));
        assert_eq!(selected_driver_index("unknown"), None);
    }

    #[test]
    fn director_state_text_covers_each_state() {
        assert_eq!(director_state_text(false, false, false, 0), "Stopped");
        assert_eq!(director_state_text(false, true, false, 0), "Paused");
        assert_eq!(director_state_text(false, false, true, 0), "Starting…");
        assert_eq!(director_state_text(true, false, true, 0), "Pausing…");
        assert_eq!(
            director_state_text(true, false, false, 1),
            "Running · 1 worker"
        );
        assert_eq!(
            director_state_text(true, false, false, 3),
            "Running · 3 workers"
        );
    }

    #[test]
    fn clamp_director_height_keeps_both_sections_usable() {
        assert_eq!(clamp_director_height(320, 900), 320);
        assert_eq!(clamp_director_height(10, 900), DIRECTOR_MIN_HEIGHT);
        assert_eq!(clamp_director_height(5000, 900), 900 - DIRECTOR_MIN_HEIGHT);
        // A window too short for both still yields the minimum, not a panic.
        assert_eq!(clamp_director_height(320, 100), DIRECTOR_MIN_HEIGHT);
    }

    #[test]
    fn director_fullscreen_button_labels_and_tooltips() {
        let (label, tip) = director_fullscreen_button(false);
        assert_eq!(label, "Fullscreen");
        assert!(tip.contains("Ctrl+Shift+F"));

        let (label, tip) = director_fullscreen_button(true);
        assert_eq!(label, "Restore");
        assert!(tip.contains("Ctrl+Shift+F"));
    }
}
