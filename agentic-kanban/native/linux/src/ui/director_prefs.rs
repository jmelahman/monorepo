//! The Director section of the Settings overlay: who drives the director,
//! what the workers run on, what the director may do on its own, its brief,
//! the worker and job limits, and pausing everything. Every control writes
//! through the server, to the board's `.board/board.json` or
//! `.board/director.md`, and is redrawn from the director status the server
//! returns.

use super::StudioWindow;
use crate::api::{ApiClient, DirectorLimits, DirectorSettingsPatch, DirectorStatus};
use gtk4::glib;
use gtk4::prelude::*;
use std::cell::{Cell, RefCell};
use std::future::Future;
use std::rc::Rc;
use std::time::Duration;

/// Harnesses the director can run on, as `(id, label)`.
pub const DRIVERS: [(&str, &str); 4] = [
    ("claude", "Claude Code"),
    ("agy", "Antigravity"),
    ("opencode", "OpenCode"),
    ("codex", "Codex"),
];

/// Choices for the workers' harness; `""` lets the director pick.
pub const WORKER_CHOICES: [(&str, &str); 5] = [
    ("", "Director picks"),
    ("claude", "Claude Code"),
    ("agy", "Antigravity"),
    ("opencode", "OpenCode"),
    ("codex", "Codex"),
];

/// What the director may be kept from doing, as `(forbid value, label)`.
/// Operator mode isn't a forbid value; it's the fourth checkbox.
pub const PERMISSIONS: [(&str, &str); 3] = [
    ("workers", "Start and stop workers"),
    ("jobs", "Submit jobs"),
    ("land", "Land finished tickets"),
];

pub const WORKERS_MAX: f64 = 8.0;
pub const JOBS_MAX: f64 = 30.0;

/// The forbid list for a set of allowed checkboxes, in `PERMISSIONS` order.
pub fn forbid_from_allowed(allowed: &[bool]) -> Vec<String> {
    PERMISSIONS
        .iter()
        .zip(allowed)
        .filter(|(_, ok)| !**ok)
        .map(|((act, _), _)| (*act).to_string())
        .collect()
}

/// The pause-everything row's sentence for the global switch.
pub fn pause_everything_text(paused: Option<bool>) -> &'static str {
    match paused {
        Some(true) => "Paused. All directors are stopped; new workers and auto-review wait.",
        Some(false) => {
            "Running. Pausing stops all directors and blocks new workers and auto-review."
        }
        None => "Not connected to the server.",
    }
}

/// The pause-everything row's button label, or `None` when not connected.
pub fn pause_everything_button(paused: Option<bool>) -> Option<&'static str> {
    match paused {
        Some(true) => Some("Resume everything"),
        Some(false) => Some("Pause everything"),
        None => None,
    }
}

pub struct DirectorPrefs {
    board_label: gtk4::Label,
    driver_btns: Vec<gtk4::Button>,
    worker_btns: Vec<gtk4::Button>,
    permission_checks: Vec<gtk4::CheckButton>,
    operator_check: gtk4::CheckButton,
    brief_note: gtk4::Label,
    brief_btn: gtk4::Button,
    workers_scale: gtk4::Scale,
    jobs_scale: gtk4::Scale,
    pause_everything_note: gtk4::Label,
    pause_everything_btn: gtk4::Button,
    error_label: gtk4::Label,
    /// Set while the controls are being redrawn, so that isn't a user edit.
    syncing: Cell<bool>,
    /// A slider's change waiting to be sent; while one waits the slider
    /// isn't redrawn from the server.
    workers_pending: RefCell<Option<glib::SourceId>>,
    jobs_pending: RefCell<Option<glib::SourceId>>,
}

pub struct BriefEditor {
    pub backdrop: gtk4::Box,
    path_label: gtk4::Label,
    view: gtk4::TextView,
    save_btn: gtk4::Button,
    cancel_btn: gtk4::Button,
    error_label: gtk4::Label,
}

