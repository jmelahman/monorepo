use crate::api::Session;
use crate::protocol::project_label;
use crate::terminal::PtyTerminalWidget;
use crate::ui::{clear_box, MainView, SelectedTicket, StudioWindow, TicketInfoKey, TicketTab};
use gtk4::glib;
use gtk4::prelude::*;
use std::rc::Rc;
use tokio::runtime::Handle as TokioHandle;

pub struct TicketWidgets {
    pub root: gtk4::Box,
    pub content_stack: gtk4::Stack,
    pub meta_label: gtk4::Label,
    pub title_label: gtk4::Label,
    pub tab_terminal_btn: gtk4::Button,
    pub tab_info_btn: gtk4::Button,
    pub body_stack: gtk4::Stack,
    pub status_title: gtk4::Label,
    pub status_desc: gtk4::Label,
    pub start_session_btn: gtk4::Button,
    pub terminal: Rc<PtyTerminalWidget>,
    pub info_box: gtk4::Box,
}

/// Returns true when a ticket's session already has a live PTY to attach to.
pub fn is_session_attachable(session: Option<&Session>) -> bool {
    session.is_some_and(|s| matches!(s.status.as_str(), "working" | "idle" | "awaiting_perm"))
}

/// Picks the initial tab when opening a ticket without an explicit tab:
/// Info for waiting tickets or tickets without an active session, Terminal
/// when a live worker session is already running.
pub(super) fn default_ticket_tab(is_waiting: bool, session: Option<&Session>) -> TicketTab {
    if is_waiting || !is_session_attachable(session) {
        TicketTab::Info
    } else {
        TicketTab::Terminal
    }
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
        .halign(gtk4::Align::Start)
        .ellipsize(gtk4::pango::EllipsizeMode::End)
        .build();
    let title_label = gtk4::Label::builder()
        .label("")
        .css_classes(["ticket-pane-title"])
        .halign(gtk4::Align::Start)
        .ellipsize(gtk4::pango::EllipsizeMode::End)
        .build();
    titles.append(&meta_label);
    titles.append(&title_label);

    let close_btn = gtk4::Button::builder()
        .label("Close")
        .css_classes(["studio-btn-quiet"])
        .valign(gtk4::Align::Start)
        .tooltip_text("Close ticket (Ctrl+Shift+W)")
        .action_name("win.close-ticket")
        .build();

    header.append(&titles);
    header.append(&close_btn);

    // Ticket tabs bar
    let tabs_bar = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(20)
        .css_classes(["ticket-tabs-bar"])
        .build();

    let tab_terminal_btn = gtk4::Button::builder()
        .label("TERMINAL")
        .css_classes(["ticket-tab", "active"])
        .build();
    let tab_info_btn = gtk4::Button::builder()
        .label("INFO")
        .css_classes(["ticket-tab"])
        .build();
    tabs_bar.append(&tab_terminal_btn);
    tabs_bar.append(&tab_info_btn);

    let terminal = PtyTerminalWidget::new(tokio);
    terminal.widget().add_css_class("pty-terminal-ticket");
    terminal.widget().set_margin_start(20);
    terminal.widget().set_margin_end(20);
    terminal.widget().set_margin_top(16);
    terminal.widget().set_margin_bottom(16);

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
        .label("NO ACTIVE SESSION")
        .css_classes(["section-label-white"])
        .build();
    let status_desc = gtk4::Label::builder()
        .label("Start a worker session to attach a terminal here.")
        .css_classes(["mono", "text-dim"])
        .wrap(true)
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

    let info_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(12)
        .css_classes(["ticket-info-body"])
        .build();
    let info_scroll = gtk4::ScrolledWindow::builder()
        .vexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::Never)
        .child(&info_box)
        .build();

    let body_stack = gtk4::Stack::builder().hexpand(true).vexpand(true).build();
    body_stack.add_named(terminal.widget(), Some("terminal"));
    body_stack.add_named(&status_box, Some("starting"));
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
        title_label,
        tab_terminal_btn,
        tab_info_btn,
        body_stack,
        status_title,
        status_desc,
        start_session_btn,
        terminal,
        info_box,
    }
}

