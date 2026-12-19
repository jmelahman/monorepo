use crate::ui::director::StaffProbe;
use crate::ui::StudioWindow;
use gtk4::glib;
use gtk4::prelude::*;
use std::rc::Rc;

/// The board and staff agent an unsent question is meant for. Keeping the
/// target with the draft prevents Retry from silently redirecting a failed
/// question to a different project or agent after the selection changes.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct HandoffTarget {
    pub board_id: i64,
    pub name: String,
}

/// One in-flight send: the exact target and trimmed question text.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct HandoffRequest {
    pub target: HandoffTarget,
    pub text: String,
}

/// Draft state for asking the selected project's staff a question.
/// Text stays in the draft until the server acknowledges delivery.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct HandoffDraft {
    pub text: String,
    pub sending: bool,
    pub error: Option<String>,
    pub target: Option<HandoffTarget>,
}

impl HandoffDraft {
    /// Starts a delivery if the draft is non-empty and nothing is in flight.
    pub fn begin(&mut self, target: HandoffTarget) -> Option<HandoffRequest> {
        if self.sending {
            return None;
        }
        let text = self.text.trim().to_string();
        if text.is_empty() {
            return None;
        }
        self.sending = true;
        self.error = None;
        self.target = Some(target.clone());
        Some(HandoffRequest { target, text })
    }

    /// Applies the server result. Returns whether delivery succeeded, which
    /// tells the page to refresh the report list. Failures keep the draft and
    /// its target for retry.
    pub fn finish(&mut self, result: Result<(), String>) -> bool {
        self.sending = false;
        match result {
            Ok(()) => {
                self.text.clear();
                self.error = None;
                self.target = None;
                true
            }
            Err(err) => {
                self.error = Some(if err.trim().is_empty() {
                    "Could not deliver the question.".to_string()
                } else {
                    err
                });
                false
            }
        }
    }

    pub fn can_retry(&self) -> bool {
        self.error.is_some()
            && !self.sending
            && !self.text.trim().is_empty()
            && self.target.is_some()
    }

    /// Retry is offered only for the target currently shown in the composer;
    /// the preserved text stays visible if the user switches projects/staff.
    pub fn can_retry_for(&self, board_id: i64, name: &str) -> bool {
        self.can_retry()
            && self
                .target
                .as_ref()
                .is_some_and(|target| target.board_id == board_id && target.name == name)
    }
}

/// Human-readable availability for the selected project staff agent.
pub fn staff_availability_text(probe: StaffProbe) -> &'static str {
    match probe {
        StaffProbe::Unchecked => "Availability unknown",
        StaffProbe::Checking => "Checking availability…",
        StaffProbe::Running => "Available · running",
        StaffProbe::NotRunning => "Offline · staff not running",
        StaffProbe::NotFound => "Not configured on this project",
        StaffProbe::Unavailable => "Could not check availability",
    }
}

impl StudioWindow {
    fn research_handoff_target(&self) -> Option<HandoffTarget> {
        let st = self.state.borrow();
        let board = st.staff_board()?;
        let name = self.research_staff_choice.borrow().clone()?;
        Some(HandoffTarget {
            board_id: board.id,
            name,
        })
    }

    pub(crate) fn render_research_handoff_controls(&self) {
        let current = self.research_handoff_target();
        let draft = self.research_handoff_draft.borrow();
        let has_text = !draft.text.trim().is_empty();
        self.research
            .send_btn
            .set_sensitive(current.is_some() && !draft.sending && has_text);
        self.research
            .send_btn
            .set_label(if draft.sending { "Sending…" } else { "Send" });
        self.research.question_entry.set_sensitive(!draft.sending);
        if let Some(err) = &draft.error {
            self.research.handoff_error_label.set_text(err);
            self.research.handoff_error_label.set_visible(true);
        } else {
            self.research.handoff_error_label.set_visible(false);
        }
        let can_retry = current
            .as_ref()
            .is_some_and(|target| draft.can_retry_for(target.board_id, &target.name));
        self.research.retry_send_btn.set_visible(can_retry);
    }