/// Builds the brief editor: a modal over the Settings sheet.
pub fn build_brief_editor() -> BriefEditor {
    let backdrop = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .hexpand(true)
        .vexpand(true)
        .css_classes(["modal-backdrop"])
        .visible(false)
        .build();
    let panel = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .halign(gtk4::Align::Center)
        .valign(gtk4::Align::Center)
        .hexpand(true)
        .vexpand(true)
        .width_request(640)
        .spacing(14)
        .css_classes(["modal-panel"])
        .build();

    let hdr = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(12)
        .build();
    let title_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .hexpand(true)
        .build();
    title_box.append(
        &gtk4::Label::builder()
            .label("Brief")
            .css_classes(["modal-title"])
            .halign(gtk4::Align::Start)
            .build(),
    );
    let path_label = gtk4::Label::builder()
        .label(".board/director.md")
        .css_classes(["text-dim", "mono", "settings-row-note"])
        .margin_top(2)
        .halign(gtk4::Align::Start)
        .build();
    title_box.append(&path_label);
    let cancel_btn = gtk4::Button::builder()
        .label("Cancel")
        .css_classes(["studio-btn-quiet"])
        .valign(gtk4::Align::Start)
        .build();
    hdr.append(&title_box);
    hdr.append(&cancel_btn);

    let view = gtk4::TextView::builder()
        .monospace(true)
        .wrap_mode(gtk4::WrapMode::WordChar)
        .top_margin(10)
        .bottom_margin(10)
        .left_margin(12)
        .right_margin(12)
        .css_classes(["brief-text"])
        .build();
    let scroller = gtk4::ScrolledWindow::builder()
        .hscrollbar_policy(gtk4::PolicyType::Never)
        .min_content_height(380)
        .max_content_height(560)
        .css_classes(["brief-scroller"])
        .child(&view)
        .build();

    let hint = gtk4::Label::builder()
        .label("The director reads this when it starts and whenever it looks again.")
        .css_classes(["text-dim", "settings-row-title"])
        .halign(gtk4::Align::Start)
        .wrap(true)
        .build();
    let error_label = gtk4::Label::builder()
        .css_classes(["text-error", "mono"])
        .visible(false)
        .halign(gtk4::Align::Start)
        .wrap(true)
        .build();
    let save_btn = gtk4::Button::builder()
        .label("Save")
        .css_classes(["studio-btn-primary"])
        .halign(gtk4::Align::End)
        .build();

    panel.append(&hdr);
    panel.append(&scroller);
    panel.append(&hint);
    panel.append(&error_label);
    panel.append(&save_btn);
    backdrop.append(&panel);

    BriefEditor {
        backdrop,
        path_label,
        view,
        save_btn,
        cancel_btn,
        error_label,
    }
}

/// A row of buttons where one is chosen, like the mockup's segmented picks.
/// It wraps rather than widening the Settings panel when space is tight.
fn choice_row(labels: &[&str]) -> (gtk4::FlowBox, Vec<gtk4::Button>) {
    let row = gtk4::FlowBox::builder()
        .selection_mode(gtk4::SelectionMode::None)
        .homogeneous(false)
        .min_children_per_line(1)
        .max_children_per_line(labels.len().max(1) as u32)
        .column_spacing(8)
        .row_spacing(8)
        .halign(gtk4::Align::Start)
        .css_classes(["settings-choice-row"])
        .build();
    let btns = labels
        .iter()
        .map(|l| {
            let b = gtk4::Button::builder()
                .label(*l)
                .css_classes(["studio-btn"])
                .halign(gtk4::Align::Start)
                .build();
            row.append(&b);
            b
        })
        .collect();
    (row, btns)
}

fn set_chosen(btns: &[gtk4::Button], chosen: Option<usize>) {
    for (i, b) in btns.iter().enumerate() {
        if Some(i) == chosen {
            b.add_css_class("studio-btn-on");
        } else {
            b.remove_css_class("studio-btn-on");
        }
    }
}

