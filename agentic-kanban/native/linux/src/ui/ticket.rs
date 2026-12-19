use crate::api::{Session, WorkerModels};
use crate::protocol::project_label;
use crate::terminal::PtyTerminalWidget;
use crate::ticket_view::{
    agent_attachable, agent_line, build_task_rows, header_tag, latest_notes, parse_unified_diff,
    pick_stills, session_is_live, short_time, status_text, DiffLine, DiffLineKind, Still,
    TaskStateTone,
};
use crate::ui::board::DEFAULT_TAXONOMY;
use crate::ui::report_load::Generation;
use crate::ui::widgets::{set_active, underline_tabs, CLOSE_ICON, EXPAND_ICON};
use crate::ui::{
    clear_box, close_ticket_state, select_ticket_state, MainView, SelectedTicket, StudioWindow,
    TicketDiffKey, TicketDiffState, TicketInfoKey, TicketTab, TicketTasksData, TicketTasksKey,
    TopView,
};
use gtk4::prelude::*;
use gtk4::{gdk, glib};
use std::cell::{Cell, RefCell};
use std::collections::HashMap;
use std::rc::Rc;
use std::time::{SystemTime, UNIX_EPOCH};
use tokio::runtime::Handle as TokioHandle;

/// A loaded still, keyed by board, ticket slug and attachment index.
type StillKey = (i64, String, usize);

#[derive(Clone, PartialEq, Eq)]
struct WorkerKey {
    board_id: i64,
    ticket_id: i64,
    session_id: i64,
    harness: Option<String>,
    model: Option<String>,
}

impl WorkerKey {
    fn new(ticket: &SelectedTicket, session: &Session) -> Self {
        Self {
            board_id: ticket.board_id,
            ticket_id: ticket.ticket_id,
            session_id: session.id,
            harness: session.harness.clone(),
            model: session.model.clone(),
        }
    }
}

#[derive(Default)]
struct WorkerRequest {
    key: Option<WorkerKey>,
    pending: bool,
    generation: Generation,
    value: Option<Result<WorkerModels, String>>,
}

pub struct TicketWidgets {
    pub root: gtk4::Box,
    pub content_stack: gtk4::Stack,
    pub meta_label: gtk4::Label,
    pub title_label: gtk4::Label,
    pub expand_btn: gtk4::Button,
    pub tab_agent_btn: gtk4::Button,
    pub tab_terminal_btn: gtk4::Button,
    pub tab_diff_btn: gtk4::Button,
    pub tab_tasks_btn: gtk4::Button,
    pub tab_info_btn: gtk4::Button,
    pub body_stack: gtk4::Stack,
    pub status_title: gtk4::Label,
    pub status_desc: gtk4::Label,
    /// Starts the ticket's session on request; opening a ticket never does.
    pub start_session_btn: gtk4::Button,
    pub agent_line: gtk4::Label,
    worker_request: RefCell<WorkerRequest>,
    /// The worker's agent terminal; typing in it talks to the worker.
    pub terminal: Rc<PtyTerminalWidget>,
    /// A plain shell in the ticket's worktree.
    pub shell: Rc<PtyTerminalWidget>,
    pub diff_box: gtk4::Box,
    pub tasks_box: gtk4::Box,
    pub info_box: gtk4::Box,
    /// Which still the Info tab shows: A (the earlier) or B (the latest).
    show_still_a: Cell<bool>,
    stills: RefCell<HashMap<StillKey, gdk::Texture>>,
    stills_loading: RefCell<Vec<StillKey>>,
    /// The session whose agent the user asked to start with Start Session:
    /// only its agent socket may launch an agent (no `?attach=existing`).
    spawn_agent_for: Cell<Option<i64>>,
}

/// Returns true when a ticket's session already has a live PTY to attach to.
pub fn is_session_attachable(session: Option<&Session>) -> bool {
    session.is_some_and(|s| session_is_live(&s.status))
}

/// Picks the initial tab when opening a ticket without an explicit tab:
/// Info for waiting tickets or tickets without an active session, Agent
/// when a live worker session is already running.
pub(super) fn default_ticket_tab(is_waiting: bool, session: Option<&Session>) -> TicketTab {
    if is_waiting || !is_session_attachable(session) {
        TicketTab::Info
    } else {
        TicketTab::Agent
    }
}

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
    titles.append(&meta_label);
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
    let info_scroll = gtk4::ScrolledWindow::builder()
        .vexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::Never)
        .child(&info_box)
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
        show_still_a: Cell::new(false),
        stills: RefCell::new(HashMap::new()),
        stills_loading: RefCell::new(Vec::new()),
        spawn_agent_for: Cell::new(None),
    }
}

impl TicketWidgets {
    fn disconnect_terminals(&self) {
        self.terminal.disconnect();
        self.shell.disconnect();
    }

    fn show_idle(&self, title: &str, desc: &str, offer_start: bool) {
        self.status_title.set_text(title);
        self.status_desc.set_text(desc);
        self.start_session_btn.set_visible(offer_start);
        self.body_stack.set_visible_child_name("idle");
    }
}

