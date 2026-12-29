use super::director::StaffProbe;
use super::image_cache::ImageLookup;
use super::{
    report_time, PendingImageTarget, StudioWindow, TopView, IMAGE_MISSING, INSIGHTS_PREPARING_RETRY,
};
use crate::api::{api_version_banner, run_sse_stream, ApiClient, QueueSummary, SseNotification};
use crate::config::{normalize_server_url, SUGGESTED_LOCAL_URL};
use crate::protocol::{director_boards, pick_director_board};
use gtk4::gdk;
use gtk4::gio;
use gtk4::glib;
use gtk4::prelude::*;
use std::collections::HashMap;
use std::rc::Rc;
use std::time::Instant;
use tokio::sync::mpsc;

impl StudioWindow {
    fn active_server_url(&self) -> Option<String> {
        let st = self.state.borrow();
        st.server_override
            .clone()
            .or_else(|| st.config.server_url.clone())
    }

    /// Best-effort report of a failed native page load. The client's report
    /// gate deduplicates and rate-limits before anything reaches the server.
    fn report_load_failure(self: &Rc<Self>, api: &ApiClient, route: &'static str, reason: &str) {
        let api = api.clone();
        let reason = reason.to_string();
        self.tokio.spawn(async move {
            api.report_page_load_failure(route, &reason).await;
        });
    }

    pub(super) fn show_settings(&self) {
        let current = self
            .active_server_url()
            .unwrap_or_else(|| SUGGESTED_LOCAL_URL.to_string());
        self.settings.server_entry.set_text(&current);
        self.settings.error_label.set_visible(false);
        self.render_director_settings();
        self.settings
            .fit_to_window(self.window.width(), self.window.height());
        self.settings.backdrop.set_visible(true);
        let tab = self.settings.active_tab();
        self.settings.show_tab(tab, true);
    }

    pub(super) fn hide_settings(&self) {
        self.close_brief_editor();
        self.settings.backdrop.set_visible(false);
    }

    pub(super) fn connect_to_server(self: &Rc<Self>, url: String, persist: bool) {
        let normalized = match normalize_server_url(&url) {
            Ok(u) => u,
            Err(e) => {
                self.show_offline(&url, &e);
                return;
            }
        };
        let api = match ApiClient::new(normalized.clone()) {
            Ok(c) => c,
            Err(e) => {
                self.show_offline(&normalized, &e);
                return;
            }
        };

        {
            let mut st = self.state.borrow_mut();
            st.api = Some(api);
            if persist {
                st.server_override = None;
                st.config.server_url = Some(normalized.clone());
                let _ = st.config.save();
            }
            if let Some(handle) = st.sse_abort.take() {
                handle.abort();
            }
            st.sse_board_ids.clear();
            st.progress_by_board.clear();
            st.insights_by_board.clear();
            st.research_by_board.clear();
            st.research_selected = None;
            st.research_reports.clear();
            st.connection.advance();
            st.research_batch.advance();
            st.usage = None;
            st.usage_in_flight = false;
            st.director_in_flight = false;
            st.director_dirty = false;
            st.progress_in_flight = false;
            st.progress_dirty = false;
            st.boards_in_flight.clear();
            st.boards_dirty.clear();
        }
        self.image_cache.borrow_mut().clear();
        self.image_fetch_queue.borrow_mut().clear();
        *self.answers.borrow_mut() = Default::default();
        *self.last_rendered_inbox.borrow_mut() = (Vec::new(), Vec::new(), 0);
        self.board_view.reset();
        *self.last_rendered_overview_filters.borrow_mut() = None;
        self.overview.reset();
        *self.last_rendered_ticket_info.borrow_mut() = None;
        *self.last_rendered_ticket_question.borrow_mut() = None;
        *self.last_rendered_progress_thumbs.borrow_mut() = None;
        *self.last_rendered_progress_pairs.borrow_mut() = None;
        *self.last_rendered_progress_sidebar.borrow_mut() = None;
        self.progress.compare_cache.borrow_mut().clear();
        *self.last_rendered_insights.borrow_mut() = None;
        *self.last_rendered_research_list.borrow_mut() = None;
        *self.last_rendered_research_doc.borrow_mut() = None;
        *self.research_staff_probe_key.borrow_mut() = None;
        self.research_staff_probe_gen
            .set(self.research_staff_probe_gen.get().wrapping_add(1));
        self.research_staff_probe.set(StaffProbe::Unchecked);
        self.render_insights_page();
        self.render_research_page();
        self.api_banner.show(None);
        self.director.terminal.disconnect();
        self.director.shell.disconnect();
        self.reset_staff_tabs();
        self.reset_worker_models();
        self.disconnect_ticket_terminals();
        self.refresh_all();
    }