fn title(text: &str) -> gtk4::Label {
    gtk4::Label::builder()
        .label(text)
        .css_classes(["settings-row-title"])
        .halign(gtk4::Align::Start)
        .build()
}

fn group(heading: &str, control: &impl IsA<gtk4::Widget>) -> gtk4::Box {
    let b = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(8)
        .build();
    b.append(&title(heading));
    b.append(control);
    b
}

fn slider(max: f64) -> gtk4::Scale {
    let s = gtk4::Scale::with_range(gtk4::Orientation::Horizontal, 1.0, max, 1.0);
    s.set_digits(0);
    s.set_draw_value(true);
    s.set_value_pos(gtk4::PositionType::Right);
    s.set_hexpand(true);
    s.add_css_class("studio-scale");
    s
}

impl StudioWindow {
    /// Fills the Settings overlay's Director section and wires it up.
    pub(super) fn build_director_settings(self: &Rc<Self>) {
        let container = &self.settings.director_box;

        let board_label = gtk4::Label::builder()
            .css_classes(["text-dim", "mono", "settings-board-name"])
            .halign(gtk4::Align::Start)
            .ellipsize(gtk4::pango::EllipsizeMode::End)
            .visible(false)
            .build();
        container.append(&board_label);

        // Director runs on
        let (driver_row, driver_btns) =
            choice_row(&DRIVERS.iter().map(|(_, l)| *l).collect::<Vec<_>>());
        let driver_group = group("Director runs on", &driver_row);
        driver_group.append(
            &gtk4::Label::builder()
                .label("Any of them picks up where another left off: the board, roadmap and brief are files.")
                .css_classes(["text-dim", "settings-row-note", "settings-sub"])
                .halign(gtk4::Align::Start)
                .wrap(true)
                .xalign(0.0)
                .build(),
        );
        container.append(&driver_group);

        // Workers run on
        let (worker_row, worker_btns) =
            choice_row(&WORKER_CHOICES.iter().map(|(_, l)| *l).collect::<Vec<_>>());
        container.append(&group("Workers run on", &worker_row));

        // The director may
        let grid = gtk4::Grid::builder()
            .column_spacing(16)
            .row_spacing(8)
            .column_homogeneous(true)
            .build();
        let permission_checks: Vec<gtk4::CheckButton> = PERMISSIONS
            .iter()
            .map(|(_, l)| {
                gtk4::CheckButton::builder()
                    .label(*l)
                    .css_classes(["studio-check"])
                    .build()
            })
            .collect();
        let operator_check = gtk4::CheckButton::builder()
            .label("Run the board on its own")
            .tooltip_text("Operator mode: it fills worker slots from Ready without waiting to be asked. Applies when it next starts.")
            .css_classes(["studio-check"])
            .build();
        for (i, c) in permission_checks
            .iter()
            .chain(std::iter::once(&operator_check))
            .enumerate()
        {
            grid.attach(c, (i % 2) as i32, (i / 2) as i32, 1, 1);
        }
        container.append(&group("The director may", &grid));

        // Brief
        let brief_row = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .spacing(12)
            .build();
        let brief_text = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .hexpand(true)
            .build();
        brief_text.append(&title("Brief"));
        let brief_note = gtk4::Label::builder()
            .label(".board/director.md")
            .css_classes(["text-dim", "mono", "settings-path"])
            .halign(gtk4::Align::Start)
            .build();
        brief_text.append(&brief_note);
        let brief_btn = gtk4::Button::builder()
            .label("Edit")
            .css_classes(["studio-btn"])
            .valign(gtk4::Align::Center)
            .build();
        brief_row.append(&brief_text);
        brief_row.append(&brief_btn);
        container.append(&brief_row);

        // Limits
        let workers_scale = slider(WORKERS_MAX);
        container.append(&group("Workers at once", &workers_scale));
        let jobs_scale = slider(JOBS_MAX);
        container.append(&group("Jobs per hour", &jobs_scale));

        // Pause everything
        let pause_row = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .spacing(12)
            .build();
        let pause_text_box = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .hexpand(true)
            .build();
        pause_text_box.append(&title("Pause everything"));
        let pause_everything_note = gtk4::Label::builder()
            .css_classes(["text-dim", "settings-sub"])
            .halign(gtk4::Align::Start)
            .wrap(true)
            .xalign(0.0)
            .build();
        pause_text_box.append(&pause_everything_note);
        let pause_everything_btn = gtk4::Button::builder()
            .label("Pause everything")
            .css_classes(["studio-btn"])
            .valign(gtk4::Align::Center)
            .build();
        pause_row.append(&pause_text_box);
        pause_row.append(&pause_everything_btn);
        container.append(&pause_row);

        let error_label = gtk4::Label::builder()
            .css_classes(["text-error", "mono"])
            .visible(false)
            .halign(gtk4::Align::Start)
            .wrap(true)
            .xalign(0.0)
            .build();
        container.append(&error_label);

        let prefs = DirectorPrefs {
            board_label,
            driver_btns,
            worker_btns,
            permission_checks,
            operator_check,
            brief_note,
            brief_btn,
            workers_scale,
            jobs_scale,
            pause_everything_note,
            pause_everything_btn,
            error_label,
            syncing: Cell::new(false),
            workers_pending: RefCell::new(None),
            jobs_pending: RefCell::new(None),
        };
        if self.director_prefs.set(prefs).is_err() {
            return;
        }
        self.wire_director_settings();
        self.wire_brief_editor();
        self.render_director_settings();
    }