impl StudioWindow {
    pub(super) fn open_ticket_by_slug(self: &Rc<Self>, slug: &str, tab: TicketTab) {
        let found = {
            let st = self.state.borrow();
            st.board_states.iter().find_map(|(&bid, bs)| {
                bs.tickets
                    .iter()
                    .find(|t| t.slug == slug)
                    .map(|t| (bid, t.id))
            })
        };
        if let Some((bid, tid)) = found {
            self.open_ticket(bid, tid, Some(tab));
        }
    }

    pub(super) fn open_ticket(
        self: &Rc<Self>,
        board_id: i64,
        ticket_id: i64,
        force_tab: Option<TicketTab>,
    ) {
        let changed = {
            let mut st = self.state.borrow_mut();
            let next = SelectedTicket {
                board_id,
                ticket_id,
            };
            let is_new = st.selected_ticket.as_ref() != Some(&next);
            let is_waiting = st
                .board_states
                .get(&board_id)
                .and_then(|bs| bs.tickets.iter().find(|t| t.id == ticket_id))
                .is_some_and(|t| st.inbox.iter().any(|q| q.slug == t.slug));
            let session = st
                .board_states
                .get(&board_id)
                .and_then(|bs| bs.sessions.iter().find(|s| s.ticket_id == ticket_id));
            let next_tab = force_tab.unwrap_or_else(|| default_ticket_tab(is_waiting, session));
            st.selected_ticket = Some(next);
            st.ticket_tab = next_tab;
            if is_new {
                st.selected_file_ticket = None;
            }
            is_new
        };

        if changed {
            self.ticket.terminal.disconnect();
        }
        // Opening a ticket (from a Board card, the sidebar or the inbox)
        // always shows it in Sidebar + ticket view without auto-starting a
        // stray worker session.
        self.set_main_view(MainView::Ticket);
        self.ticket.content_stack.set_visible_child_name("open");

        self.render_tickets_list();
        self.sync_ticket_view(true);
        self.fetch_selected_file_ticket(board_id, ticket_id);
    }

    pub(super) fn start_selected_ticket_session(self: &Rc<Self>) {
        let Some(sel) = self.state.borrow().selected_ticket.clone() else {
            return;
        };
        self.ticket.status_title.set_text("STARTING SESSION…");
        self.ticket
            .status_desc
            .set_text("Preparing the ticket's agent terminal.");
        self.ticket.start_session_btn.set_visible(false);
        self.ensure_and_start_ticket_session(sel.board_id, sel.ticket_id);
    }

    pub(super) fn close_ticket(self: &Rc<Self>) {
        self.state.borrow_mut().selected_ticket = None;
        self.state.borrow_mut().selected_file_ticket = None;
        self.ticket.terminal.disconnect();
        self.ticket.content_stack.set_visible_child_name("empty");
        self.render_tickets_list();
        if !self.state.borrow().director_folded
            && self.director.body_stack.visible_child_name().as_deref() == Some("terminal")
        {
            self.director.terminal.focus_deferred();
        }
    }