    fn show_offline(&self, url: &str, reason: &str) {
        self.offline
            .desc_label
            .set_text(&format!("{url}\n{reason}"));
        self.root_stack.set_visible_child_name("offline");
    }

    pub(super) fn open_in_browser(&self) {
        let Some(base) = self.active_server_url() else {
            return;
        };
        let launcher = gtk4::UriLauncher::new(&base);
        launcher.launch(Some(&self.window), gio::Cancellable::NONE, |_| {});
    }

    pub(super) fn refresh_all(self: &Rc<Self>) {
        let Some(api) = self.state.borrow().api.clone() else {
            self.root_stack.set_visible_child_name("setup");
            return;
        };
        let connection = self.state.borrow().connection.clone();
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        let report_api = api.clone();

        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move {
                    api.health().await?;
                    // A failure here leaves the banner as it was rather than
                    // keeping a server that does answer offline.
                    let info = api.server_info().await.ok();
                    let boards = api.list_boards().await?;
                    let mut states = HashMap::new();
                    let mut failures = Vec::new();
                    for b in &boards {
                        match api.board_state(b.id).await {
                            Ok(st) => {
                                states.insert(b.id, st);
                            }
                            Err(err) => failures.push(("/api/boards/{id}/state", err)),
                        }
                    }
                    Ok::<_, String>((info, boards, states, failures))
                })
                .await;

