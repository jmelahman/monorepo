use super::model::{StaffPane, StaffProbe};
use crate::api::InboxItem;
use crate::api::StaffScreen;
use crate::ui::{DirectorTab, StudioWindow, TicketTab};
use gtk4::glib;
use gtk4::prelude::*;
use std::rc::Rc;
use std::time::Instant;

impl StudioWindow {
    pub(crate) fn start_director(self: &Rc<Self>) {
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

    pub(crate) fn stop_director(self: &Rc<Self>) {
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
                .spawn(async move { api.stop_director(dir_id).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            s.director_busy.set(false);
            if let Ok(Ok(status)) = res {
                s.state.borrow_mut().director_status = Some(status);
            }
            s.render_director();
        });
    }

    pub(crate) fn switch_director_agent(self: &Rc<Self>, agent: &'static str) {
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

    pub(super) fn set_staff_placeholder(&self, pane: &StaffPane) {
        let name = pane.name.to_ascii_uppercase();
        let (title, desc) = match pane.probe.get() {
            StaffProbe::Checking => (
                format!("{name} · CHECKING…"),
                "Checking whether the staff agent is running.".to_string(),
            ),
            StaffProbe::Running => (
                format!("{name} · NOT RUNNING"),
                "The staff agent isn't running. Start the director to attach here.".to_string(),
            ),
            StaffProbe::NotFound => (
                format!("{name} · NOT FOUND"),
                "The board no longer configures this staff agent.".to_string(),
            ),
            StaffProbe::Unavailable => (
                format!("{name} · UNAVAILABLE"),
                "Couldn't check whether the staff agent is running. Reopen this tab to try again."
                    .to_string(),
            ),
            StaffProbe::Unchecked | StaffProbe::NotRunning => (
                format!("{name} · NOT RUNNING"),
                "The staff agent isn't running. Start the director to attach here.".to_string(),
            ),
        };
        pane.placeholder_title.set_text(&title);
        pane.placeholder_desc.set_text(&desc);
    }

    pub(super) fn handle_staff_terminal_closed(self: &Rc<Self>, board_id: i64, name: String) {
        let (same_board, selected) = {
            let st = self.state.borrow();
            (
                st.staff_board().map(|b| b.id) == Some(board_id),
                matches!(&st.director_tab, DirectorTab::Staff(selected) if selected == &name),
            )
        };
        if !same_board || !selected {
            return;
        }
        let pane = self
            .director
            .staff_tabs
            .borrow()
            .iter()
            .find(|pane| pane.name == name)
            .cloned();
        let Some(pane) = pane else { return };
        pane.probe.set(StaffProbe::Unchecked);
        pane.terminal.disconnect();
        pane.stack.set_visible_child_name("placeholder");
        pane.input_row.set_visible(false);
        self.render_director();
    }

    pub(super) fn probe_staff(self: &Rc<Self>, board_id: i64, name: String) {
        let Some(api) = self.state.borrow().api.clone() else {
            return;
        };
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        let lookup_name = name.clone();
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.staff_screen(board_id, &name, 1).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            if s.state.borrow().staff_board().map(|b| b.id) != Some(board_id) {
                return;
            }
            let probe = match res {
                Ok(Ok(StaffScreen::Running(_))) => StaffProbe::Running,
                Ok(Ok(StaffScreen::NotRunning)) => StaffProbe::NotRunning,
                Ok(Ok(StaffScreen::NotFound)) => StaffProbe::NotFound,
                Ok(Err(_)) | Err(_) => StaffProbe::Unavailable,
            };
            let pane = s
                .director
                .staff_tabs
                .borrow()
                .iter()
                .find(|pane| pane.name == lookup_name)
                .cloned();
            if let Some(pane) = pane {
                pane.probe.set(probe);
                if probe != StaffProbe::Running {
                    pane.terminal.disconnect();
                    pane.stack.set_visible_child_name("placeholder");
                    pane.input_row.set_visible(false);
                }
            }
            s.render_director();
        });
    }

    pub(super) fn send_staff_message(self: &Rc<Self>, board_id: i64, name: String, text: String) {
        let Some(api) = self.state.borrow().api.clone() else {
            return;
        };
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        let lookup_name = name.clone();
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.send_staff(board_id, &name, &text).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            if !matches!(res, Ok(Ok(()))) {
                if s.state.borrow().staff_board().map(|b| b.id) != Some(board_id) {
                    return;
                }
                let pane = s
                    .director
                    .staff_tabs
                    .borrow()
                    .iter()
                    .find(|pane| pane.name == lookup_name)
                    .cloned();
                if let Some(pane) = pane {
                    pane.probe.set(StaffProbe::Unchecked);
                    pane.terminal.disconnect();
                }
                s.render_director();
            }
        });
    }

    /// Sends an answer once: a second click while it is out does nothing.
    pub(in crate::ui) fn answer_inbox_question(self: &Rc<Self>, item: InboxItem, answer: String) {
        let Some(api) = self.state.borrow().api.clone() else {
            return;
        };
        if !self.answers.borrow_mut().begin(&item) {
            return;
        }
        self.render_director();
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let (board_id, slug, text) = (item.board_id, item.slug.clone(), answer.clone());
            let res = tokio
                .spawn(async move { api.answer_question(board_id, &slug, &text).await })
                .await
                .unwrap_or_else(|e| Err(e.to_string()));
            let Some(s) = weak.upgrade() else { return };
            s.answers
                .borrow_mut()
                .finish(item, answer, res, Instant::now());
            s.render_director();
            // A failure refreshes too: the question may be answered already.
            s.refresh_director_and_inbox();
            s.refresh_single_board(board_id);
        });
    }

    /// Closes a question without answering it, once.
    pub(in crate::ui) fn dismiss_inbox_question(self: &Rc<Self>, item: InboxItem) {
        let Some(api) = self.state.borrow().api.clone() else {
            return;
        };
        if !self.answers.borrow_mut().begin(&item) {
            return;
        }
        self.render_director();
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let (board_id, slug) = (item.board_id, item.slug.clone());
            let res = tokio
                .spawn(async move { api.dismiss_question(board_id, &slug).await })
                .await
                .unwrap_or_else(|e| Err(e.to_string()));
            let Some(s) = weak.upgrade() else { return };
            s.answers.borrow_mut().finish_dismiss(&item, res);
            s.render_director();
            // A failure refreshes too: the question may be closed already.
            s.refresh_director_and_inbox();
            s.refresh_single_board(board_id);
        });
    }

    /// Puts the confirmation away where it is, on the answered ticket.
    pub(in crate::ui) fn dismiss_answer(self: &Rc<Self>) {
        if self.answers.borrow_mut().dismiss(Instant::now()) {
            self.render_director();
        }
    }

    /// Puts the confirmation away and opens the next question's ticket.
    pub(super) fn next_inbox_question(self: &Rc<Self>) {
        if !self.answers.borrow_mut().dismiss(Instant::now()) {
            return;
        }
        let next = {
            let st = self.state.borrow();
            let answers = self.answers.borrow();
            answers
                .open(&st.inbox)
                .first()
                .map(|item| (item.board_id, item.slug.clone()))
        };
        self.render_director();
        if let Some((board_id, slug)) = next {
            self.open_ticket_by_slug(board_id, &slug, TicketTab::Info);
        }
    }
}
