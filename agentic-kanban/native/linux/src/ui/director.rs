use crate::api::DirectorStatus;
use crate::terminal::PtyTerminalWidget;
use crate::ui::{clear_box, StudioWindow, TicketTab};
use crate::vertical_label::VerticalLabel;
use gtk4::glib;
use gtk4::prelude::*;
use std::rc::Rc;
use tokio::runtime::Handle as TokioHandle;

pub const DIRECTOR_EXPANDED_WIDTH: i32 = 380;
pub const DIRECTOR_FOLDED_WIDTH: i32 = 40;

pub struct DirectorWidgets {
    pub root: gtk4::Box,
    pub expanded_pane: gtk4::Box,
    pub folded_strip: gtk4::Box,
    pub strip_btn: gtk4::Button,
    pub strip_count_label: gtk4::Label,
    pub driver_chip_btn: gtk4::MenuButton,
    pub driver_chip_label: gtk4::Label,
    pub hide_btn: gtk4::Button,
    pub board_dropdown: gtk4::DropDown,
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
    pub composer_entry: gtk4::Entry,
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

pub fn build_director_pane(tokio: TokioHandle) -> DirectorWidgets {
    let root = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .hexpand(false)
        .vexpand(true)
        .build();

    // Folded 40px vertical strip
    let folded_strip = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .width_request(DIRECTOR_FOLDED_WIDTH)
        .hexpand(false)
        .vexpand(true)
        .visible(false)
        .css_classes(["pane-director-strip"])
        .build();

    let strip_inner = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .halign(gtk4::Align::Center)
        .valign(gtk4::Align::Start)
        .spacing(14)
        .margin_top(16)
        .build();

    let strip_count_label = gtk4::Label::builder()
        .label("")
        .css_classes(["mono", "text-primary"])
        .visible(false)
        .build();

    let strip_vertical_title = VerticalLabel::new("DIRECTOR");
    strip_vertical_title.add_css_class("mono");
    strip_vertical_title.set_halign(gtk4::Align::Center);

    strip_inner.append(&strip_count_label);
    strip_inner.append(&strip_vertical_title);

    let strip_btn = gtk4::Button::builder()
        .child(&strip_inner)
        .tooltip_text("Show the director")
        .css_classes(["director-strip-btn"])
        .hexpand(true)
        .vexpand(true)
        .build();

    folded_strip.append(&strip_btn);

    // Expanded 380px Director pane
    let expanded_pane = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .width_request(DIRECTOR_EXPANDED_WIDTH)
        .hexpand(false)
        .vexpand(true)
        .css_classes(["pane-director"])
        .build();

    // Header: DIRECTOR | [Driver ▾] ... Hide
    let header = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(10)
        .height_request(44)
        .css_classes(["pane-header", "pane-header-director"])
        .build();

    let title_lbl = gtk4::Label::builder()
        .label("DIRECTOR")
        .css_classes(["section-label-white"])
        .build();

    // Driver chip popover holds director controls (board selector, status, start/pause)
    let popover_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(10)
        .margin_top(6)
        .margin_bottom(6)
        .margin_start(6)
        .margin_end(6)
        .width_request(240)
        .build();

    let board_hdr = gtk4::Label::builder()
        .label("BOARD")
        .css_classes(["mono-tag"])
        .halign(gtk4::Align::Start)
        .build();
    let board_dropdown = gtk4::DropDown::from_strings(&["No board"]);
    board_dropdown.add_css_class("overview-filter-dropdown");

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

    popover_box.append(&board_hdr);
    popover_box.append(&board_dropdown);
    popover_box.append(&status_row);
    popover_box.append(&actions_row);

    let driver_popover = gtk4::Popover::builder()
        .child(&popover_box)
        .has_arrow(false)
        .build();

    let driver_chip_label = gtk4::Label::builder()
        .label("Antigravity ▾")
        .css_classes(["mono", "text-primary"])
        .build();

    let driver_chip_btn = gtk4::MenuButton::builder()
        .child(&driver_chip_label)
        .popover(&driver_popover)
        .css_classes(["driver-chip"])
        .valign(gtk4::Align::Center)
        .tooltip_text("Director controls and board")
        .build();

    let spacer = gtk4::Box::builder().hexpand(true).build();

    let hide_btn = gtk4::Button::builder()
        .label("Hide")
        .css_classes(["studio-btn-quiet"])
        .valign(gtk4::Align::Center)
        .tooltip_text("Fold director pane")
        .build();

    header.append(&title_lbl);
    header.append(&driver_chip_btn);
    header.append(&spacer);
    header.append(&hide_btn);

    // Needs you inbox section
    let needs_you_frame = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(8)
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
        .max_content_height(240)
        .propagate_natural_height(true)
        .hscrollbar_policy(gtk4::PolicyType::Never)
        .child(&needs_you_list)
        .build();

    needs_you_frame.append(&needs_you_hdr);
    needs_you_frame.append(&needs_you_scroll);

    // Body: VTE terminal or flat stopped state
    let terminal = PtyTerminalWidget::new(tokio);
    terminal.widget().add_css_class("pty-terminal-director");
    terminal.widget().set_margin_start(16);
    terminal.widget().set_margin_end(16);
    terminal.widget().set_margin_top(12);
    terminal.widget().set_margin_bottom(12);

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
        .max_width_chars(36)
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
    body_stack.add_named(&stopped_box, Some("stopped"));
    body_stack.set_visible_child_name("stopped");

    // Bordered composer at the bottom
    let composer_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(8)
        .css_classes(["composer-box"])
        .build();
    let prompt_lbl = gtk4::Label::builder()
        .label(">")
        .css_classes(["mono", "text-dim"])
        .valign(gtk4::Align::Center)
        .build();
    let composer_entry = gtk4::Entry::builder()
        .placeholder_text("Talk to the director")
        .css_classes(["composer-entry"])
        .hexpand(true)
        .build();
    composer_box.append(&prompt_lbl);
    composer_box.append(&composer_entry);

    expanded_pane.append(&header);
    expanded_pane.append(&needs_you_frame);
    expanded_pane.append(&body_stack);
    expanded_pane.append(&composer_box);

    root.append(&folded_strip);
    root.append(&expanded_pane);

    DirectorWidgets {
        root,
        expanded_pane,
        folded_strip,
        strip_btn,
        strip_count_label,
        driver_chip_btn,
        driver_chip_label,
        hide_btn,
        board_dropdown,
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
        composer_entry,
    }
}

impl StudioWindow {
    pub(super) fn set_director_folded(&self, folded: bool) {
        self.state.borrow_mut().director_folded = folded;
        self.director.expanded_pane.set_visible(!folded);
        self.director.folded_strip.set_visible(folded);
    }

