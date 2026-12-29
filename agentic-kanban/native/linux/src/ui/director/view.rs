use super::answers::Answered;
use super::build::{build_staff_pane, staff_page_name};
use super::model::{
    director_fullscreen_button, director_state_text, format_driver_chip, selected_driver_index,
    StaffPane, StaffProbe,
};
use crate::api::InboxItem;
use crate::api::{staff_ws_path, Board, DirectorStatus};
use crate::ui::widgets::set_active;
use crate::ui::{clear_box, DirectorTab, StudioWindow, TicketTab};
use gtk4::glib;
use gtk4::prelude::*;
use std::rc::Rc;

/// Where an answered card is drawn.
#[derive(Clone, Copy)]
pub(in crate::ui) enum CardPlace {
    Inbox { has_next: bool },
    Ticket,
}

impl StudioWindow {
    pub(crate) fn set_director_fullscreen(self: &Rc<Self>, fullscreen: bool) {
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
        let (icon, tooltip) = director_fullscreen_button(fullscreen);
        self.director
            .fullscreen_btn
            .set_child(Some(&gtk4::Image::from_icon_name(icon)));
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

    pub(crate) fn set_director_folded(self: &Rc<Self>, folded: bool) {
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
            let (icon, tooltip) = director_fullscreen_button(false);
            self.director
                .fullscreen_btn
                .set_child(Some(&gtk4::Image::from_icon_name(icon)));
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

    pub(crate) fn focus_director_visible_terminal(&self) {
        match self.director.body_stack.visible_child_name().as_deref() {
            Some("terminal") => self.director.terminal.focus_deferred(),
            Some("shell") => self.director.shell.focus_deferred(),
            Some(name) if name.starts_with("staff:") => {
                let staff = name.strip_prefix("staff:").unwrap_or("");
                let pane = self
                    .director
                    .staff_tabs
                    .borrow()
                    .iter()
                    .find(|pane| pane.name == staff)
                    .cloned();
                if let Some(pane) = pane {
                    pane.terminal.focus_deferred();
                }
            }
            _ => {}
        }
    }

    pub(crate) fn reset_staff_tabs(self: &Rc<Self>) {
        *self.staff_tabs_key.borrow_mut() = None;
        *self.last_staff_probe.borrow_mut() = None;
        for pane in self.director.staff_tabs.borrow().iter() {
            pane.terminal.disconnect();
        }
    }

    fn sync_staff_tabs(self: &Rc<Self>, board: Option<&Board>) {
        // Staff belong to the selected project board (not the repo-root
        // director board); the captured board id routes close/send events.
        let board_id = board.map(|b| b.id).unwrap_or(0);
        let names: Vec<String> = board.map(|b| b.staff.clone()).unwrap_or_default();
        let key = (board_id, names.clone());
        if self.staff_tabs_key.borrow().as_ref() == Some(&key) {
            return;
        }
        *self.staff_tabs_key.borrow_mut() = Some(key);

        let old: Vec<Rc<StaffPane>> = {
            let mut panes = self.director.staff_tabs.borrow_mut();
            std::mem::take(&mut *panes)
        };
        for pane in old {
            pane.terminal.disconnect();
            self.director.tabs_box.remove(&pane.button);
            self.director.body_stack.remove(&pane.page);
        }
        let reset_tab = matches!(
            &self.state.borrow().director_tab,
            DirectorTab::Staff(name) if !names.iter().any(|n| n == name)
        );
        if reset_tab {
            self.state.borrow_mut().director_tab = DirectorTab::Director;
        }

        let mut panes = Vec::new();
        for name in names {
            let pane = build_staff_pane(self.tokio.clone(), &name);
            {
                let weak = Rc::downgrade(self);
                let staff_name = name.clone();
                pane.button.connect_clicked(move |_| {
                    if let Some(s) = weak.upgrade() {
                        s.set_director_tab(DirectorTab::Staff(staff_name.clone()));
                    }
                });
            }
            {
                let weak = Rc::downgrade(self);
                let staff_name = name.clone();
                pane.terminal.set_on_closed(Some(Rc::new(move || {
                    if let Some(s) = weak.upgrade() {
                        s.handle_staff_terminal_closed(board_id, staff_name.clone());
                    }
                })));
            }
            let send = {
                let weak = Rc::downgrade(self);
                let staff_name = name.clone();
                let entry_weak = pane.entry.downgrade();
                move || {
                    let Some(entry) = entry_weak.upgrade() else {
                        return;
                    };
                    let text = entry.text().trim().to_string();
                    if text.is_empty() {
                        return;
                    }
                    entry.set_text("");
                    if let Some(s) = weak.upgrade() {
                        s.send_staff_message(board_id, staff_name.clone(), text);
                    }
                }
            };
            {
                let f = send.clone();
                pane.send_btn.connect_clicked(move |_| f());
            }
            pane.entry.connect_activate(move |_| send());
            self.director.tabs_box.append(&pane.button);
            self.director
                .body_stack
                .add_named(&pane.page, Some(&staff_page_name(&name)));
            panes.push(pane);
        }
        *self.director.staff_tabs.borrow_mut() = panes;
    }

    pub(crate) fn set_director_tab(self: &Rc<Self>, tab: DirectorTab) {
        self.state.borrow_mut().director_tab = tab;
        self.render_director();
        if !self.state.borrow().director_folded {
            self.focus_director_visible_terminal();
        }
    }

    fn set_director_tab_active(&self, tab: &DirectorTab) {
        let mut buttons = vec![
            self.director.tab_director_btn.clone(),
            self.director.tab_terminal_btn.clone(),
        ];
        let mut active = match tab {
            DirectorTab::Director => Some(0),
            DirectorTab::Terminal => Some(1),
            DirectorTab::Staff(_) => None,
        };
        for (i, pane) in self.director.staff_tabs.borrow().iter().enumerate() {
            buttons.push(pane.button.clone());
            if let DirectorTab::Staff(name) = tab {
                if name == &pane.name {
                    active = Some(i + 2);
                }
            }
        }
        set_active(&buttons, active);
    }

    pub(crate) fn render_director(self: &Rc<Self>) {
        let staff_board_pre = self.state.borrow().staff_board();
        self.sync_staff_tabs(staff_board_pre.as_ref());
        let (dir_board, staff_board, status, inbox, base_url, has_selected_ticket, tab, folded) = {
            let st = self.state.borrow();
            (
                st.director_board.clone(),
                st.staff_board(),
                st.director_status.clone(),
                st.inbox.clone(),
                st.api.as_ref().map(|a| a.base_url().to_string()),
                st.selected_ticket.is_some(),
                st.director_tab.clone(),
                st.director_folded,
            )
        };

        let running = status.as_ref().map(|s| s.running).unwrap_or(false);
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

        // Controls inside popover
        if running {
            self.director.start_btn.set_visible(false);
            self.director.stop_btn.set_visible(true);
            self.director.stop_btn.set_sensitive(!busy);
        } else {
            self.director.start_btn.set_label("Start");
            self.director.start_btn.set_visible(true);
            self.director.start_btn.set_sensitive(!busy);
            self.director.stop_btn.set_visible(false);
        }

        self.director.stopped_btn.set_sensitive(!busy);
        self.director.stopped_btn.set_label("Start Director");

        self.render_director_settings();

        let workers = status.as_ref().map(|s| s.workers.as_slice()).unwrap_or(&[]);
        let state_text = director_state_text(running, busy, workers.len());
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
        let (open, answered, revision) = {
            let answers = self.answers.borrow();
            let open: Vec<InboxItem> = answers.open(&inbox).into_iter().cloned().collect();
            (open, answers.answered().cloned(), answers.revision())
        };
        self.update_waiting_counter(open.len());
        // The open ticket shows the same question and answer state.
        self.render_ticket_question();

        // Needs you inbox list (only rebuild when names or items actually change)
        let names = inbox.iter().map(Self::question_board_label).collect();
        let inbox_key = (names, inbox.clone(), revision);
        if *self.last_rendered_inbox.borrow() != inbox_key {
            *self.last_rendered_inbox.borrow_mut() = inbox_key;
            clear_box(&self.director.needs_you_list);
            if open.is_empty() && answered.is_none() {
                self.director.needs_you_frame.set_visible(false);
            } else {
                self.director
                    .needs_you_count
                    .set_text(&open.len().to_string());
                self.director.needs_you_frame.set_visible(true);
                if let Some(answered) = &answered {
                    let card = self.answered_card(
                        answered,
                        CardPlace::Inbox {
                            has_next: !open.is_empty(),
                        },
                    );
                    self.director.needs_you_list.append(&card);
                }

                for item in open {
                    let card = self.question_card(&item, true);
                    self.director.needs_you_list.append(&card);
                }
            }
        }

        self.set_director_tab_active(&tab);

        let probe_key = match &tab {
            DirectorTab::Staff(name) => staff_board.as_ref().map(|b| (b.id, name.clone(), running)),
            _ => None,
        };
        let probe_changed = self.last_staff_probe.borrow().as_ref() != probe_key.as_ref();
        if probe_changed {
            if let Some((_, name, _)) = &probe_key {
                let pane = self
                    .director
                    .staff_tabs
                    .borrow()
                    .iter()
                    .find(|pane| &pane.name == name)
                    .cloned();
                if let Some(pane) = pane {
                    pane.probe.set(StaffProbe::Unchecked);
                    pane.terminal.disconnect();
                }
            }
            *self.last_staff_probe.borrow_mut() = probe_key;
        }

        if !running {
            self.director.stopped_title.set_text("DIRECTOR IS STOPPED");
            self.director.stopped_desc.set_text(&format!(
                "Start the director ({agent}) to attach to its terminal here."
            ));
        }

        // Only the visible tab's WebSocket stays attached. Switching tabs
        // disconnects the outgoing terminal so both sockets aren't live at
        // once and hidden staff tabs can't linger on a stale board/agent.
        let active_staff = match &tab {
            DirectorTab::Staff(name) => Some(name.as_str()),
            _ => None,
        };
        let panes: Vec<Rc<StaffPane>> = self.director.staff_tabs.borrow().clone();
        for pane in &panes {
            if active_staff != Some(pane.name.as_str()) {
                pane.terminal.disconnect();
            }
        }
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
            DirectorTab::Staff(ref name) => {
                self.director.terminal.disconnect();
                self.director.shell.disconnect();
                if let Some(pane) = panes.iter().find(|pane| &pane.name == name).cloned() {
                    if pane.probe.get() == StaffProbe::Unchecked {
                        if let Some(board) = staff_board.as_ref() {
                            if base_url.is_some() {
                                pane.probe.set(StaffProbe::Checking);
                                self.set_staff_placeholder(&pane);
                                pane.stack.set_visible_child_name("placeholder");
                                pane.input_row.set_visible(false);
                                self.probe_staff(board.id, name.clone());
                            } else {
                                pane.probe.set(StaffProbe::Unavailable);
                            }
                        } else {
                            pane.probe.set(StaffProbe::Unavailable);
                        }
                    }
                    let page_name = staff_page_name(name);
                    if pane.probe.get() == StaffProbe::Running {
                        if let (Some(board), Some(base)) =
                            (staff_board.as_ref(), base_url.as_deref())
                        {
                            let ws_path = staff_ws_path(board.id, name);
                            let was_connected =
                                pane.terminal.current_path().as_deref() == Some(ws_path.as_str());
                            pane.terminal.connect(base, &ws_path);
                            pane.stack.set_visible_child_name("terminal");
                            pane.input_row.set_visible(true);
                            if !was_connected && !has_selected_ticket && !folded {
                                pane.terminal.focus_deferred();
                            }
                        } else {
                            pane.terminal.disconnect();
                            self.set_staff_placeholder(&pane);
                            pane.stack.set_visible_child_name("placeholder");
                            pane.input_row.set_visible(false);
                        }
                    } else {
                        pane.terminal.disconnect();
                        self.set_staff_placeholder(&pane);
                        pane.stack.set_visible_child_name("placeholder");
                        pane.input_row.set_visible(false);
                    }
                    self.director.body_stack.set_visible_child_name(&page_name);
                } else {
                    self.director.body_stack.set_visible_child_name("stopped");
                }
            }
        }
    }

    /// The board label the server built, naming the board a question came
    /// from: the inbox spans every board, so a ticket title alone does not
    /// identify one.
    pub(in crate::ui) fn question_board_label(item: &InboxItem) -> String {
        item.project_label.clone()
    }

    fn board_name_line(&self, label: String) -> gtk4::Label {
        gtk4::Label::builder()
            .label(label)
            .css_classes(["mono-tag"])
            .halign(gtk4::Align::Start)
            .wrap(true)
            .max_width_chars(44)
            .xalign(0.0)
            .build()
    }

    /// One open question. The inbox titles it with its ticket; on the ticket
    /// itself the title is left out.
    pub(in crate::ui) fn question_card(
        self: &Rc<Self>,
        item: &InboxItem,
        with_title: bool,
    ) -> gtk4::Box {
        let item = item.clone();
        let (sending, failure, draft) = {
            let answers = self.answers.borrow();
            (
                answers.is_sending(&item),
                answers.failure(&item),
                answers.draft(&item).to_string(),
            )
        };
        let card = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .spacing(6)
            .css_classes(["needs-you-card"])
            .build();
        card.append(&self.board_name_line(Self::question_board_label(&item)));

        if with_title {
            let title_btn = gtk4::Button::builder()
                .label(&item.title)
                .halign(gtk4::Align::Start)
                .css_classes(["studio-btn-quiet", "text-primary"])
                .build();
            let weak = Rc::downgrade(self);
            let (board_id, slug) = (item.board_id, item.slug.clone());
            title_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.open_ticket_by_slug(board_id, &slug, TicketTab::Info);
                }
            });
            card.append(&title_btn);
        }

        let q_lbl = gtk4::Label::builder()
            .label(&item.question)
            .css_classes(["text-term"])
            .halign(gtk4::Align::Start)
            .wrap(true)
            .max_width_chars(44)
            .xalign(0.0)
            .build();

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
                btn.set_sensitive(!sending);
                let weak = Rc::downgrade(self);
                let item = item.clone();
                let answer_text = opt.clone();
                btn.connect_clicked(move |_| {
                    if let Some(s) = weak.upgrade() {
                        s.answer_inbox_question(item.clone(), answer_text.clone());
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
            entry.set_text(&draft);
            entry.set_sensitive(!sending);
            send_btn.set_sensitive(!sending);
            {
                let weak = Rc::downgrade(self);
                let item = item.clone();
                entry.connect_changed(move |e| {
                    if let Some(s) = weak.upgrade() {
                        s.answers.borrow_mut().set_draft(&item, &e.text());
                    }
                });
            }
            let submit = {
                let weak = Rc::downgrade(self);
                let item = item.clone();
                let entry_weak = entry.downgrade();
                move || {
                    let Some(e) = entry_weak.upgrade() else {
                        return;
                    };
                    let text = e.text().trim().to_string();
                    if text.is_empty() {
                        return;
                    }
                    if let Some(s) = weak.upgrade() {
                        s.answer_inbox_question(item.clone(), text);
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

        let dismiss = gtk4::Button::builder()
            .label("Dismiss")
            .tooltip_text("Close this question without answering it")
            .halign(gtk4::Align::End)
            .css_classes(["studio-btn-quiet"])
            .sensitive(!sending)
            .build();
        {
            let weak = Rc::downgrade(self);
            let item = item.clone();
            dismiss.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.dismiss_inbox_question(item.clone());
                }
            });
        }
        card.append(&dismiss);

        if let Some(message) = failure {
            let err = gtk4::Label::builder()
                .label(message)
                .css_classes(["text-error"])
                .halign(gtk4::Align::Start)
                .wrap(true)
                .max_width_chars(44)
                .xalign(0.0)
                .build();
            card.append(&err);
        }

        card
    }

    /// The confirmation that stands where the answered question was.
    pub(in crate::ui) fn answered_card(
        self: &Rc<Self>,
        answered: &Answered,
        place: CardPlace,
    ) -> gtk4::Box {
        let card = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .spacing(6)
            .css_classes(["needs-you-card"])
            .build();
        card.append(&self.board_name_line(Self::question_board_label(&answered.item)));
        if let CardPlace::Inbox { .. } = place {
            let title_btn = gtk4::Button::builder()
                .label(&answered.item.title)
                .halign(gtk4::Align::Start)
                .css_classes(["studio-btn-quiet", "text-primary"])
                .build();
            let weak = Rc::downgrade(self);
            let (board_id, slug) = (answered.item.board_id, answered.item.slug.clone());
            title_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.open_ticket_by_slug(board_id, &slug, TicketTab::Info);
                }
            });
            card.append(&title_btn);
        }
        let line = |text: &str, class: &str| {
            gtk4::Label::builder()
                .label(text)
                .css_classes([class])
                .halign(gtk4::Align::Start)
                .wrap(true)
                .max_width_chars(44)
                .xalign(0.0)
                .build()
        };
        card.append(&line(&answered.item.question, "text-term"));
        card.append(&line(
            &format!("You answered: {}", answered.answer),
            "text-term",
        ));
        if !answered.delivered {
            card.append(&line(
                "Saved, but the director was not told: it is stopped or its notifications are off.",
                "text-error",
            ));
        }
        let has_next = matches!(place, CardPlace::Inbox { has_next: true });
        let next = gtk4::Button::with_label(if has_next { "Next question" } else { "Done" });
        next.add_css_class("studio-btn");
        let weak = Rc::downgrade(self);
        next.connect_clicked(move |_| {
            if let Some(s) = weak.upgrade() {
                match place {
                    CardPlace::Inbox { .. } => s.next_inbox_question(),
                    CardPlace::Ticket => s.dismiss_answer(),
                }
            }
        });
        card.append(&next);
        card
    }
}