            let Some(s) = weak.upgrade() else { return };
            if !s.state.borrow().connection.matches(&connection) {
                return;
            }
            match res {
                Ok(Ok((info, boards, states, failures))) => {
                    for (route, reason) in failures {
                        s.report_load_failure(&report_api, route, &reason);
                    }
                    if let Some(info) = info {
                        s.api_banner.show(api_version_banner(Some(&info)));
                    }
                    let dirs = director_boards(&boards);
                    let picked = pick_director_board(&dirs);
                    let board_ids: Vec<i64> = boards.iter().map(|b| b.id).collect();
                    {
                        let mut st = s.state.borrow_mut();
                        st.boards = boards;
                        st.board_states = states;
                        st.director_board = picked;
                    }
                    s.root_stack.set_visible_child_name("studio");
                    s.sync_dropdowns();
                    s.render_queue_chip();
                    s.render_tickets_list();
                    s.ensure_sse(board_ids);
                    s.refresh_usage();
                    s.refresh_director_and_inbox();
                    s.refresh_progress();
                    s.refresh_insights();
                    s.refresh_research();
                    s.sync_ticket_view(false);
                }
                Ok(Err(err)) => {
                    let url = s.active_server_url().unwrap_or_default();
                    s.show_offline(&url, &err);
                    s.report_load_failure(&report_api, "/api/boards", &err);
                }
                Err(err) => {
                    let url = s.active_server_url().unwrap_or_default();
                    let reason = err.to_string();
                    s.show_offline(&url, &reason);
                    s.report_load_failure(&report_api, "/api/boards", &reason);
                }
            }
        });
    }

    fn ensure_sse(self: &Rc<Self>, board_ids: Vec<i64>) {
        if board_ids.is_empty() {
            return;
        }
        let base_url = {
            let st = self.state.borrow();
            if st.sse_board_ids == board_ids && st.sse_abort.is_some() {
                return;
            }
            let Some(api) = st.api.as_ref() else { return };
            api.base_url().to_string()
        };

        let (tx, mut rx) = mpsc::unbounded_channel();
        let ids_clone = board_ids.clone();
        let join = self.tokio.spawn(async move {
            run_sse_stream(base_url, ids_clone, tx).await;
        });

        {
            let mut st = self.state.borrow_mut();
            if let Some(old) = st.sse_abort.take() {
                old.abort();
            }
            st.sse_abort = Some(join.abort_handle());
            st.sse_board_ids = board_ids;
        }

        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            while let Some(note) = rx.recv().await {
                let Some(s) = weak.upgrade() else { break };
                match note {
                    SseNotification::Connected => {}
                    SseNotification::Event(ev) => {
                        if ev.board_id > 0 {
                            s.refresh_single_board(ev.board_id);
                        }
                        if ev.event_type == "director_updated" {
                            s.refresh_director_and_inbox();
                        }
                        if ev.event_type == "job_updated" {
                            s.refresh_selected_ticket_tasks(ev.board_id);
                        }
                    }
                    SseNotification::Disconnected => {}
                }
            }
        });
    }

    pub(super) fn refresh_single_board(self: &Rc<Self>, board_id: i64) {
        let (api, connection) = {
            let mut st = self.state.borrow_mut();
            let Some(api) = st.api.clone() else { return };
            if !st.boards_in_flight.insert(board_id) {
                st.boards_dirty.insert(board_id);
                return;
            }
            (api, st.connection.clone())
        };
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        let report_api = api.clone();
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.board_state(board_id).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            let rerun = {
                let mut st = s.state.borrow_mut();
                if !st.connection.matches(&connection) {
                    return;
                }
                st.boards_in_flight.remove(&board_id);
                st.boards_dirty.remove(&board_id)
            };
            match res {
                Ok(Ok(bs)) => {
                    s.state.borrow_mut().board_states.insert(board_id, bs);
                    s.render_queue_chip();
                    s.render_tickets_list();
                    s.sync_ticket_view(false);
                    s.refresh_selected_file_ticket(board_id);
                    s.refresh_selected_usage(board_id);
                    s.refresh_selected_ticket_diff(board_id);
                    s.refresh_selected_ticket_tasks(board_id);
                }
                Ok(Err(err)) => {
                    s.report_load_failure(&report_api, "/api/boards/{id}/state", &err);
                }
                Err(err) => {
                    s.report_load_failure(&report_api, "/api/boards/{id}/state", &err.to_string());
                }
            }
            if rerun {
                s.refresh_single_board(board_id);
            }
        });
    }

    // Usage is global: poll even with no director board, and don't wait for
    // per-board queue/inbox requests. Allow one request per connection.
    pub(super) fn refresh_usage(self: &Rc<Self>) {
        let (api, connection) = {
            let mut st = self.state.borrow_mut();
            let Some(api) = st.api.clone() else { return };
            if st.usage_in_flight {
                return;
            }
            st.usage_in_flight = true;
            (api, st.connection.clone())
        };
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        let report_api = api.clone();
        glib::MainContext::default().spawn_local(async move {
            let result = tokio.spawn(async move { api.usage().await }).await;
            let Some(s) = weak.upgrade() else { return };
            let mut failure = None;
            {
                let mut st = s.state.borrow_mut();
                if !st.connection.matches(&connection) {
                    return;
                }
                st.usage_in_flight = false;
                match result {
                    Ok(Ok(usage)) => st.usage = Some(usage),
                    Ok(Err(err)) => failure = Some(err),
                    Err(err) => failure = Some(err.to_string()),
                }
            }
            if let Some(reason) = failure {
                s.report_load_failure(&report_api, "/api/usage", &reason);
                return;
            }
            s.render_queue_chip();
        });
    }

    pub(super) fn refresh_director_and_inbox(self: &Rc<Self>) {
        let (api, connection, dir_id, primary_queue_id, queue_board_ids) = {
            let mut st = self.state.borrow_mut();
            let Some(api) = st.api.clone() else { return };
            let Some(dir_id) = st.director_board.as_ref().map(|d| d.id) else {
                return;
            };
            if st.director_in_flight {
                st.director_dirty = true;
                return;
            }
            st.director_in_flight = true;
            let primary_qid = st.selected_project_filter.unwrap_or(dir_id);
            let qids = Self::queue_board_ids(&st);
            (api, st.connection.clone(), dir_id, primary_qid, qids)
        };
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        let report_api = api.clone();

        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move {
                    let mut failures = Vec::new();
                    let status = api.director_status(dir_id).await;
                    if let Err(err) = &status {
                        failures.push(("/api/boards/{id}/director", err.clone()));
                    }
                    let pause_res = api.pause_state().await;
                    if let Err(err) = &pause_res {
                        failures.push(("/api/pause", err.clone()));
                    }
                    let inbox = api.inbox().await;
                    if let Err(err) = &inbox {
                        failures.push(("/api/inbox", err.clone()));
                    }
                    let mut queues = Vec::new();
                    for bid in queue_board_ids {
                        match api.board_queue(bid).await {
                            Ok(q) => queues.push(q),
                            Err(err) => failures.push(("/api/boards/{id}/queue", err)),
                        }
                    }
                    (status, pause_res, inbox, queues, failures)
                })
                .await;
            let Some(s) = weak.upgrade() else { return };
            let rerun = {
                let mut st = s.state.borrow_mut();
                if !st.connection.matches(&connection) {
                    return;
                }
                st.director_in_flight = false;
                let dirty = st.director_dirty;
                st.director_dirty = false;
                dirty
            };
            match res {
                Ok((status_res, pause_res, inbox, queues, failures)) => {
                    for (route, reason) in failures {
                        s.report_load_failure(&report_api, route, &reason);
                    }
                    {
                        let mut st = s.state.borrow_mut();
                        if let Ok(status) = status_res {
                            st.director_status = Some(status);
                        }
                        if let Ok(pause) = pause_res {
                            st.global_paused = Some(pause.paused);
                        }
                        // A failed poll keeps the questions already shown.
                        if let Ok(inbox) = inbox {
                            st.inbox = inbox;
                        }
                        st.queue_summary = if queues.is_empty() {
                            None
                        } else {
                            Some(QueueSummary::aggregate(
                                primary_queue_id,
                                &queues,
                                st.director_status.as_ref(),
                            ))
                        };
                    }
                    s.render_queue_chip();
                    s.render_director();
                    s.render_tickets_list();
                    s.render_ticket_question();
                }
                Err(err) => {
                    s.report_load_failure(
                        &report_api,
                        "/api/boards/{id}/director",
                        &err.to_string(),
                    );
                }
            }
            if rerun {
                s.refresh_director_and_inbox();
            }
        });
    }

    pub(super) fn refresh_progress(self: &Rc<Self>) {
        let (api, connection, board_ids) = {
            let mut st = self.state.borrow_mut();
            let Some(api) = st.api.clone() else { return };
            let projects = st.project_boards();
            let ids: Vec<i64> = projects.iter().map(|b| b.id).collect();
            if ids.is_empty() {
                st.progress_by_board.clear();
                return;
            }
            if st.progress_in_flight {
                st.progress_dirty = true;
                return;
            }
            st.progress_in_flight = true;
            (api, st.connection.clone(), ids)
        };
        let valid_ids = board_ids.clone();
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        let report_api = api.clone();
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move {
                    let mut progress = HashMap::new();
                    let mut failures = Vec::new();
                    for bid in board_ids {
                        match api.board_progress(bid).await {
                            Ok(stills) => {
                                progress.insert(bid, stills);
                            }
                            Err(err) => failures.push(("/api/boards/{id}/progress", err)),
                        }
                    }
                    (progress, failures)
                })
                .await;
            let Some(s) = weak.upgrade() else { return };
            let rerun = {
                let mut st = s.state.borrow_mut();
                if !st.connection.matches(&connection) {
                    return;
                }
                st.progress_in_flight = false;
                let dirty = st.progress_dirty;
                st.progress_dirty = false;
                dirty
            };
            if let Ok((progress, failures)) = res {
                for (route, reason) in failures {
                    s.report_load_failure(&report_api, route, &reason);
                }
                {
                    let mut st = s.state.borrow_mut();
                    st.progress_by_board
                        .retain(|bid, _| valid_ids.contains(bid));
                    for (bid, stills) in progress {
                        st.progress_by_board.insert(bid, stills);
                    }
                }
                s.render_progress_page();
            }
            if rerun {
                s.refresh_progress();
            }
        });
    }

    pub(super) fn refresh_insights(self: &Rc<Self>) {
        let (api, board_ids, key, hours, request) = {
            let mut st = self.state.borrow_mut();
            let Some(api) = st.api.clone() else { return };
            let scope = st.selected_project_filter;
            let board_ids: Vec<i64> = match scope {
                Some(id) => vec![id],
                None => st.project_boards().into_iter().map(|b| b.id).collect(),
            };
            let hours = st.insights_hours;
            let key = (scope.unwrap_or(0), hours);
            let request = st
                .insights_by_board
                .entry(key)
                .or_default()
                .request
                .advance();
            (api, board_ids, key, hours, request)
        };
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        let report_api = api.clone();
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.insights(&board_ids, hours).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            let result = res.unwrap_or_else(|e| Err(e.to_string()));
            let preparing = matches!(result, Ok(None));
            let failure = result.as_ref().err().cloned();
            let accepted = s
                .state
                .borrow_mut()
                .insights_by_board
                .get_mut(&key)
                .is_some_and(|load| match result.transpose() {
                    Some(result) => load.finish(&request, result, report_time),
                    None => load.wait(&request),
                });
            if accepted {
                if let Some(reason) = failure {
                    s.report_load_failure(&report_api, "/api/insights", &reason);
                }
                s.render_insights_page();
            }
            if !(accepted && preparing) {
                return;
            }
            drop(s);
            glib::timeout_future(INSIGHTS_PREPARING_RETRY).await;
            let Some(s) = weak.upgrade() else { return };
            // Another request, scope, window or tab has taken over otherwise.
            let current = {
                let st = s.state.borrow();
                st.top_view == TopView::Insights
                    && key == (st.selected_project_filter.unwrap_or(0), st.insights_hours)
                    && st
                        .insights_by_board
                        .get(&key)
                        .is_some_and(|load| load.request.matches(&request))
            };
            if current {
                s.refresh_insights();
            }
        });
    }

    pub(super) fn refresh_research(self: &Rc<Self>) {
        let (api, board_ids, batch) = {
            let mut st = self.state.borrow_mut();
            let Some(api) = st.api.clone() else { return };
            let ids: Vec<_> = st.project_boards().iter().map(|b| b.id).collect();
            let batch = st.research_batch.advance();
            for &id in &ids {
                st.research_by_board.entry(id).or_default().request = batch.clone();
            }
            (api, ids, batch)
        };
        if board_ids.is_empty() {
            self.render_research_page();
            return;
        }
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        let report_api = api.clone();
        glib::MainContext::default().spawn_local(async move {
            let mut lists = Vec::new();
            let mut failures = Vec::new();
            for bid in board_ids {
                let api = api.clone();
                let result = tokio
                    .spawn(async move { api.list_research(bid).await })
                    .await
                    .unwrap_or_else(|e| Err(e.to_string()));
                if let Err(err) = &result {
                    failures.push(("/api/boards/{id}/research", err.clone()));
                }
                let Some(s) = weak.upgrade() else { return };
                if !s.state.borrow().research_batch.matches(&batch) {
                    return;
                }
                lists.push((bid, result, report_time()));
            }
            let Some(s) = weak.upgrade() else { return };
            {
                let mut st = s.state.borrow_mut();
                let valid_boards: std::collections::HashSet<i64> =
                    st.project_boards().iter().map(|b| b.id).collect();
                st.research_by_board
                    .retain(|bid, _| valid_boards.contains(bid));
                st.research_reports
                    .retain(|(rbid, _), _| valid_boards.contains(rbid));
                for (bid, result, time) in lists {
                    if let Ok(ref items) = result {
                        let live_slugs: std::collections::HashSet<&str> =
                            items.iter().map(|r| r.slug.as_str()).collect();
                        st.research_reports.retain(|(rbid, slug), _| {
                            *rbid != bid || live_slugs.contains(slug.as_str())
                        });
                    }
                    if let Some(load) = st.research_by_board.get_mut(&bid) {
                        load.finish(&batch, result, || time);
                    }
                }
            }
            for (route, reason) in failures {
                s.report_load_failure(&report_api, route, &reason);
            }
            s.render_research_page();
            let active = s.state.borrow().research_selected.clone();
            if let Some((bid, slug)) = active {
                s.refresh_research_report(bid, slug);
            }
        });
    }

    pub(super) fn select_research_report(self: &Rc<Self>, key: (i64, String)) {
        self.state.borrow_mut().research_selected = Some(key.clone());
        self.render_research_page();
        self.refresh_research_report(key.0, key.1);
    }

    pub(super) fn refresh_research_report(self: &Rc<Self>, board_id: i64, slug: String) {
        let (api, connection) = {
            let st = self.state.borrow();
            let Some(api) = st.api.clone() else { return };
            (api, st.connection.clone())
        };
        let key = (board_id, slug.clone());
        let request = self
            .state
            .borrow_mut()
            .research_reports
            .entry(key.clone())
            .or_default()
            .request
            .advance();
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        let report_api = api.clone();
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.research_report(board_id, &slug).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            if !s.state.borrow().connection.matches(&connection) {
                return;
            }
            let result = res.unwrap_or_else(|e| Err(e.to_string()));
            let failure = result.as_ref().err().cloned();
            let active = {
                let mut st = s.state.borrow_mut();
                st.research_reports
                    .get_mut(&key)
                    .is_some_and(|load| load.finish(&request, result, report_time))
                    && st.research_selected.as_ref() == Some(&key)
            };
            if active {
                if let Some(reason) = failure {
                    s.report_load_failure(&report_api, "/api/boards/{id}/research/{slug}", &reason);
                }
                s.render_research_page();
            }
        });
    }

    /// Releases a picture's texture and cancels any queued unstarted fetch for it.
    pub(super) fn unload_image_from_picture(&self, picture: &gtk4::Picture) {
        let old_path = picture.widget_name();
        if !old_path.is_empty() {
            picture.set_widget_name("");
            self.image_fetch_queue
                .borrow_mut()
                .cancel_waiter(old_path.as_str(), |w| {
                    w.picture.upgrade().as_ref() == Some(picture)
                });
        }
        if picture.paintable().is_some() {
            picture.set_paintable(Option::<&gdk::Paintable>::None);
        }
    }

    /// Loads an image from a server-relative path into `picture`, using an
    /// in-memory cache (including failed-fetch cooldown), deduplicating
    /// in-flight requests and `GWeakRef` registrations, enforcing a bounded
    /// concurrency limit, and ignoring stale async completions.
    pub(super) fn load_image_into_picture(
        self: &Rc<Self>,
        path: &str,
        picture: &gtk4::Picture,
        empty_label: Option<&gtk4::Label>,
    ) {
        // Fast path: picture is already displaying this exact path.
        if picture.widget_name() == path && picture.paintable().is_some() {
            if let Some(lbl) = empty_label {
                if lbl.is_visible() {
                    lbl.set_visible(false);
                }
            }
            return;
        }
        let prev_path = picture.widget_name();
        if prev_path != path {
            if !prev_path.is_empty() {
                self.image_fetch_queue
                    .borrow_mut()
                    .cancel_waiter(prev_path.as_str(), |w| {
                        w.picture.upgrade().as_ref() == Some(picture)
                    });
            }
            picture.set_widget_name(path);
        }

        if let Some(entry) = self.image_cache.borrow_mut().get(path, Instant::now()) {
            match entry {
                ImageLookup::Loaded(tex) => {
                    picture.set_paintable(Some(&tex));
                    if let Some(lbl) = empty_label {
                        if lbl.is_visible() {
                            lbl.set_visible(false);
                        }
                    }
                    return;
                }
                ImageLookup::Failed { message } => {
                    if picture.paintable().is_some() {
                        picture.set_paintable(Option::<&gdk::Paintable>::None);
                    }
                    if let Some(lbl) = empty_label {
                        if lbl.text() != message {
                            lbl.set_text(message);
                        }
                        if !lbl.is_visible() {
                            lbl.set_visible(true);
                        }
                    }
                    return;
                }
            }
        }

        if picture.paintable().is_some() {
            picture.set_paintable(Option::<&gdk::Paintable>::None);
        }
        if let Some(lbl) = empty_label {
            if lbl.text() != "Loading…" {
                lbl.set_text("Loading…");
            }
            if !lbl.is_visible() {
                lbl.set_visible(true);
            }
        }

        if self.state.borrow().api.is_none() {
            return;
        }

        // Deduplicate concurrent fetches for the same path and avoid stacking
        // duplicate GWeakRefs on the same Picture / Label widgets.
        let outcome = self.image_fetch_queue.borrow_mut().enqueue(
            path.to_string(),
            PendingImageTarget {
                picture: picture.downgrade(),
                empty_label: empty_label.map(|l| l.downgrade()),
            },
            |w| w.picture.upgrade().is_some(),
            |w| w.picture.upgrade().as_ref() == Some(picture),
        );
        if outcome == super::image_cache::EnqueueOutcome::Queued {
            self.pump_image_queue();
        }
    }

    /// Starts queued image fetches up to `IMAGE_MAX_CONCURRENT_FETCHES`,
    /// skipping any entry whose waiters are dead or no longer ask for that path.
    fn pump_image_queue(self: &Rc<Self>) {
        let (api, connection) = {
            let st = self.state.borrow();
            let Some(api) = st.api.clone() else { return };
            (api, st.connection.clone())
        };

        loop {
            let next = self
                .image_fetch_queue
                .borrow_mut()
                .pop_next_runnable(|path, waiters| {
                    waiters.retain(|w| {
                        w.picture
                            .upgrade()
                            .is_some_and(|pic| pic.widget_name() == path)
                    });
                });
            let Some(req_path) = next else { break };

            let api = api.clone();
            let connection = connection.clone();
            let tokio = self.tokio.clone();
            let weak_self = Rc::downgrade(self);
            glib::MainContext::default().spawn_local(async move {
                let fetch_path = req_path.clone();
                let res = tokio
                    .spawn(async move { api.fetch_bytes(&fetch_path).await })
                    .await;
                let Some(s) = weak_self.upgrade() else { return };
                // Ignore stale completions from an earlier server connection so they
                // cannot populate the new cache or drain the new server's waiters.
                if !s.state.borrow().connection.matches(&connection) {
                    return;
                }
                let waiters = s.image_fetch_queue.borrow_mut().finish(&req_path);

                let now = Instant::now();
                let entry = match res {
                    Ok(Ok(bytes)) => {
                        let gbytes = glib::Bytes::from_owned(bytes);
                        match gdk::Texture::from_bytes(&gbytes) {
                            Ok(tex) => ImageLookup::Loaded(tex),
                            Err(_) => ImageLookup::Failed {
                                message: "Unable to decode image",
                            },
                        }
                    }
                    Ok(Err(e)) if e.starts_with("HTTP 404") => ImageLookup::Failed {
                        message: IMAGE_MISSING,
                    },
                    _ => ImageLookup::Failed {
                        message: "Image unavailable",
                    },
                };
                let missing = matches!(
                    entry,
                    ImageLookup::Failed {
                        message: IMAGE_MISSING,
                    }
                );

                match &entry {
                    ImageLookup::Loaded(tex) => {
                        s.image_cache
                            .borrow_mut()
                            .insert_texture(req_path.clone(), tex.clone());
                    }
                    ImageLookup::Failed { message } => {
                        s.image_cache
                            .borrow_mut()
                            .insert_failed(req_path.clone(), message, now);
                    }
                }

                for target in waiters {
                    let Some(pic) = target.picture.upgrade() else {
                        continue;
                    };
                    if pic.widget_name() != req_path {
                        continue;
                    }
                    let lbl = target.empty_label.and_then(|w| w.upgrade());
                    match &entry {
                        ImageLookup::Loaded(tex) => {
                            pic.set_paintable(Some(tex));
                            if let Some(lbl) = lbl {
                                lbl.set_visible(false);
                            }
                        }
                        ImageLookup::Failed { message } => {
                            if pic.paintable().is_some() {
                                pic.set_paintable(Option::<&gdk::Paintable>::None);
                            }
                            if let Some(lbl) = lbl {
                                lbl.set_text(message);
                                lbl.set_visible(true);
                            }
                        }
                    }
                }
                s.pump_image_queue();
                // A progress still whose file is gone drops out of the timeline
                // rather than showing a broken tile.
                // See REGRESSIONS.md: "Worktree locking, removal, and attachments".
                if missing {
                    s.render_progress_page();
                }
            });
        }
    }
}
