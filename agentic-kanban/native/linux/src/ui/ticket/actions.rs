use crate::ticket_view::session_is_live;
use crate::ui::{
    close_ticket_state, select_ticket_state, MainView, SelectedTicket, StudioWindow,
    TicketDiffState, TicketTab, TicketTasksData, TopView,
};
use gtk4::{gdk, glib};
use std::rc::Rc;

use super::default_ticket_tab;
use super::model::{StillKey, WorkerKey, WorkerRequest};

impl StudioWindow {
    pub(crate) fn open_ticket_by_slug(self: &Rc<Self>, board_id: i64, slug: &str, tab: TicketTab) {
        let found = self
            .state
            .borrow()
            .board_states
            .get(&board_id)
            .and_then(|bs| bs.tickets.iter().find(|t| t.slug == slug))
            .map(|t| t.id);
        if let Some(ticket_id) = found {
            self.open_ticket(board_id, ticket_id, Some(tab));
        }
    }

    /// Shows a ticket. This only attaches to a session that is already
    /// running: it never creates or starts a session, and the agent socket
    /// is opened with `?attach=existing` so the server won't launch an agent
    /// either. See REGRESSIONS.md: "Opening a ticket starts its agent".
    pub(crate) fn open_ticket(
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
                .is_some_and(|t| {
                    st.inbox
                        .iter()
                        .any(|q| q.board_id == board_id && q.slug == t.slug)
                });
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
                st.selected_usage = None;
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
        self.render_ticket_question();
        self.fetch_selected_file_ticket(board_id, ticket_id);
        self.fetch_active_ticket_tab_data();
    }

    /// Starts the selected ticket's session: the Start Session button's
    /// action, the only path in the pane that starts an agent.
    pub(crate) fn start_selected_ticket_session(self: &Rc<Self>) {
        let Some(sel) = self.state.borrow().selected_ticket.clone() else {
            return;
        };
        self.state.borrow_mut().ticket_tab = TicketTab::Agent;
        self.set_ticket_tab_active(TicketTab::Agent);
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

    pub(crate) fn close_ticket(self: &Rc<Self>) {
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
            st.selected_usage = None;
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

    pub(crate) fn disconnect_ticket_terminals(&self) {
        self.ticket.disconnect_terminals();
    }

    /// Applies a terminal style to the ticket's agent and shell terminals.
    pub(crate) fn style_ticket_terminals(&self, style: &crate::term_theme::ResolvedTerminal) {
        self.ticket.terminal.apply_style(style);
        self.ticket.shell.apply_style(style);
    }

    /// Refetches the selected ticket's `.board/` file (lane, notes, stills)
    /// when it lives on `board_id`.
    pub(crate) fn refresh_selected_file_ticket(self: &Rc<Self>, board_id: i64) {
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

    pub(super) fn save_ticket_labels(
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

    pub(super) fn load_still(&self, key: StillKey) {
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

    /// Fetches data for whichever data-backed ticket tab (`Diff` or `Tasks`)
    /// is currently active.
    pub(crate) fn fetch_active_ticket_tab_data(self: &Rc<Self>) {
        let (sel, tab) = {
            let st = self.state.borrow();
            (st.selected_ticket.clone(), st.ticket_tab)
        };
        let Some(sel) = sel else { return };
        match tab {
            TicketTab::Diff => self.fetch_selected_ticket_diff(sel.board_id, sel.ticket_id),
            TicketTab::Tasks => self.fetch_selected_ticket_tasks(sel.board_id, sel.ticket_id),
            TicketTab::Agent => self.refresh_worker_models(),
            TicketTab::Info => self.fetch_selected_usage(sel),
            TicketTab::Terminal => {}
        }
    }

    /// Refetches the selected ticket's tokens when it lives on `board_id` and
    /// they are on show.
    pub(crate) fn refresh_selected_usage(self: &Rc<Self>, board_id: i64) {
        let sel = {
            let st = self.state.borrow();
            if st.ticket_tab != TicketTab::Info {
                return;
            }
            st.selected_ticket.clone()
        };
        if let Some(sel) = sel.filter(|s| s.board_id == board_id) {
            self.fetch_selected_usage(sel);
        }
    }

    fn fetch_selected_usage(self: &Rc<Self>, sel: SelectedTicket) {
        let (api, connection) = {
            let st = self.state.borrow();
            let Some(api) = st.api.clone() else { return };
            (api, st.connection.clone())
        };
        let ticket_id = sel.ticket_id;
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.ticket_usage(ticket_id).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            // An older server has no such endpoint: the section stays away.
            let Ok(Ok(usage)) = res else { return };
            {
                let mut st = s.state.borrow_mut();
                if !st.connection.matches(&connection) || st.selected_ticket != Some(sel) {
                    return;
                }
                st.selected_usage = Some(usage);
            }
            s.sync_ticket_view(false);
        });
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

    pub(crate) fn reset_worker_models(&self) {
        *self.ticket.worker_request.borrow_mut() = WorkerRequest::default();
    }

    pub(crate) fn refresh_worker_models(self: &Rc<Self>) {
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
            // Report requests can outlive a connection.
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
    pub(crate) fn refresh_selected_ticket_diff(self: &Rc<Self>, board_id: i64) {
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
    pub(crate) fn refresh_selected_ticket_tasks(self: &Rc<Self>, board_id: i64) {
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
}