    fn wire_director_settings(self: &Rc<Self>) {
        let Some(p) = self.director_prefs.get() else {
            return;
        };
        for (btn, (id, _)) in p.driver_btns.iter().zip(DRIVERS) {
            let weak = Rc::downgrade(self);
            btn.connect_clicked(move |_| {
                let Some(s) = weak.upgrade() else { return };
                let current = s
                    .state
                    .borrow()
                    .director_status
                    .as_ref()
                    .map(|st| st.agent_label().to_string());
                if current.as_deref() == Some(id) {
                    return;
                }
                s.director_settings_call(move |api, board| async move {
                    api.set_director_agent(board, id).await
                });
            });
        }
        for (btn, (id, _)) in p.worker_btns.iter().zip(WORKER_CHOICES) {
            let weak = Rc::downgrade(self);
            btn.connect_clicked(move |_| {
                let Some(s) = weak.upgrade() else { return };
                s.patch_director_settings(DirectorSettingsPatch {
                    worker_harness: Some(id.to_string()),
                    ..Default::default()
                });
            });
        }
        for check in &p.permission_checks {
            let weak = Rc::downgrade(self);
            check.connect_toggled(move |_| {
                let Some(s) = weak.upgrade() else { return };
                let Some(p) = s.director_prefs.get() else {
                    return;
                };
                if p.syncing.get() {
                    return;
                }
                let allowed: Vec<bool> =
                    p.permission_checks.iter().map(|c| c.is_active()).collect();
                s.patch_director_settings(DirectorSettingsPatch {
                    forbid: Some(forbid_from_allowed(&allowed)),
                    ..Default::default()
                });
            });
        }
        {
            let weak = Rc::downgrade(self);
            p.operator_check.connect_toggled(move |c| {
                let Some(s) = weak.upgrade() else { return };
                if s.director_prefs.get().is_some_and(|p| p.syncing.get()) {
                    return;
                }
                let mode = if c.is_active() {
                    "operator"
                } else {
                    "interactive"
                };
                s.patch_director_settings(DirectorSettingsPatch {
                    mode: Some(mode.to_string()),
                    ..Default::default()
                });
            });
        }
        for jobs in [false, true] {
            let scale = if jobs {
                &p.jobs_scale
            } else {
                &p.workers_scale
            };
            let weak = Rc::downgrade(self);
            scale.connect_value_changed(move |sc| {
                let Some(s) = weak.upgrade() else { return };
                let Some(p) = s.director_prefs.get() else {
                    return;
                };
                if p.syncing.get() {
                    return;
                }
                let value = sc.value().round() as i64;
                let pending = if jobs {
                    &p.jobs_pending
                } else {
                    &p.workers_pending
                };
                if let Some(id) = pending.borrow_mut().take() {
                    id.remove();
                }
                // Send once the slider rests, not on every step of a drag.
                let weak = Rc::downgrade(&s);
                let id = glib::timeout_add_local_once(Duration::from_millis(400), move || {
                    let Some(s) = weak.upgrade() else { return };
                    if let Some(p) = s.director_prefs.get() {
                        let pending = if jobs {
                            &p.jobs_pending
                        } else {
                            &p.workers_pending
                        };
                        pending.borrow_mut().take();
                    }
                    let mut patch = DirectorSettingsPatch::default();
                    if jobs {
                        patch.max_jobs_per_hour = Some(value);
                    } else {
                        patch.max_sessions = Some(value);
                    }
                    s.patch_director_settings(patch);
                });
                *pending.borrow_mut() = Some(id);
            });
        }
        {
            let weak = Rc::downgrade(self);
            p.pause_everything_btn.connect_clicked(move |_| {
                let Some(s) = weak.upgrade() else { return };
                let paused = s.state.borrow().global_paused.unwrap_or(false);
                s.set_global_pause(!paused);
            });
        }
        {
            let weak = Rc::downgrade(self);
            p.brief_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.open_brief_editor();
                }
            });
        }
    }

    fn wire_brief_editor(self: &Rc<Self>) {
        {
            let weak = Rc::downgrade(self);
            self.brief_editor.cancel_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.close_brief_editor();
                }
            });
        }
        let weak = Rc::downgrade(self);
        self.brief_editor.save_btn.connect_clicked(move |_| {
            let Some(s) = weak.upgrade() else { return };
            let Some((api, board)) = s.director_target() else {
                return;
            };
            let buf = s.brief_editor.view.buffer();
            let text = buf
                .text(&buf.start_iter(), &buf.end_iter(), false)
                .to_string();
            s.brief_editor.save_btn.set_sensitive(false);
            let tokio = s.tokio.clone();
            let weak = Rc::downgrade(&s);
            glib::MainContext::default().spawn_local(async move {
                let res = tokio
                    .spawn(async move { api.put_director_brief(board, &text).await })
                    .await
                    .map_err(|e| e.to_string())
                    .and_then(|r| r);
                let Some(s) = weak.upgrade() else { return };
                s.brief_editor.save_btn.set_sensitive(true);
                match res {
                    Ok(_) => {
                        s.close_brief_editor();
                        s.refresh_director_and_inbox();
                    }
                    Err(e) => {
                        s.brief_editor.error_label.set_text(&e);
                        s.brief_editor.error_label.set_visible(true);
                    }
                }
            });
        });
    }

    pub(super) fn brief_editor_open(&self) -> bool {
        self.brief_editor.backdrop.is_visible()
    }

    pub(super) fn close_brief_editor(&self) {
        self.brief_editor.backdrop.set_visible(false);
    }

    /// Loads the brief from the server and shows it in the editor.
    pub(super) fn open_brief_editor(self: &Rc<Self>) {
        let Some((api, board)) = self.director_target() else {
            return;
        };
        let ed = &self.brief_editor;
        ed.view.buffer().set_text("");
        ed.view.set_sensitive(false);
        ed.save_btn.set_sensitive(false);
        ed.error_label.set_visible(false);
        ed.backdrop.set_visible(true);
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.director_brief(board).await })
                .await
                .map_err(|e| e.to_string())
                .and_then(|r| r);
            let Some(s) = weak.upgrade() else { return };
            let ed = &s.brief_editor;
            match res {
                Ok(brief) => {
                    let path = if brief.path.is_empty() {
                        ".board/director.md".to_string()
                    } else {
                        brief.path
                    };
                    ed.path_label.set_text(&if brief.exists {
                        path
                    } else {
                        format!("{path} · new file")
                    });
                    ed.view.buffer().set_text(&brief.text);
                    ed.view.set_sensitive(true);
                    ed.save_btn.set_sensitive(true);
                    ed.view.grab_focus();
                }
                Err(e) => {
                    ed.error_label.set_text(&e);
                    ed.error_label.set_visible(true);
                }
            }
        });
    }

    /// The API client and the director's board, when connected.
    fn director_target(&self) -> Option<(ApiClient, i64)> {
        let st = self.state.borrow();
        Some((st.api.clone()?, st.director_board.as_ref()?.id))
    }

    /// Flips the server-wide pause-everything switch, then refreshes the
    /// director statuses it changed.
    fn set_global_pause(self: &Rc<Self>, paused: bool) {
        let Some(api) = self.state.borrow().api.clone() else {
            return;
        };
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.set_paused(paused).await })
                .await
                .map_err(|e| e.to_string())
                .and_then(|r| r);
            let Some(s) = weak.upgrade() else { return };
            let err = match res {
                Ok(state) => {
                    s.state.borrow_mut().global_paused = Some(state.paused);
                    None
                }
                Err(e) => Some(e),
            };
            if let Some(p) = s.director_prefs.get() {
                p.error_label.set_text(err.as_deref().unwrap_or(""));
                p.error_label.set_visible(err.is_some());
            }
            s.render_director_settings();
            s.refresh_director_and_inbox();
        });
    }

    fn patch_director_settings(self: &Rc<Self>, patch: DirectorSettingsPatch) {
        self.director_settings_call(move |api, board| async move {
            api.patch_director_settings(board, &patch).await
        });
    }

    /// Runs a director call on the tokio runtime, then stores the status it
    /// returns and redraws; a failure shows under the section and the
    /// controls go back to what the server last said.
    fn director_settings_call<F, Fut>(self: &Rc<Self>, call: F)
    where
        F: FnOnce(ApiClient, i64) -> Fut + Send + 'static,
        Fut: Future<Output = Result<DirectorStatus, String>> + Send + 'static,
    {
        let Some((api, board)) = self.director_target() else {
            return;
        };
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(call(api, board))
                .await
                .map_err(|e| e.to_string())
                .and_then(|r| r);
            let Some(s) = weak.upgrade() else { return };
            let err = match res {
                Ok(status) => {
                    s.state.borrow_mut().director_status = Some(status);
                    None
                }
                Err(e) => Some(e),
            };
            if let Some(p) = s.director_prefs.get() {
                p.error_label.set_text(err.as_deref().unwrap_or(""));
                p.error_label.set_visible(err.is_some());
            }
            s.render_director();
        });
    }

    /// Redraws the Director section from the last director status.
    pub(super) fn render_director_settings(&self) {
        let Some(p) = self.director_prefs.get() else {
            return;
        };
        let (board_name, status) = {
            let st = self.state.borrow();
            (
                st.director_board.as_ref().map(|b| b.name.clone()),
                st.director_status.clone(),
            )
        };
        let connected = status.is_some();
        let limits = status
            .as_ref()
            .map(|s| s.limits.clone())
            .unwrap_or_default();
        p.syncing.set(true);

        p.board_label.set_text(board_name.as_deref().unwrap_or(""));
        p.board_label
            .set_visible(board_name.as_deref().is_some_and(|name| !name.is_empty()));
        let agent = status.as_ref().map(DirectorStatus::agent_label);
        set_chosen(
            &p.driver_btns,
            agent.and_then(|a| DRIVERS.iter().position(|(id, _)| *id == a)),
        );
        set_chosen(
            &p.worker_btns,
            connected
                .then(|| {
                    WORKER_CHOICES
                        .iter()
                        .position(|(id, _)| *id == limits.worker_harness)
                })
                .flatten(),
        );
        for (check, (act, _)) in p.permission_checks.iter().zip(PERMISSIONS) {
            check.set_active(limits.may(act));
        }
        p.operator_check.set_active(limits.operator());
        set_limit(
            &p.workers_scale,
            &p.workers_pending,
            &limits,
            |l| l.max_sessions,
            WORKERS_MAX,
        );
        set_limit(
            &p.jobs_scale,
            &p.jobs_pending,
            &limits,
            |l| l.max_jobs_per_hour,
            JOBS_MAX,
        );

        let has_brief = status.as_ref().is_some_and(|s| s.brief);
        p.brief_note.set_text(if has_brief {
            ".board/director.md"
        } else {
            ".board/director.md · not written yet"
        });
        p.brief_btn.set_label(if has_brief || !connected {
            "Edit"
        } else {
            "Write"
        });

        let global_paused = self.state.borrow().global_paused;
        p.pause_everything_note
            .set_text(pause_everything_text(global_paused));
        match pause_everything_button(global_paused) {
            Some(label) => {
                p.pause_everything_btn.set_label(label);
                p.pause_everything_btn.set_visible(true);
                p.pause_everything_btn.set_sensitive(connected);
            }
            None => p.pause_everything_btn.set_visible(false),
        }
        for w in p
            .driver_btns
            .iter()
            .chain(&p.worker_btns)
            .chain(std::iter::once(&p.brief_btn))
        {
            w.set_sensitive(connected);
        }
        for c in p
            .permission_checks
            .iter()
            .chain(std::iter::once(&p.operator_check))
        {
            c.set_sensitive(connected);
        }
        p.workers_scale.set_sensitive(connected);
        p.jobs_scale.set_sensitive(connected);

        p.syncing.set(false);
    }
}

