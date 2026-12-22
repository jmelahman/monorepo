use crate::api::{UsageRow, WorkerModels, USAGE_COLUMNS};
use crate::protocol::project_label;
use crate::ticket_view::{
    agent_attachable, agent_line, agent_state, build_task_rows, header_tag, latest_notes,
    parse_unified_diff, pick_stills, session_is_live, short_time, status_text,
    ticket_progress_chip, AgentStateSession, Still, TaskStateTone, PROGRESS_CLASSES,
};
use crate::ui::board::DEFAULT_TAXONOMY;
use crate::ui::director::{CardPlace, TicketCard};
use crate::ui::widgets::set_active;
use crate::ui::{
    clear_box, StudioWindow, TicketDiffKey, TicketDiffState, TicketInfoKey, TicketTab,
    TicketTasksKey,
};
use gtk4::prelude::*;
use std::rc::Rc;

use super::build::{build_diff_file_code, empty_tab_card, section_heading};
use super::model::{now_unix_secs, StillKey, WorkerKey};

impl StudioWindow {
    pub(super) fn set_ticket_tab_active(&self, tab: TicketTab) {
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

    pub(crate) fn sync_ticket_view(&self, focus_terminal: bool) {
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
        let wait = ticket.progress.as_ref().and_then(|p| p.wait.as_ref());
        let needs_answer = self
            .state
            .borrow()
            .selected_file_ticket
            .as_ref()
            .is_some_and(|f| f.open_question().is_some());
        let progress = ticket_progress_chip(
            ticket.progress.as_ref(),
            session.as_ref(),
            &col_name,
            needs_answer,
            now_unix_secs(),
        );
        self.ticket.progress_label.set_visible(progress.is_some());
        if let Some(chip) = progress {
            for class in PROGRESS_CLASSES {
                self.ticket.progress_label.remove_css_class(class);
            }
            self.ticket
                .progress_label
                .add_css_class(chip.tone.progress_class());
            self.ticket.progress_label.set_text(&chip.text);
            self.ticket
                .progress_label
                .set_tooltip_text(Some(&chip.tooltip));
        } else {
            self.ticket.progress_label.set_tooltip_text(None);
        }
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
                                Some(sess) if sess.worktree_cleaned_at.is_some() => {
                                    "Its worktree was cleaned up after the ticket landed."
                                        .to_string()
                                }
                                Some(sess) => {
                                    agent_state(&col_name, Some(sess.into()), wait, needs_answer)
                                        .map(|s| s.reason)
                                        .unwrap_or_else(|| {
                                            format!("Its session is {}.", sess.status)
                                        })
                                }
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
        let session = bs.sessions.iter().find(|s| s.ticket_id == sel.ticket_id);
        let status_line = status_text(
            ft.and_then(|f| f.open_question()),
            &col_name,
            session.map(AgentStateSession::from),
            ticket.progress.as_ref().and_then(|p| p.wait.as_ref()),
            session.is_some_and(|s| s.worktree_cleaned_at.is_some()),
        );
        let can_start = super::can_start_session(
            session,
            session.is_some_and(|s| self.ticket.spawn_agent_for.get() == Some(s.id)),
        );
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
            status_line,
            can_start,
            file_loaded: ft.is_some(),
            reporter,
            labels,
            body_text,
            usage_rows: st
                .selected_usage
                .as_ref()
                .map_or_else(Vec::new, |u| u.rows()),
            usage_notes: st
                .selected_usage
                .as_ref()
                .map_or_else(Vec::new, |u| u.notes()),
            notes,
            stills,
            shown,
            still_loaded,
        })
    }

    /// Renders the Info tab, skipping the rebuild when nothing it shows has
    /// changed so polls don't churn its widgets.
    /// Draws the open ticket's question, or the confirmation of its answer,
    /// above the rest of the Info tab. It has a box of its own, so a status
    /// update doesn't rebuild the answer field under the user's cursor.
    pub(in crate::ui) fn render_ticket_question(self: &Rc<Self>) {
        let (card, revision) = {
            let st = self.state.borrow();
            let answers = self.answers.borrow();
            let card = st.selected_ticket.as_ref().and_then(|sel| {
                let bs = st.board_states.get(&sel.board_id)?;
                let ticket = bs.tickets.iter().find(|t| t.id == sel.ticket_id)?;
                answers.ticket_card(&st.inbox, sel.board_id, &ticket.slug)
            });
            (card, answers.revision())
        };
        let key = card.as_ref().map(|card| {
            let item = match card {
                TicketCard::Open(item) => item,
                TicketCard::Answered(answered) => &answered.item,
            };
            let name = Self::question_board_label(item);
            (name, item.clone(), revision)
        });
        if *self.last_rendered_ticket_question.borrow() == key {
            return;
        }
        self.last_rendered_ticket_question.replace(key);
        let container = &self.ticket.question_box;
        // Removing the focused button would send focus to the text further
        // down and scroll the card out of sight, so the box holds it instead.
        if container.focus_child().is_some() {
            container.set_focusable(true);
            container.grab_focus();
        }
        clear_box(container);
        container.set_visible(card.is_some());
        let Some(card) = card else { return };
        container.append(&section_heading("WAITING ON YOU"));
        container.append(&match card {
            TicketCard::Open(item) => self.question_card(&item, false),
            TicketCard::Answered(answered) => self.answered_card(&answered, CardPlace::Ticket),
        });
    }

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
            .label(&info.status_line)
            .css_classes(["text-term"])
            .halign(gtk4::Align::Start)
            .valign(gtk4::Align::Start)
            .wrap(true)
            .xalign(0.0)
            .selectable(true)
            .build();
        let status_col = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .spacing(10)
            .halign(gtk4::Align::Start)
            .valign(gtk4::Align::Start)
            .build();
        status_col.append(&status);
        if info.can_start {
            let start_btn = gtk4::Button::builder()
                .label("Start Session")
                .css_classes(["studio-btn-primary"])
                .halign(gtk4::Align::Start)
                .build();
            let weak = self.self_weak.clone();
            start_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.start_selected_ticket_session();
                }
            });
            status_col.append(&start_btn);
        }
        grid.attach(&status_col, 0, 1, 1, 1);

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

        if !info.usage_rows.is_empty() || !info.usage_notes.is_empty() {
            let usage_hdr = section_heading("TOKENS AND COST");
            usage_hdr.set_margin_top(10);
            self.ticket.info_box.append(&usage_hdr);
            if !info.usage_rows.is_empty() {
                self.ticket.info_box.append(&usage_table(&info.usage_rows));
            }
            for note in &info.usage_notes {
                self.ticket.info_box.append(
                    &gtk4::Label::builder()
                        .label(note)
                        .css_classes(["text-dim"])
                        .halign(gtk4::Align::Start)
                        .wrap(true)
                        .xalign(0.0)
                        .build(),
                );
            }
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

/// The table scrolls sideways, so a narrow ticket pane isn't forced wider.
fn usage_table(rows: &[UsageRow]) -> gtk4::ScrolledWindow {
    let grid = gtk4::Grid::builder()
        .column_spacing(16)
        .row_spacing(4)
        .build();
    let cell = |text: &str, class: &str, xalign: f32| {
        gtk4::Label::builder()
            .label(text)
            .css_classes([class])
            .xalign(xalign)
            .build()
    };
    for (column, name) in (1..).zip(USAGE_COLUMNS) {
        grid.attach(&cell(name, "mono-tag", 1.0), column, 0, 1, 1);
    }
    for (line, row) in (1..).zip(rows) {
        let class = if row.total {
            "text-term"
        } else {
            "text-secondary"
        };
        let label = cell(&row.label, class, 0.0);
        label.set_margin_start(if row.total { 0 } else { 12 });
        grid.attach(&label, 0, line, 1, 1);
        for (column, text) in (1..).zip(&row.cells) {
            grid.attach(&cell(text, class, 1.0), column, line, 1, 1);
        }
    }
    gtk4::ScrolledWindow::builder()
        .vscrollbar_policy(gtk4::PolicyType::Never)
        .child(&grid)
        .build()
}