fn section_heading(text: &str) -> gtk4::Label {
    gtk4::Label::builder()
        .label(text)
        .css_classes(["ticket-h2"])
        .halign(gtk4::Align::Start)
        .build()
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

    /// Shows a ticket. This only attaches to a session that is already
    /// running: it never creates or starts a session, and the agent socket
    /// is opened with `?attach=existing` so the server won't launch an agent
    /// either. See REGRESSIONS.md: "Opening a ticket starts its agent".
    pub(super) fn open_ticket(
        self: &Rc<Self>,
        board_id: i64,
        ticket_id: i64,
        force_tab: Option<TicketTab>,
    ) {
        let (changed, sidebar_opened, open_in_board) = {
            let mut st = self.state.borrow_mut();
            let next = SelectedTicket {
                board_id,
                ticket_id,
            };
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
            let was_sidebar_open = st.ticket_sidebar_open;
            let changed = {
                let crate::ui::AppState {
                    main_view,
                    selected_ticket,
                    ticket_sidebar_open,
                    ..
                } = &mut *st;
                select_ticket_state(*main_view, selected_ticket, ticket_sidebar_open, next)
            };
            st.ticket_tab = next_tab;
            if changed {
                st.selected_file_ticket = None;
                st.selected_diff = None;
                st.selected_tasks = None;
            }
            let sidebar_opened = !was_sidebar_open && st.ticket_sidebar_open;
            (changed, sidebar_opened, st.main_view == MainView::Board)
        };

        if changed {
            self.ticket.disconnect_terminals();
            self.ticket.show_still_a.set(false);
            self.ticket.spawn_agent_for.set(None);
        }
        // Opening a ticket from the Board view docks it in the sidebar over
        // the board; from the overview it stays in the full-width Ticket view.
        // Neither path starts a stray worker session.
        if sidebar_opened || !open_in_board {
            self.apply_main_view_layout();
        }
        self.ticket.content_stack.set_visible_child_name("open");

        self.render_tickets_list();
        self.sync_ticket_view(true);
        self.fetch_selected_file_ticket(board_id, ticket_id);
        self.fetch_active_ticket_tab_data();
    }

    /// Starts the selected ticket's session: the Start Session button's
    /// action, the only path in the pane that starts an agent.
    pub(super) fn start_selected_ticket_session(self: &Rc<Self>) {
        let Some(sel) = self.state.borrow().selected_ticket.clone() else {
            return;
        };
        self.ticket.show_idle(
            "STARTING SESSION…",
            "Preparing the ticket's agent terminal.",
            false,
        );
        self.ensure_and_start_ticket_session(sel.board_id, sel.ticket_id);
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

        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move {
                    let sess = match existing_session {
                        Some(s) => s,
                        None => api.ensure_session(ticket_id).await?,
                    };
                    if session_is_live(&sess.status) {
                        Ok(sess)
                    } else {
                        api.start_session(sess.id).await
                    }
                })
                .await;

            let Some(s) = weak.upgrade() else { return };
            let still_selected = s.state.borrow().selected_ticket
                == Some(SelectedTicket {
                    board_id,
                    ticket_id,
                });
            match res {
                Ok(Ok(sess)) => {
                    if still_selected {
                        // The user asked for this agent, so its socket may
                        // launch it.
                        s.ticket.spawn_agent_for.set(Some(sess.id));
                    }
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
                    s.sync_ticket_view(still_selected);
                }
                Ok(Err(err)) if still_selected => {
                    s.ticket.show_idle("SESSION FAILED TO START", &err, true);
                }
                Err(err) if still_selected => {
                    s.ticket
                        .show_idle("SESSION FAILED TO START", &err.to_string(), true);
                }
                _ => {}
            }
        });
    }

    pub(super) fn close_ticket(self: &Rc<Self>) {
        let changed = {
            let mut st = self.state.borrow_mut();
            let changed = {
                let crate::ui::AppState {
                    selected_ticket,
                    ticket_sidebar_open,
                    ..
                } = &mut *st;
                close_ticket_state(selected_ticket, ticket_sidebar_open)
            };
            st.selected_file_ticket = None;
            st.selected_diff = None;
            st.selected_tasks = None;
            changed
        };
        self.ticket.disconnect_terminals();
        self.ticket.content_stack.set_visible_child_name("empty");
        if changed {
            self.apply_main_view_layout();
        }
        self.render_tickets_list();
        if !self.state.borrow().director_folded {
            self.focus_director_visible_terminal();
        }
    }

    pub(super) fn disconnect_ticket_terminals(&self) {
        self.ticket.disconnect_terminals();
    }

    /// Applies a terminal style to the ticket's agent and shell terminals.
    pub(super) fn style_ticket_terminals(&self, style: &crate::term_theme::ResolvedTerminal) {
        self.ticket.terminal.apply_style(style);
        self.ticket.shell.apply_style(style);
    }

    /// Refetches the selected ticket's `.board/` file (lane, notes, stills)
    /// when it lives on `board_id`.
    pub(super) fn refresh_selected_file_ticket(self: &Rc<Self>, board_id: i64) {
        let sel = self.state.borrow().selected_ticket.clone();
        if let Some(sel) = sel.filter(|s| s.board_id == board_id) {
            self.fetch_selected_file_ticket(sel.board_id, sel.ticket_id);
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
                    s.sync_ticket_view(false);
                }
            }
        });
    }

    fn set_ticket_tab_active(&self, tab: TicketTab) {
        let active = match tab {
            TicketTab::Agent => 0,
            TicketTab::Terminal => 1,
            TicketTab::Diff => 2,
            TicketTab::Tasks => 3,
            TicketTab::Info => 4,
        };
        set_active(
            &[
                self.ticket.tab_agent_btn.clone(),
                self.ticket.tab_terminal_btn.clone(),
                self.ticket.tab_diff_btn.clone(),
                self.ticket.tab_tasks_btn.clone(),
                self.ticket.tab_info_btn.clone(),
            ],
            Some(active),
        );
    }

    pub(super) fn sync_ticket_view(&self, focus_terminal: bool) {
        let (tab, ticket, col_name, project_name, lane, session, driver, base_url, selection) = {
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
            let lane = st
                .selected_file_ticket
                .as_ref()
                .map(|ft| ft.lane.clone())
                .unwrap_or_default();
            let session = bs.and_then(|b| {
                b.sessions
                    .iter()
                    .find(|s| s.ticket_id == sel.ticket_id)
                    .cloned()
            });
            let driver = match (bs, session.as_ref()) {
                (Some(b), Some(sess)) => b.session_harness(sess).map(str::to_string),
                (Some(b), None) => b.default_harness.clone(),
                _ => None,
            };
            let base_url = st.api.as_ref().map(|a| a.base_url().to_string());
            (
                st.ticket_tab,
                ticket,
                col_name,
                project_name,
                lane,
                session,
                driver,
                base_url,
                sel,
            )
        };

        let Some(ticket) = ticket else {
            return;
        };
        self.ticket.content_stack.set_visible_child_name("open");
        self.ticket.title_label.set_text(&ticket.title);
        self.ticket
            .meta_label
            .set_text(&header_tag(&project_name, &lane, &col_name));
        self.set_ticket_tab_active(tab);

        let live = session
            .as_ref()
            .filter(|s| session_is_live(&s.status))
            .zip(base_url);

        match tab {
            TicketTab::Agent => match live.filter(|(sess, _)| {
                agent_attachable(
                    &sess.status,
                    &sess.activity,
                    self.ticket.spawn_agent_for.get() == Some(sess.id),
                )
            }) {
                Some((sess, base)) => {
                    let key = WorkerKey::new(&selection, sess);
                    let request = self.ticket.worker_request.borrow();
                    let value = request
                        .value
                        .as_ref()
                        .filter(|_| request.key.as_ref() == Some(&key));
                    let evidence = value.and_then(|result| result.as_ref().ok());
                    let harness = evidence.map(|v| v.harness.as_str()).or(driver.as_deref());
                    let requested = evidence
                        .and_then(|v| v.requested_model.as_deref())
                        .or(sess.model.as_deref())
                        .unwrap_or(if evidence.is_some() {
                            "Harness default"
                        } else {
                            "Unavailable"
                        });
                    let observed = evidence.map_or_else(
                        || {
                            if value.is_some() {
                                "Unavailable".into()
                            } else {
                                "Loading…".into()
                            }
                        },
                        WorkerModels::observed_text,
                    );
                    let line = format!(
                        "{} · Requested: {requested} · Observed: {observed}",
                        agent_line(harness, ""),
                    );
                    let tooltip_line =
                        format!("{line}\n{}", agent_line(harness, &sess.worktree_path));
                    self.ticket.agent_line.set_text(&line);
                    let tooltip = if sess.branch_name.is_empty() {
                        tooltip_line
                    } else {
                        format!("{tooltip_line}\nBranch: {}", sess.branch_name)
                    };
                    self.ticket.agent_line.set_tooltip_text(Some(&tooltip));
                    self.ticket.body_stack.set_visible_child_name("agent");
                    // Joins the running agent only (see open_ticket), unless
                    // the user just pressed Start Session for this session.
                    let ws_path = if self.ticket.spawn_agent_for.get() == Some(sess.id) {
                        format!("/ws/sessions/{}/pty", sess.id)
                    } else {
                        format!("/ws/sessions/{}/pty?attach=existing", sess.id)
                    };
                    self.ticket.terminal.connect(&base, &ws_path);
                    if focus_terminal {
                        self.ticket.terminal.focus_deferred();
                    }
                }
                None => {
                    self.ticket.terminal.disconnect();
                    match session.as_ref() {
                        Some(sess) if sess.status == "starting" => self.ticket.show_idle(
                            "STARTING SESSION…",
                            &format!("Ticket #{} (starting)", ticket.id),
                            false,
                        ),
                        other => {
                            let why = match other {
                                None => "This ticket has no session.".to_string(),
                                Some(sess) if sess.activity == "exited" => {
                                    "Its agent exited.".to_string()
                                }
                                Some(sess) => format!("Its session is {}.", sess.status),
                            };
                            self.ticket.show_idle(
                                "NO AGENT RUNNING",
                                &format!("{why} Opening a ticket never starts an agent."),
                                true,
                            );
                        }
                    }
                }
            },
            TicketTab::Terminal => match live {
                Some((sess, base)) => {
                    self.ticket.body_stack.set_visible_child_name("terminal");
                    let ws_path = format!("/ws/sessions/{}/shell", sess.id);
                    self.ticket.shell.connect(&base, &ws_path);
                    if focus_terminal {
                        self.ticket.shell.focus_deferred();
                    }
                }
                None => {
                    self.ticket.shell.disconnect();
                    let starting = session.as_ref().is_some_and(|s| s.status == "starting");
                    self.ticket.show_idle(
                        "NO SESSION RUNNING",
                        "The shell runs in the ticket's session sandbox, which isn't running.",
                        !starting,
                    );
                }
            },
            TicketTab::Diff => {
                self.render_ticket_diff();
                self.ticket.body_stack.set_visible_child_name("diff");
            }
            TicketTab::Tasks => {
                self.render_ticket_tasks();
                self.ticket.body_stack.set_visible_child_name("tasks");
            }
            TicketTab::Info => {
                self.render_ticket_info();
                self.ticket.body_stack.set_visible_child_name("info");
            }
        }
    }

    /// Builds the dedup key for the Info tab from the current state, or
    /// `None` when no ticket is selected.
    fn ticket_info_key(&self) -> Option<TicketInfoKey> {
        let st = self.state.borrow();
        let sel = st.selected_ticket.as_ref()?;
        let bs = st.board_states.get(&sel.board_id)?;
        let ticket = bs.tickets.iter().find(|t| t.id == sel.ticket_id)?;
        let col_name = bs
            .columns
            .iter()
            .find(|c| c.id == ticket.column_id)
            .map(|c| c.name.clone())
            .unwrap_or_default();
        let ft = st.selected_file_ticket.as_ref();
        let session_status = bs
            .sessions
            .iter()
            .find(|s| s.ticket_id == sel.ticket_id)
            .map(|s| s.status.clone());
        let stills = ft.map(|f| pick_stills(&f.attachments)).unwrap_or_default();
        let show_a = self.ticket.show_still_a.get();
        let shown = if show_a {
            stills.a.clone().or(stills.b.clone())
        } else {
            stills.b.clone().or(stills.a.clone())
        };
        let still_loaded = shown.as_ref().is_some_and(|still| {
            let key: StillKey = (sel.board_id, ticket.slug.clone(), still.index);
            self.ticket.stills.borrow().contains_key(&key)
        });
        let reporter = ft
            .map(|f| f.reporter.trim().to_string())
            .filter(|r| !r.is_empty())
            .unwrap_or_else(|| ticket.reporter.trim().to_string());
        let labels = ft
            .map(|f| f.labels.clone())
            .unwrap_or_else(|| ticket.labels.clone());
        let body_text = ft
            .and_then(|ft| ft.body.as_deref())
            .filter(|b| !b.trim().is_empty())
            .unwrap_or(ticket.body.as_str())
            .trim()
            .to_string();
        let notes = ft
            .map(|f| {
                latest_notes(&f.notes, 3)
                    .into_iter()
                    .map(|n| (n.author.clone(), n.at.clone(), n.text.clone()))
                    .collect()
            })
            .unwrap_or_default();
        Some(TicketInfoKey {
            board_id: sel.board_id,
            ticket_id: sel.ticket_id,
            col_name,
            slug: ticket.slug.clone(),
            session_status,
            open_question: ft.and_then(|f| f.open_question()).map(str::to_string),
            file_loaded: ft.is_some(),
            reporter,
            labels,
            body_text,
            notes,
            stills,
            shown,
            still_loaded,
        })
    }

    /// Renders the Info tab, skipping the rebuild when nothing it shows has
    /// changed so polls don't churn its widgets.
    pub(super) fn render_ticket_info(&self) {
        let Some(info) = self.ticket_info_key() else {
            *self.last_rendered_ticket_info.borrow_mut() = None;
            clear_box(&self.ticket.info_box);
            return;
        };
        if self.last_rendered_ticket_info.borrow().as_ref() == Some(&info) {
            return;
        }
        *self.last_rendered_ticket_info.borrow_mut() = Some(info.clone());
        clear_box(&self.ticket.info_box);

        // Stills: the latest (B) and the one before it (A), or a placeholder.
        match info.shown.as_ref() {
            Some(still) => {
                self.ticket
                    .info_box
                    .append(&self.still_frame(info.board_id, &info.slug, still));
                if let (Some(a), Some(b)) = (info.stills.a.as_ref(), info.stills.b.as_ref()) {
                    self.ticket
                        .info_box
                        .append(&self.still_toggle(a, b, still.index == a.index));
                }
            }
            None => {
                let empty = gtk4::Label::builder()
                    .label("No stills yet")
                    .css_classes(["ticket-still", "ticket-still-empty"])
                    .height_request(220)
                    .build();
                self.ticket.info_box.append(&empty);
            }
        }

        // Status and What changed, side by side.
        let grid = gtk4::Grid::builder()
            .column_spacing(20)
            .row_spacing(6)
            .column_homogeneous(true)
            .margin_top(6)
            .build();
        grid.attach(&section_heading("STATUS"), 0, 0, 1, 1);
        grid.attach(&section_heading("WHAT CHANGED"), 1, 0, 1, 1);
        let status = gtk4::Label::builder()
            .label(status_text(
                info.open_question.as_deref(),
                info.session_status.as_deref(),
                &info.col_name,
            ))
            .css_classes(["text-term"])
            .halign(gtk4::Align::Start)
            .valign(gtk4::Align::Start)
            .wrap(true)
            .xalign(0.0)
            .selectable(true)
            .build();
        grid.attach(&status, 0, 1, 1, 1);

        let changed = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .spacing(8)
            .build();
        if info.notes.is_empty() {
            changed.append(
                &gtk4::Label::builder()
                    .label(if info.file_loaded {
                        "No notes yet"
                    } else {
                        "Loading…"
                    })
                    .css_classes(["text-dim"])
                    .halign(gtk4::Align::Start)
                    .build(),
            );
        }
        for (author, at, text_str) in &info.notes {
            let who = gtk4::Label::builder()
                .label(format!("{author} · {}", short_time(at)))
                .css_classes(["mono-tag"])
                .halign(gtk4::Align::Start)
                .build();
            let text = gtk4::Label::builder()
                .label(text_str.trim())
                .css_classes(["ticket-changed-text"])
                .halign(gtk4::Align::Start)
                .wrap(true)
                .wrap_mode(gtk4::pango::WrapMode::WordChar)
                .xalign(0.0)
                .selectable(true)
                .build();
            changed.append(&who);
            changed.append(&text);
        }
        grid.attach(&changed, 1, 1, 1, 1);
        self.ticket.info_box.append(&grid);

        if !info.body_text.is_empty() {
            let body_hdr = section_heading("DESCRIPTION");
            body_hdr.set_margin_top(10);
            let body_lbl = gtk4::Label::builder()
                .label(&info.body_text)
                .css_classes(["text-term"])
                .halign(gtk4::Align::Start)
                .wrap(true)
                .wrap_mode(gtk4::pango::WrapMode::WordChar)
                .xalign(0.0)
                .selectable(true)
                .build();
            self.ticket.info_box.append(&body_hdr);
            self.ticket.info_box.append(&body_lbl);
        }

        // Reporter and labels editor.
        let meta_hdr = section_heading("REPORTED BY");
        meta_hdr.set_margin_top(10);
        self.ticket.info_box.append(&meta_hdr);
        self.ticket.info_box.append(
            &gtk4::Label::builder()
                .label(if info.reporter.is_empty() {
                    "unknown"
                } else {
                    &info.reporter
                })
                .css_classes(["text-term"])
                .halign(gtk4::Align::Start)
                .xalign(0.0)
                .selectable(true)
                .build(),
        );

        let labels_hdr = section_heading("LABELS");
        labels_hdr.set_margin_top(10);
        self.ticket.info_box.append(&labels_hdr);
        self.ticket.info_box.append(&self.labels_editor(
            info.board_id,
            info.ticket_id,
            &info.slug,
            &info.labels,
            info.file_loaded,
        ));
    }

    fn labels_editor(
        &self,
        board_id: i64,
        ticket_id: i64,
        slug: &str,
        labels: &[String],
        editable: bool,
    ) -> gtk4::Box {
        let section = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .spacing(8)
            .build();
        let chips = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .spacing(6)
            .build();
        if labels.is_empty() {
            chips.append(
                &gtk4::Label::builder()
                    .label("No labels yet")
                    .css_classes(["text-dim"])
                    .halign(gtk4::Align::Start)
                    .build(),
            );
        }
        for label in labels {
            if editable {
                let btn = gtk4::Button::builder()
                    .label(format!("{label} ×"))
                    .css_classes(["board-card-label", "ticket-label-chip"])
                    .tooltip_text(format!("Remove {label}"))
                    .build();
                let weak = self.self_weak.clone();
                let slug = slug.to_string();
                let label = label.clone();
                let next: Vec<String> = labels.iter().filter(|l| **l != label).cloned().collect();
                btn.connect_clicked(move |_| {
                    if let Some(s) = weak.upgrade() {
                        s.save_ticket_labels(board_id, ticket_id, &slug, next.clone());
                    }
                });
                chips.append(&btn);
            } else {
                chips.append(
                    &gtk4::Label::builder()
                        .label(label)
                        .css_classes(["board-card-label", "ticket-label-chip"])
                        .build(),
                );
            }
        }
        section.append(&chips);
        if !editable {
            return section;
        }

        let add_row = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .spacing(6)
            .build();
        let entry = gtk4::Entry::builder()
            .placeholder_text("add label…")
            .width_chars(14)
            .build();
        let add_btn = gtk4::Button::builder()
            .label("Add")
            .css_classes(["studio-btn-quiet"])
            .build();
        let submit = {
            let weak = self.self_weak.clone();
            let slug = slug.to_string();
            let entry = entry.clone();
            let labels = labels.to_vec();
            move || {
                let value = entry.text().trim().to_string();
                if value.is_empty() || labels.iter().any(|l| l.eq_ignore_ascii_case(&value)) {
                    return;
                }
                let mut next = labels.clone();
                next.push(value);
                entry.set_text("");
                if let Some(s) = weak.upgrade() {
                    s.save_ticket_labels(board_id, ticket_id, &slug, next);
                }
            }
        };
        {
            let submit = submit.clone();
            add_btn.connect_clicked(move |_| submit());
        }
        {
            let submit = submit.clone();
            entry.connect_activate(move |_| submit());
        }
        add_row.append(&entry);
        add_row.append(&add_btn);
        section.append(&add_row);

        let suggest_row = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .spacing(6)
            .build();
        for suggestion in DEFAULT_TAXONOMY {
            if labels.iter().any(|l| l.eq_ignore_ascii_case(suggestion)) {
                continue;
            }
            let btn = gtk4::Button::builder()
                .label(format!("+ {suggestion}"))
                .css_classes(["studio-btn-quiet", "ticket-label-suggest"])
                .build();
            let weak = self.self_weak.clone();
            let slug = slug.to_string();
            let mut next = labels.to_vec();
            next.push(suggestion.to_string());
            btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.save_ticket_labels(board_id, ticket_id, &slug, next.clone());
                }
            });
            suggest_row.append(&btn);
        }
        section.append(&suggest_row);
        section
    }

    fn save_ticket_labels(
        self: &Rc<Self>,
        board_id: i64,
        ticket_id: i64,
        slug: &str,
        labels: Vec<String>,
    ) {
        let Some(api) = self.state.borrow().api.clone() else {
            return;
        };
        let slug = slug.to_string();
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.set_file_labels(board_id, &slug, &labels).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            let Ok(Ok(ft)) = res else { return };
            {
                let mut st = s.state.borrow_mut();
                if st.selected_ticket
                    == Some(SelectedTicket {
                        board_id,
                        ticket_id,
                    })
                {
                    st.selected_file_ticket = Some(ft.clone());
                }
                if let Some(bs) = st.board_states.get_mut(&board_id) {
                    if let Some(t) = bs.tickets.iter_mut().find(|t| t.id == ticket_id) {
                        t.labels = ft.labels.clone();
                        t.reporter = ft.reporter.clone();
                    }
                }
            }
            s.sync_dropdowns();
            s.render_tickets_list();
            let selected = s.state.borrow().selected_ticket
                == Some(SelectedTicket {
                    board_id,
                    ticket_id,
                });
            if selected {
                s.render_ticket_info();
            }
        });
    }

    /// The shown still at 16:9, loaded from the attachments route and cached.
    fn still_frame(&self, board_id: i64, slug: &str, still: &Still) -> gtk4::Widget {
        let key: StillKey = (board_id, slug.to_string(), still.index);
        let overlay = gtk4::Overlay::builder()
            .css_classes(["ticket-still"])
            .build();
        let picture = gtk4::Picture::builder()
            .content_fit(gtk4::ContentFit::Cover)
            .can_shrink(true)
            .hexpand(true)
            .vexpand(true)
            .build();
        match self.ticket.stills.borrow().get(&key) {
            Some(tex) => picture.set_paintable(Some(tex)),
            None => self.load_still(key),
        }
        overlay.set_child(Some(&picture));
        let caption = gtk4::Label::builder()
            .label(&still.label)
            .css_classes(["ticket-still-caption"])
            .halign(gtk4::Align::Fill)
            .valign(gtk4::Align::End)
            .xalign(0.0)
            .ellipsize(gtk4::pango::EllipsizeMode::End)
            .build();
        overlay.add_overlay(&caption);
        let frame = gtk4::AspectFrame::builder()
            .ratio(16.0 / 9.0)
            .obey_child(false)
            .xalign(0.0)
            .hexpand(true)
            .child(&overlay)
            .build();
        frame.set_size_request(-1, 220);
        frame.upcast()
    }

    fn load_still(&self, key: StillKey) {
        if self.ticket.stills_loading.borrow().contains(&key) {
            return;
        }
        let Some(api) = self.state.borrow().api.clone() else {
            return;
        };
        let Some(this) = self.self_weak.upgrade() else {
            return;
        };
        self.ticket.stills_loading.borrow_mut().push(key.clone());
        let weak = Rc::downgrade(&this);
        let tokio = self.tokio.clone();
        glib::MainContext::default().spawn_local(async move {
            let (board_id, slug, n) = key.clone();
            let res = tokio
                .spawn(async move { api.attachment_bytes(board_id, &slug, n).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            s.ticket.stills_loading.borrow_mut().retain(|k| k != &key);
            let Ok(Ok(bytes)) = res else { return };
            let Ok(tex) = gdk::Texture::from_bytes(&glib::Bytes::from_owned(bytes)) else {
                return;
            };
            s.ticket.stills.borrow_mut().insert(key, tex);
            if s.state.borrow().ticket_tab == TicketTab::Info {
                s.render_ticket_info();
            }
        });
    }

    /// The A/B buttons under a still.
    fn still_toggle(&self, a: &Still, b: &Still, showing_a: bool) -> gtk4::Box {
        let row = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .spacing(8)
            .build();
        let weak = self.self_weak.clone();
        for (side_a, still) in [(true, a), (false, b)] {
            let mark = if side_a { "A" } else { "B" };
            let btn = gtk4::Button::builder()
                .label(format!("{mark} · {}", still.label))
                .css_classes(["studio-btn-quiet", "still-toggle"])
                .build();
            if side_a == showing_a {
                btn.add_css_class("active");
            }
            let weak = weak.clone();
            btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.ticket.show_still_a.set(side_a);
                    s.render_ticket_info();
                }
            });
            row.append(&btn);
        }
        let hint = gtk4::Label::builder()
            .label("A is the earlier still, B the latest")
            .css_classes(["mono-tag"])
            .hexpand(true)
            .halign(gtk4::Align::End)
            .build();
        row.append(&hint);
        row
    }

    /// Fetches data for whichever data-backed ticket tab (`Diff` or `Tasks`)
    /// is currently active.
    pub(super) fn fetch_active_ticket_tab_data(self: &Rc<Self>) {
        let (sel, tab) = {
            let st = self.state.borrow();
            (st.selected_ticket.clone(), st.ticket_tab)
        };
        let Some(sel) = sel else { return };
        match tab {
            TicketTab::Diff => self.fetch_selected_ticket_diff(sel.board_id, sel.ticket_id),
            TicketTab::Tasks => self.fetch_selected_ticket_tasks(sel.board_id, sel.ticket_id),
            TicketTab::Agent => self.refresh_worker_models(),
            TicketTab::Terminal | TicketTab::Info => {}
        }
    }

    fn selected_worker(&self) -> Option<WorkerKey> {
        let st = self.state.borrow();
        if st.top_view != TopView::Board || st.ticket_tab != TicketTab::Agent {
            return None;
        }
        let sel = st.selected_ticket.as_ref()?;
        let sess = st
            .board_states
            .get(&sel.board_id)?
            .sessions
            .iter()
            .find(|s| s.ticket_id == sel.ticket_id && session_is_live(&s.status))?;
        Some(WorkerKey::new(sel, sess))
    }

    pub(super) fn reset_worker_models(&self) {
        *self.ticket.worker_request.borrow_mut() = WorkerRequest::default();
    }

    pub(super) fn refresh_worker_models(self: &Rc<Self>) {
        let Some(key) = self.selected_worker() else {
            return;
        };
        let (api, connection) = {
            let st = self.state.borrow();
            let Some(api) = st.api.clone() else { return };
            (api, st.connection.clone())
        };
        let generation = {
            let mut request = self.ticket.worker_request.borrow_mut();
            if request.key.as_ref() == Some(&key) && request.pending {
                return;
            }
            if request.key.as_ref() != Some(&key) {
                *request = WorkerRequest {
                    key: Some(key.clone()),
                    ..WorkerRequest::default()
                };
            }
            request.pending = true;
            request.generation.advance()
        };
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        let id = key.session_id;
        glib::MainContext::default().spawn_local(async move {
            let result = tokio
                .spawn(async move { api.worker_models(id).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            // Report requests can outlive a connection (REGRESSIONS.md).
            if !s.state.borrow().connection.matches(&connection) {
                return;
            }
            {
                let mut request = s.ticket.worker_request.borrow_mut();
                if !request.generation.matches(&generation) {
                    return;
                }
                request.pending = false;
                let next = result.unwrap_or_else(|err| Err(err.to_string()));
                if next.is_ok() || request.value.is_none() {
                    request.value = Some(next);
                }
            }
            if s.selected_worker().as_ref() == Some(&key) {
                s.sync_ticket_view(false);
            }
        });
    }

    /// Refreshes the Diff tab when the selected ticket lives on `board_id`
    /// and Diff is active.
    pub(super) fn refresh_selected_ticket_diff(self: &Rc<Self>, board_id: i64) {
        let sel = {
            let st = self.state.borrow();
            if st.ticket_tab != TicketTab::Diff {
                return;
            }
            st.selected_ticket.clone()
        };
        if let Some(sel) = sel.filter(|s| s.board_id == board_id) {
            self.fetch_selected_ticket_diff(sel.board_id, sel.ticket_id);
        }
    }

    /// Refreshes the Tasks tab when the selected ticket lives on `board_id`
    /// and Tasks is active.
    pub(super) fn refresh_selected_ticket_tasks(self: &Rc<Self>, board_id: i64) {
        let sel = {
            let st = self.state.borrow();
            if st.ticket_tab != TicketTab::Tasks {
                return;
            }
            st.selected_ticket.clone()
        };
        if let Some(sel) = sel.filter(|s| s.board_id == board_id) {
            self.fetch_selected_ticket_tasks(sel.board_id, sel.ticket_id);
        }
    }

    fn fetch_selected_ticket_diff(self: &Rc<Self>, board_id: i64, ticket_id: i64) {
        let (api, session_id) = {
            let mut st = self.state.borrow_mut();
            let Some(api) = st.api.clone() else { return };
            let sid = st
                .board_states
                .get(&board_id)
                .and_then(|bs| bs.sessions.iter().find(|s| s.ticket_id == ticket_id))
                .map(|s| s.id);
            if sid.is_none() {
                st.selected_diff = Some(TicketDiffState::NoSession);
            } else if st.selected_diff.is_none() {
                st.selected_diff = Some(TicketDiffState::Loading);
            }
            (api, sid)
        };
        let Some(session_id) = session_id else {
            self.render_ticket_diff();
            return;
        };
        self.render_ticket_diff();

        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.session_diff(session_id).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            let matches = s.state.borrow().selected_ticket
                == Some(SelectedTicket {
                    board_id,
                    ticket_id,
                });
            if !matches {
                return;
            }
            let next = match res {
                Ok(Ok(diff)) => TicketDiffState::Loaded(diff),
                Ok(Err(err)) => TicketDiffState::Error(err),
                Err(err) => TicketDiffState::Error(err.to_string()),
            };
            s.state.borrow_mut().selected_diff = Some(next);
            if s.state.borrow().ticket_tab == TicketTab::Diff {
                s.render_ticket_diff();
            }
        });
    }

    fn fetch_selected_ticket_tasks(self: &Rc<Self>, board_id: i64, ticket_id: i64) {
        let (api, session_id, has_pr) = {
            let mut st = self.state.borrow_mut();
            let Some(api) = st.api.clone() else { return };
            let sess = st
                .board_states
                .get(&board_id)
                .and_then(|bs| bs.sessions.iter().find(|s| s.ticket_id == ticket_id));
            let sid = sess.map(|s| s.id);
            let has_pr = sess.and_then(|s| s.pr_number).is_some_and(|n| n > 0);
            if st.selected_tasks.is_none() {
                st.selected_tasks = Some(TicketTasksData::default());
            }
            (api, sid, has_pr)
        };
        self.render_ticket_tasks();

        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move {
                    let jobs_res = api.list_ticket_jobs(ticket_id).await;
                    let runs_res = match session_id {
                        Some(sid) => api.list_task_runs(sid).await,
                        None => Ok(Vec::new()),
                    };
                    let pr_detail = match (session_id, has_pr) {
                        (Some(sid), true) => api.pr_detail(sid).await.ok().flatten(),
                        _ => None,
                    };
                    (jobs_res, runs_res, pr_detail)
                })
                .await;
            let Some(s) = weak.upgrade() else { return };
            let matches = s.state.borrow().selected_ticket
                == Some(SelectedTicket {
                    board_id,
                    ticket_id,
                });
            if !matches {
                return;
            }
            let next = match res {
                Ok((jobs_res, runs_res, pr_detail)) => {
                    let error = match (&jobs_res, &runs_res) {
                        (Err(e), Err(_)) => Some(e.clone()),
                        _ => None,
                    };
                    TicketTasksData {
                        loaded: true,
                        jobs: jobs_res.unwrap_or_default(),
                        task_runs: runs_res.unwrap_or_default(),
                        pr_detail,
                        error,
                    }
                }
                Err(err) => TicketTasksData {
                    loaded: true,
                    error: Some(err.to_string()),
                    ..TicketTasksData::default()
                },
            };
            s.state.borrow_mut().selected_tasks = Some(next);
            if s.state.borrow().ticket_tab == TicketTab::Tasks {
                s.render_ticket_tasks();
            }
        });
    }

    fn ticket_diff_key(&self) -> Option<TicketDiffKey> {
        let st = self.state.borrow();
        let sel = st.selected_ticket.as_ref()?;
        let state = st.selected_diff.clone().unwrap_or(TicketDiffState::Loading);
        Some(TicketDiffKey {
            board_id: sel.board_id,
            ticket_id: sel.ticket_id,
            state,
        })
    }

    pub(super) fn render_ticket_diff(&self) {
        let Some(key) = self.ticket_diff_key() else {
            *self.last_rendered_ticket_diff.borrow_mut() = None;
            clear_box(&self.ticket.diff_box);
            return;
        };
        if self.last_rendered_ticket_diff.borrow().as_ref() == Some(&key) {
            return;
        }
        *self.last_rendered_ticket_diff.borrow_mut() = Some(key.clone());
        clear_box(&self.ticket.diff_box);

        match &key.state {
            TicketDiffState::Loading => {
                self.ticket
                    .diff_box
                    .append(&empty_tab_card("Loading diff…", ""));
            }
            TicketDiffState::NoSession => {
                self.ticket.diff_box.append(&empty_tab_card(
                    "No diff yet",
                    "This ticket does not have a branch or worktree yet.",
                ));
            }
            TicketDiffState::Error(err) => {
                self.ticket
                    .diff_box
                    .append(&empty_tab_card("Could not load diff", err));
            }
            TicketDiffState::Loaded(diff) => {
                let files = parse_unified_diff(&diff.patch);
                if files.is_empty() {
                    let sub = if diff.base.trim().is_empty() {
                        "No changes on this ticket's branch.".to_string()
                    } else {
                        format!("No changes against {}.", diff.base.trim())
                    };
                    self.ticket
                        .diff_box
                        .append(&empty_tab_card("No diff yet", &sub));
                    return;
                }

                let container = gtk4::Box::builder()
                    .orientation(gtk4::Orientation::Vertical)
                    .css_classes(["diff-container"])
                    .build();

                for (idx, file) in files.iter().enumerate() {
                    let hdr = gtk4::Box::builder()
                        .orientation(gtk4::Orientation::Horizontal)
                        .spacing(10)
                        .css_classes(if idx == 0 {
                            vec!["diff-file-header"]
                        } else {
                            vec!["diff-file-header", "diff-file-header-sep"]
                        })
                        .build();
                    let path_lbl = gtk4::Label::builder()
                        .label(&file.path)
                        .css_classes(["diff-file-path"])
                        .hexpand(true)
                        .halign(gtk4::Align::Start)
                        .ellipsize(gtk4::pango::EllipsizeMode::Middle)
                        .selectable(true)
                        .build();
                    let add_lbl = gtk4::Label::builder()
                        .label(format!("+{}", file.additions))
                        .css_classes(["diff-stat-add"])
                        .build();
                    let del_lbl = gtk4::Label::builder()
                        .label(format!("-{}", file.deletions))
                        .css_classes(["diff-stat-del"])
                        .build();
                    hdr.append(&path_lbl);
                    hdr.append(&add_lbl);
                    hdr.append(&del_lbl);
                    container.append(&hdr);

                    if !file.lines.is_empty() {
                        container.append(&build_diff_file_code(&file.lines));
                    }
                }
                self.ticket.diff_box.append(&container);
            }
        }
    }

    fn ticket_tasks_key(&self) -> Option<TicketTasksKey> {
        let st = self.state.borrow();
        let sel = st.selected_ticket.as_ref()?;
        let data = st.selected_tasks.as_ref();
        let loaded = data.is_some_and(|d| d.loaded);
        let rows = data
            .map(|d| build_task_rows(&d.jobs, &d.task_runs, d.pr_detail.as_ref(), now_unix_secs()))
            .unwrap_or_default();
        let error = data.and_then(|d| d.error.clone());
        Some(TicketTasksKey {
            board_id: sel.board_id,
            ticket_id: sel.ticket_id,
            loaded,
            rows,
            error,
        })
    }

    pub(super) fn render_ticket_tasks(&self) {
        let Some(key) = self.ticket_tasks_key() else {
            *self.last_rendered_ticket_tasks.borrow_mut() = None;
            clear_box(&self.ticket.tasks_box);
            return;
        };
        if self.last_rendered_ticket_tasks.borrow().as_ref() == Some(&key) {
            return;
        }
        *self.last_rendered_ticket_tasks.borrow_mut() = Some(key.clone());
        clear_box(&self.ticket.tasks_box);

        if !key.loaded {
            self.ticket
                .tasks_box
                .append(&empty_tab_card("Loading tasks…", ""));
            return;
        }
        if let Some(err) = key.error.as_deref() {
            self.ticket
                .tasks_box
                .append(&empty_tab_card("Could not load tasks", err));
            return;
        }
        if key.rows.is_empty() {
            self.ticket.tasks_box.append(&empty_tab_card(
                "No tasks or checks yet",
                "Jobs, task runs, and PR checks for this ticket appear here.",
            ));
            return;
        }

        let list = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .spacing(1)
            .css_classes(["tasks-list"])
            .build();
        for row in &key.rows {
            let item = gtk4::Box::builder()
                .orientation(gtk4::Orientation::Horizontal)
                .spacing(12)
                .css_classes(["task-row"])
                .build();
            let title = gtk4::Label::builder()
                .label(&row.title)
                .css_classes(["task-title"])
                .hexpand(true)
                .halign(gtk4::Align::Start)
                .ellipsize(gtk4::pango::EllipsizeMode::End)
                .selectable(true)
                .build();
            let tone_class = match row.tone {
                TaskStateTone::Running => "task-meta-running",
                TaskStateTone::Passed => "task-meta-passed",
                TaskStateTone::Failed => "task-meta-failed",
                TaskStateTone::Queued => "task-meta-queued",
                TaskStateTone::Neutral => "task-meta",
            };
            let meta = gtk4::Label::builder()
                .label(&row.meta)
                .css_classes(["task-meta", tone_class])
                .halign(gtk4::Align::End)
                .selectable(true)
                .build();
            item.append(&title);
            item.append(&meta);
            list.append(&item);
        }
        self.ticket.tasks_box.append(&list);
    }
}