/// Sets a limit slider from the server's value, widening its range for a
/// value set by hand above the usual top, unless a change is waiting to go.
fn set_limit(
    scale: &gtk4::Scale,
    pending: &RefCell<Option<glib::SourceId>>,
    limits: &DirectorLimits,
    get: fn(&DirectorLimits) -> i64,
    max: f64,
) {
    if pending.borrow().is_some() {
        return;
    }
    let v = get(limits).max(1) as f64;
    let upper = max.max(v);
    let adj = scale.adjustment();
    if (adj.lower() - 1.0).abs() > f64::EPSILON || (adj.upper() - upper).abs() > f64::EPSILON {
        scale.set_range(1.0, upper);
    }
    if (scale.value() - v).abs() > f64::EPSILON {
        scale.set_value(v);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn forbid_lists_the_unchecked_permissions_in_order() {
        assert!(forbid_from_allowed(&[true, true, true]).is_empty());
        assert_eq!(
            forbid_from_allowed(&[false, true, false]),
            vec!["workers", "land"]
        );
    }

    #[test]
    fn pause_everything_row_follows_the_global_state() {
        assert_eq!(
            pause_everything_button(Some(false)),
            Some("Pause everything")
        );
        assert!(pause_everything_text(Some(false)).starts_with("Running."));
        assert_eq!(
            pause_everything_button(Some(true)),
            Some("Resume everything")
        );
        assert!(pause_everything_text(Some(true)).starts_with("Paused."));
        assert_eq!(pause_everything_button(None), None);
        assert!(pause_everything_text(None).starts_with("Not connected"));
    }

    #[test]
    fn choices_match_the_server_ids() {
        assert_eq!(
            DRIVERS.map(|(id, _)| id),
            ["claude", "agy", "opencode", "codex"]
        );
        assert_eq!(
            WORKER_CHOICES.map(|(id, _)| id),
            ["", "claude", "agy", "opencode", "codex"]
        );
        assert_eq!(PERMISSIONS.map(|(id, _)| id), ["workers", "jobs", "land"]);
    }
}