    fn fetch_selected_file_ticket(self: &Rc<Self>, board_id: i64, ticket_id: i64) {
        let (api, slug) = {
            let st = self.state.borrow();
            let Some(api) = st.api.clone() else { return };
            let slug = st
                .board_states
                .get(&board_id)
                .and_then(|bs| bs.tickets.iter().find(|t| t.id == ticket_id))
                .map(|t| t.slug.clone())
                .unwrap_or_default();
            (api, slug)
        };
        if slug.is_empty() {
            return;
        }
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.get_file_ticket(board_id, &slug).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            if let Ok(Ok(ft)) = res {
                let matches = s.state.borrow().selected_ticket
                    == Some(SelectedTicket {
                        board_id,
                        ticket_id,
                    });
                if matches {
                    s.state.borrow_mut().selected_file_ticket = ft;
                    s.render_ticket_info();
                }
            }
        });
    }

    fn ensure_and_start_ticket_session(self: &Rc<Self>, board_id: i64, ticket_id: i64) {
        let (api, existing_session) = {
            let st = self.state.borrow();
            let Some(api) = st.api.clone() else { return };
            let sess = st
                .board_states
                .get(&board_id)
                .and_then(|bs| bs.sessions.iter().find(|s| s.ticket_id == ticket_id))
                .cloned();
            (api, sess)
        };

        let needs_start = match existing_session.as_ref() {
            None => true,
            Some(sess) => !matches!(sess.status.as_str(), "working" | "idle" | "awaiting_perm"),
        };
        if !needs_start {
            return;
        }

        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move {
                    let sess = match existing_session {
                        Some(s) => s,
                        None => api.ensure_session(ticket_id).await?,
                    };
                    if matches!(sess.status.as_str(), "working" | "idle" | "awaiting_perm") {
                        Ok(sess)
                    } else {
                        api.start_session(sess.id).await
                    }
                })
                .await;

            let Some(s) = weak.upgrade() else { return };
            match res {
                Ok(Ok(sess)) => {
                    {
                        let mut st = s.state.borrow_mut();
                        if let Some(bs) = st.board_states.get_mut(&board_id) {
                            if let Some(slot) = bs.sessions.iter_mut().find(|x| x.id == sess.id) {
                                *slot = sess;
                            } else {
                                bs.sessions.push(sess);
                            }
                        }
                    }
                    let still_selected = s.state.borrow().selected_ticket
                        == Some(SelectedTicket {
                            board_id,
                            ticket_id,
                        });
                    s.sync_ticket_view(still_selected);
                }
                Ok(Err(err)) => {
                    s.ticket.status_title.set_text("SESSION FAILED TO START");
                    s.ticket.status_desc.set_text(&err);
                    s.ticket.start_session_btn.set_visible(true);
                }
                Err(err) => {
                    s.ticket.status_title.set_text("SESSION FAILED TO START");
                    s.ticket.status_desc.set_text(&err.to_string());
                    s.ticket.start_session_btn.set_visible(true);
                }
            }
        });
    }

    pub(super) fn sync_ticket_view(&self, focus_terminal: bool) {
        let (selected, tab, ticket, col_name, project_name, session, base_url) = {
            let st = self.state.borrow();
            let Some(sel) = st.selected_ticket.clone() else {
                self.ticket.content_stack.set_visible_child_name("empty");
                return;
            };
            let bs = st.board_states.get(&sel.board_id);
            let ticket = bs.and_then(|b| b.tickets.iter().find(|t| t.id == sel.ticket_id).cloned());
            let col_name = ticket
                .as_ref()
                .and_then(|t| bs.and_then(|b| b.columns.iter().find(|c| c.id == t.column_id)))
                .map(|c| c.name.clone())
                .unwrap_or_default();
            let project_name = bs
                .map(|b| project_label(&b.board, st.director_board.as_ref()))
                .unwrap_or_default();
            let session = bs.and_then(|b| {
                b.sessions
                    .iter()
                    .find(|s| s.ticket_id == sel.ticket_id)
                    .cloned()
            });
            let base_url = st.api.as_ref().map(|a| a.base_url().to_string());
            (
                sel,
                st.ticket_tab,
                ticket,
                col_name,
                project_name,
                session,
                base_url,
            )
        };

        let Some(ticket) = ticket else {
            return;
        };
        self.ticket.content_stack.set_visible_child_name("open");
        self.ticket.title_label.set_text(&ticket.title);
        let status_str = session
            .as_ref()
            .map(|s| format!(" · {}", s.status))
            .unwrap_or_default();
        self.ticket
            .meta_label
            .set_text(&format!("{project_name} · {col_name}{status_str}"));

        match tab {
            TicketTab::Terminal => {
                self.ticket.tab_terminal_btn.add_css_class("active");
                self.ticket.tab_info_btn.remove_css_class("active");
                if let (Some(sess), Some(base)) = (session, base_url) {
                    if is_session_attachable(Some(&sess)) {
                        let ws_path = format!("/ws/sessions/{}/pty", sess.id);
                        self.ticket.body_stack.set_visible_child_name("terminal");
                        if self.ticket.terminal.current_path().as_deref() != Some(&ws_path) {
                            self.ticket.terminal.connect(&base, &ws_path);
                        }
                        if focus_terminal {
                            self.ticket.terminal.focus_deferred();
                        }
                    } else if sess.status == "starting" {
                        self.ticket.status_title.set_text("STARTING SESSION…");
                        self.ticket
                            .status_desc
                            .set_text(&format!("Ticket #{} (starting)", selected.ticket_id));
                        self.ticket.start_session_btn.set_visible(false);
                        self.ticket.body_stack.set_visible_child_name("starting");
                    } else {
                        self.ticket.status_title.set_text("SESSION STOPPED");
                        self.ticket.status_desc.set_text(
                            "Start a worker session to attach a terminal to this ticket.",
                        );
                        self.ticket.start_session_btn.set_visible(true);
                        self.ticket.body_stack.set_visible_child_name("starting");
                    }
                } else {
                    self.ticket.status_title.set_text("NO ACTIVE SESSION");
                    self.ticket
                        .status_desc
                        .set_text("Start a worker session to attach a terminal to this ticket.");
                    self.ticket.start_session_btn.set_visible(true);
                    self.ticket.body_stack.set_visible_child_name("starting");
                }
            }
            TicketTab::Info => {
                self.ticket.tab_terminal_btn.remove_css_class("active");
                self.ticket.tab_info_btn.add_css_class("active");
                self.render_ticket_info();
                self.ticket.body_stack.set_visible_child_name("info");
            }
        }
    }

    pub(super) fn render_ticket_info(&self) {
        let key: Option<TicketInfoKey> = {
            let st = self.state.borrow();
            let Some(sel) = st.selected_ticket.as_ref() else {
                *self.last_rendered_ticket_info.borrow_mut() = None;
                clear_box(&self.ticket.info_box);
                return;
            };
            let Some(bs) = st.board_states.get(&sel.board_id) else {
                *self.last_rendered_ticket_info.borrow_mut() = None;
                clear_box(&self.ticket.info_box);
                return;
            };
            let Some(ticket) = bs.tickets.iter().find(|t| t.id == sel.ticket_id) else {
                *self.last_rendered_ticket_info.borrow_mut() = None;
                clear_box(&self.ticket.info_box);
                return;
            };
            let col_name = bs
                .columns
                .iter()
                .find(|c| c.id == ticket.column_id)
                .map(|c| c.name.clone())
                .unwrap_or_else(|| "Unknown".to_string());

            let session_line = bs
                .sessions
                .iter()
                .find(|s| s.ticket_id == sel.ticket_id)
                .map(|sess| {
                    let mut parts = vec![format!("Session: {}", sess.status)];
                    if let Some(h) = sess.harness.as_deref().filter(|s| !s.is_empty()) {
                        parts.push(format!("Harness: {h}"));
                    }
                    if !sess.branch_name.is_empty() {
                        parts.push(format!("Branch: {}", sess.branch_name));
                    }
                    if !sess.worktree_path.is_empty() {
                        parts.push(format!("Worktree: {}", sess.worktree_path));
                    }
                    parts.join("   ·   ")
                });

            let body_text = st
                .selected_file_ticket
                .as_ref()
                .and_then(|ft| ft.body.as_deref())
                .filter(|b| !b.trim().is_empty())
                .unwrap_or(ticket.body.as_str())
                .trim()
                .to_string();

            let notes = st
                .selected_file_ticket
                .as_ref()
                .map(|ft| {
                    ft.notes
                        .iter()
                        .map(|n| (n.author.clone(), n.at.clone(), n.text.clone()))
                        .collect()
                })
                .unwrap_or_default();

            Some(TicketInfoKey {
                board_id: sel.board_id,
                ticket_id: sel.ticket_id,
                col_name,
                slug: ticket.slug.clone(),
                session_line,
                body_text,
                notes,
            })
        };

        let Some(info) = key else {
            return;
        };
        if self.last_rendered_ticket_info.borrow().as_ref() == Some(&info) {
            return;
        }
        *self.last_rendered_ticket_info.borrow_mut() = Some(info.clone());
        clear_box(&self.ticket.info_box);

        let meta_lbl = gtk4::Label::builder()
            .label(format!(
                "Column: {}   ·   Slug: {}",
                info.col_name, info.slug
            ))
            .css_classes(["mono-tag"])
            .halign(gtk4::Align::Start)
            .selectable(true)
            .build();
        self.ticket.info_box.append(&meta_lbl);

        if let Some(sess_text) = info.session_line.as_deref() {
            let sess_lbl = gtk4::Label::builder()
                .label(sess_text)
                .css_classes(["mono-tag"])
                .halign(gtk4::Align::Start)
                .wrap(true)
                .xalign(0.0)
                .selectable(true)
                .build();
            self.ticket.info_box.append(&sess_lbl);
        }

        if !info.body_text.is_empty() {
            let body_hdr = gtk4::Label::builder()
                .label("DESCRIPTION")
                .css_classes(["section-label"])
                .halign(gtk4::Align::Start)
                .margin_top(6)
                .build();
            let body_lbl = gtk4::Label::builder()
                .label(&info.body_text)
                .css_classes(["text-term"])
                .halign(gtk4::Align::Start)
                .wrap(true)
                .xalign(0.0)
                .selectable(true)
                .build();
            self.ticket.info_box.append(&body_hdr);
            self.ticket.info_box.append(&body_lbl);
        }

        if !info.notes.is_empty() {
            let notes_hdr = gtk4::Label::builder()
                .label(format!("NOTES ({})", info.notes.len()))
                .css_classes(["section-label"])
                .halign(gtk4::Align::Start)
                .margin_top(8)
                .build();
            self.ticket.info_box.append(&notes_hdr);

            for (author, at, text_str) in &info.notes {
                let note_card = gtk4::Box::builder()
                    .orientation(gtk4::Orientation::Vertical)
                    .spacing(4)
                    .css_classes(["ticket-note-card"])
                    .build();
                let who = gtk4::Label::builder()
                    .label(format!("{author} · {at}"))
                    .css_classes(["mono-tag"])
                    .halign(gtk4::Align::Start)
                    .build();
                let text = gtk4::Label::builder()
                    .label(text_str)
                    .css_classes(["text-term"])
                    .halign(gtk4::Align::Start)
                    .wrap(true)
                    .xalign(0.0)
                    .selectable(true)
                    .build();
                note_card.append(&who);
                note_card.append(&text);
                self.ticket.info_box.append(&note_card);
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn session(status: &str) -> Session {
        Session {
            id: 1,
            ticket_id: 2,
            worktree_path: String::new(),
            branch_name: String::new(),
            status: status.to_string(),
            activity: String::new(),
            harness: None,
        }
    }

    #[test]
    fn default_tab_opens_info_without_live_session_and_terminal_when_running() {
        assert_eq!(default_ticket_tab(false, None), TicketTab::Info);
        assert_eq!(
            default_ticket_tab(false, Some(&session("stopped"))),
            TicketTab::Info
        );
        assert_eq!(
            default_ticket_tab(false, Some(&session("working"))),
            TicketTab::Terminal
        );
        assert_eq!(
            default_ticket_tab(true, Some(&session("working"))),
            TicketTab::Info
        );
    }
}