fn now_unix_secs() -> i64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs() as i64)
        .unwrap_or(0)
}

fn empty_tab_card(title: &str, subtitle: &str) -> gtk4::Box {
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

fn build_diff_file_code(lines: &[DiffLine]) -> gtk4::TextView {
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

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn worker_evidence_can_arrive_after_the_model_request() {
        let mut pending: WorkerModels = serde_json::from_str(
            r#"{"harness":"codex","requested_model":"configured","observed_models":[]}"#,
        )
        .expect("parse worker without observations");
        assert_eq!(pending.observed_text(), "Not observed");
        pending.observed_models.push("actual".into());
        assert_eq!(pending.observed_text(), "actual");
        pending.observed_models.push("fallback".into());
        assert_eq!(pending.observed_text(), "actual, fallback (mixed)");
        assert_eq!(pending.requested_model.as_deref(), Some("configured"));
    }

    fn session(status: &str) -> Session {
        Session {
            id: 1,
            ticket_id: 2,
            worktree_path: String::new(),
            branch_name: String::new(),
            status: status.to_string(),
            activity: String::new(),
            harness: None,
            model: None,
            pr_number: None,
        }
    }

    #[test]
    fn default_tab_opens_info_without_live_session_and_agent_when_running() {
        assert_eq!(default_ticket_tab(false, None), TicketTab::Info);
        assert_eq!(
            default_ticket_tab(false, Some(&session("stopped"))),
            TicketTab::Info
        );
        assert_eq!(
            default_ticket_tab(false, Some(&session("working"))),
            TicketTab::Agent
        );
        assert_eq!(
            default_ticket_tab(true, Some(&session("working"))),
            TicketTab::Info
        );
    }
}