    pub(super) fn render_director(self: &Rc<Self>) {
        let (dir_board, status, inbox, base_url, has_selected_ticket) = {
            let st = self.state.borrow();
            (
                st.director_board.clone(),
                st.director_status.clone(),
                st.inbox.clone(),
                st.api.as_ref().map(|a| a.base_url().to_string()),
                st.selected_ticket.is_some(),
            )
        };

        let running = status.as_ref().map(|s| s.running).unwrap_or(false);
        let paused = status.as_ref().map(|s| s.paused).unwrap_or(false);
        let agent = status
            .as_ref()
            .map(DirectorStatus::agent_label)
            .unwrap_or("agy");
        let busy = self.director_busy.get();

        // Driver chip label
        self.director
            .driver_chip_label
            .set_text(&format_driver_chip(agent));
        self.director
            .driver_chip_btn
            .set_tooltip_text(Some(&format!("Director agent: {agent}")));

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

        let workers = status.as_ref().map(|s| s.workers.as_slice()).unwrap_or(&[]);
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
                        .max_width_chars(38)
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
                            let slug = item.slug.clone();
                            let answer_text = opt.clone();
                            btn.connect_clicked(move |_| {
                                if let Some(s) = weak.upgrade() {
                                    s.answer_inbox_question(
                                        dir_id,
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
                            let slug = item.slug.clone();
                            let e = entry.clone();
                            move || {
                                let text = e.text().trim().to_string();
                                if text.is_empty() {
                                    return;
                                }
                                e.set_text("");
                                if let Some(s) = weak.upgrade() {
                                    s.answer_inbox_question(dir_id, slug.clone(), text);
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

        // Director terminal vs stopped page
        if running {
            if let (Some(board), Some(base)) = (dir_board, base_url) {
                let ws_path = format!("/ws/boards/{}/director", board.id);
                let was_connected =
                    self.director.terminal.current_path().as_deref() == Some(&ws_path);
                self.director.body_stack.set_visible_child_name("terminal");
                self.director.terminal.connect(&base, &ws_path);
                if !was_connected && !has_selected_ticket && !self.state.borrow().director_folded {
                    self.director.terminal.focus_deferred();
                }
            }
        } else {
            self.director.terminal.disconnect();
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
            self.director.body_stack.set_visible_child_name("stopped");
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
                    s.director.terminal.focus_deferred();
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
}