    /// Refreshes the Research handoff composer: the selected project's staff
    /// list, the selected agent's availability, and any unsent draft/retry.
    pub(crate) fn render_research_handoff(self: &Rc<Self>) {
        let (staff_board, has_project_filter) = {
            let st = self.state.borrow();
            (st.staff_board(), st.selected_project_filter.is_some())
        };
        let staff_names = staff_board
            .as_ref()
            .map(|b| b.staff.clone())
            .unwrap_or_default();
        let chosen = self
            .research_staff_choice
            .borrow()
            .clone()
            .filter(|name| staff_names.iter().any(|n| n == name))
            .or_else(|| {
                staff_names
                    .iter()
                    .find(|name| name.as_str() == "researcher")
                    .cloned()
            })
            .or_else(|| staff_names.first().cloned());
        *self.research_staff_choice.borrow_mut() = chosen.clone();
        let idx = chosen
            .as_ref()
            .and_then(|name| staff_names.iter().position(|n| n == name))
            .unwrap_or(0) as u32;
        self.updating_research_staff.set(true);
        super::sync_dropdown_model(
            &self.research.staff_dropdown,
            &self.research_staff_names,
            staff_names,
            idx,
        );
        self.updating_research_staff.set(false);

        let has_staff = chosen.is_some();
        let no_staff_text = if has_project_filter {
            "No staff configured for this project"
        } else {
            "Select a project to ask its staff"
        };
        self.research.staff_dropdown.set_visible(has_staff);
        if !has_staff {
            self.research.staff_status_label.set_text(no_staff_text);
            self.research.staff_status_label.set_tooltip_text(None);
        }

        let probe_key = staff_board
            .as_ref()
            .zip(chosen.as_ref())
            .map(|(board, name)| (board.id, name.clone()));
        let changed = *self.research_staff_probe_key.borrow() != probe_key;
        if changed {
            *self.research_staff_probe_key.borrow_mut() = probe_key.clone();
            self.research_staff_probe.set(if probe_key.is_some() {
                StaffProbe::Checking
            } else {
                StaffProbe::Unchecked
            });
            if let Some((board_id, name)) = probe_key.clone() {
                self.probe_research_staff(board_id, name);
            }
        }
        if let Some((_, name)) = &probe_key {
            self.research
                .staff_status_label
                .set_text(staff_availability_text(self.research_staff_probe.get()));
            self.research
                .staff_status_label
                .set_tooltip_text(Some(&format!("Project staff agent: {name}")));
        } else if !has_staff {
            self.research.staff_status_label.set_text(no_staff_text);
        }

        self.render_research_handoff_controls();
    }

    pub(crate) fn select_research_staff(self: &Rc<Self>, selected: u32) {
        let name = self
            .research_staff_names
            .borrow()
            .get(selected as usize)
            .cloned();
        let Some(name) = name else { return };
        if self.research_staff_choice.borrow().as_deref() == Some(name.as_str()) {
            return;
        }
        *self.research_staff_choice.borrow_mut() = Some(name);
        *self.research_staff_probe_key.borrow_mut() = None;
        self.research_staff_probe.set(StaffProbe::Unchecked);
        self.render_research_handoff();
    }

    fn probe_research_staff(self: &Rc<Self>, board_id: i64, name: String) {
        let Some(api) = self.state.borrow().api.clone() else {
            self.research_staff_probe.set(StaffProbe::Unavailable);
            self.render_research_handoff();
            return;
        };
        let gen = self.research_staff_probe_gen.get().wrapping_add(1);
        self.research_staff_probe_gen.set(gen);
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        let lookup = name.clone();
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.staff_screen(board_id, &name, 1).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            let current = s.research_staff_probe_key.borrow().clone();
            if s.research_staff_probe_gen.get() != gen || current != Some((board_id, lookup)) {
                return;
            }
            let probe = match res {
                Ok(Ok(crate::api::StaffScreen::Running(_))) => StaffProbe::Running,
                Ok(Ok(crate::api::StaffScreen::NotRunning)) => StaffProbe::NotRunning,
                Ok(Ok(crate::api::StaffScreen::NotFound)) => StaffProbe::NotFound,
                Ok(Err(_)) | Err(_) => StaffProbe::Unavailable,
            };
            s.research_staff_probe.set(probe);
            s.render_research_handoff();
        });
    }

    pub(crate) fn reprobe_research_staff(self: &Rc<Self>) {
        let key = self.research_staff_probe_key.borrow().clone();
        if let Some((board_id, name)) = key {
            self.probe_research_staff(board_id, name);
        }
    }

    pub(crate) fn send_research_question(self: &Rc<Self>, retry: bool) {
        let text = self.research.question_entry.text().to_string();
        self.research_handoff_draft.borrow_mut().text = text;
        let current_target = self.research_handoff_target();
        let target = if retry {
            self.research_handoff_draft.borrow().target.clone()
        } else {
            current_target
        };
        let Some(target) = target else {
            {
                let mut draft = self.research_handoff_draft.borrow_mut();
                draft.error = Some("No project staff configured.".to_string());
                draft.target = None;
            }
            self.render_research_handoff();
            return;
        };
        let api = self.state.borrow().api.clone();
        let Some(api) = api else {
            {
                let mut draft = self.research_handoff_draft.borrow_mut();
                draft.error = Some("Not connected to the server.".to_string());
                draft.target = Some(target);
            }
            self.render_research_handoff();
            return;
        };
        let request = {
            let mut draft = self.research_handoff_draft.borrow_mut();
            let Some(request) = draft.begin(target) else {
                return;
            };
            request
        };
        self.render_research_handoff();
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        let HandoffRequest {
            target,
            text: send_text,
        } = request;
        let send_clone = send_text.clone();
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move {
                    api.send_staff(target.board_id, &target.name, &send_clone)
                        .await
                })
                .await
                .unwrap_or_else(|e| Err(e.to_string()));
            let Some(s) = weak.upgrade() else { return };
            let delivered = s.research_handoff_draft.borrow_mut().finish(res);
            if delivered {
                let current = s.research.question_entry.text();
                if current.trim() == send_text {
                    s.research.question_entry.set_text("");
                } else {
                    // Keep anything typed while the request was in flight.
                    let newer = current.to_string();
                    s.research_handoff_draft.borrow_mut().text = newer;
                }
                s.refresh_research();
            } else {
                s.research_staff_probe.set(StaffProbe::Unchecked);
                s.reprobe_research_staff();
            }
            s.render_research_handoff();
        });
    }
}
