use crate::api::{Board, Column, Session, Ticket};
use crate::harness;
use crate::protocol::{project_boards_for, project_label};
use crate::ui::widgets::{active_filter_count, filter_summary_label};
use crate::ui::{
    clear_box, sync_dropdown_model, OverviewBoardKey, OverviewColumnKey, OverviewTicketKey,
    SelectedTicket, StudioWindow,
};
use gtk4::prelude::*;
use std::collections::{HashMap, HashSet};
use std::rc::Rc;

pub const OVERVIEW_WIDTH: i32 = 360;

pub struct OverviewWidgets {
    pub root: gtk4::Box,
    pub filter_box: gtk4::Box,
    pub tickets_box: gtk4::Box,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct StatusTag {
    pub label: String,
    pub css_class: &'static str,
    pub tooltip: Option<String>,
    pub harness: Option<String>,
}

/// Overview column priority matching `Studio.dc.html`: most actionable columns
/// first (Review, Doing, Blocked, Ready, Backlog), omitting Done unless needed.
pub fn overview_column_rank(name: &str) -> u8 {
    match name.trim().to_ascii_lowercase().as_str() {
        "review" | "in review" => 0,
        "doing" | "in progress" | "active" => 1,
        "blocked" => 2,
        "ready" | "todo" | "to do" => 3,
        "backlog" => 4,
        "done" | "completed" | "closed" => 99,
        _ => 5,
    }
}

/// Orders columns for the overview sidebar. Done/completed columns are hidden
/// unless they contain the currently selected ticket.
pub fn order_overview_columns(columns: &[Column], selected_column_id: Option<i64>) -> Vec<&Column> {
    let mut ordered: Vec<&Column> = columns
        .iter()
        .filter(|c| overview_column_rank(&c.name) < 99 || selected_column_id == Some(c.id))
        .collect();
    ordered.sort_by_key(|c| (overview_column_rank(&c.name), c.position, c.id));
    ordered
}

/// Computes the colored mono status tag shown at the right edge of an overview row.
pub fn ticket_status_tag(
    col_name: &str,
    is_inbox_waiting: bool,
    session: Option<&Session>,
    harness: Option<&str>,
) -> Option<StatusTag> {
    if is_inbox_waiting {
        return Some(StatusTag {
            label: "waiting on you".to_string(),
            css_class: "ticket-flag-waiting",
            tooltip: Some("Needs your answer".to_string()),
            harness: None,
        });
    }

    if let Some(sess) = session {
        let harness_tip = harness.map(|h| format!("Harness: {h}"));
        let session_tag = match sess.activity.as_str() {
            "working" => Some(StatusTag {
                label: "● working".to_string(),
                css_class: "ticket-flag-working",
                tooltip: harness_tip,
                harness: None,
            }),
            "reviewing" => Some(StatusTag {
                label: "● reviewing".to_string(),
                css_class: "ticket-flag-working",
                tooltip: Some(
                    harness
                        .map(|h| format!("Auto-review in progress ({h})"))
                        .unwrap_or_else(|| "Auto-review in progress".to_string()),
                ),
                harness: None,
            }),
            "prompt-blocked" => Some(StatusTag {
                label: "● blocked".to_string(),
                css_class: "ticket-flag-stalled",
                tooltip: Some(
                    harness
                        .map(|h| format!("Permission prompt blocked ({h})"))
                        .unwrap_or_else(|| "Permission prompt blocked".to_string()),
                ),
                harness: None,
            }),
            "waiting-for-input" => Some(StatusTag {
                label: "● waiting".to_string(),
                css_class: "ticket-flag-attention",
                tooltip: Some(
                    harness
                        .map(|h| format!("Waiting for input ({h})"))
                        .unwrap_or_else(|| "Waiting for input".to_string()),
                ),
                harness: None,
            }),
            "exited" if sess.status != "stopped" => Some(StatusTag {
                label: "● exited".to_string(),
                css_class: "ticket-flag-stalled",
                tooltip: harness_tip,
                harness: None,
            }),
            "" => match sess.status.as_str() {
                "working" => Some(StatusTag {
                    label: "● working".to_string(),
                    css_class: "ticket-flag-working",
                    tooltip: harness_tip,
                    harness: None,
                }),
                "reviewing" => Some(StatusTag {
                    label: "● reviewing".to_string(),
                    css_class: "ticket-flag-working",
                    tooltip: Some(
                        harness
                            .map(|h| format!("Auto-review in progress ({h})"))
                            .unwrap_or_else(|| "Auto-review in progress".to_string()),
                    ),
                    harness: None,
                }),
                "starting" => Some(StatusTag {
                    label: "● starting".to_string(),
                    css_class: "ticket-flag-working",
                    tooltip: harness_tip,
                    harness: None,
                }),
                "awaiting_perm" => Some(StatusTag {
                    label: "● blocked".to_string(),
                    css_class: "ticket-flag-stalled",
                    tooltip: Some("Waiting for permission".to_string()),
                    harness: None,
                }),
                "error" => Some(StatusTag {
                    label: "● error".to_string(),
                    css_class: "ticket-flag-stalled",
                    tooltip: harness_tip,
                    harness: None,
                }),
                "idle" => Some(StatusTag {
                    label: harness
                        .map(str::to_string)
                        .unwrap_or_else(|| "● idle".to_string()),
                    css_class: "ticket-flag-session",
                    tooltip: harness_tip,
                    harness: harness.map(str::to_string),
                }),
                _ => None,
            },
            _ => None,
        };
        if session_tag.is_some() {
            return session_tag;
        }
    }

    match col_name.trim().to_ascii_lowercase().as_str() {
        "review" | "in review" => Some(StatusTag {
            label: "review".to_string(),
            css_class: "ticket-flag-review",
            tooltip: None,
            harness: None,
        }),
        "blocked" => Some(StatusTag {
            label: "blocked".to_string(),
            css_class: "ticket-flag-stalled",
            tooltip: None,
            harness: None,
        }),
        _ => None,
    }
}

pub fn build_overview_pane() -> OverviewWidgets {
    let root = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .width_request(OVERVIEW_WIDTH)
        .hexpand(false)
        .vexpand(true)
        .css_classes(["pane-overview"])
        .build();

    let header = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .height_request(44)
        .css_classes(["pane-header"])
        .build();

    let filter_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(14)
        .valign(gtk4::Align::Center)
        .css_classes(["overview-filter-bar"])
        .build();

    let filter_scroll = gtk4::ScrolledWindow::builder()
        .hexpand(true)
        .vexpand(false)
        .hscrollbar_policy(gtk4::PolicyType::External)
        .vscrollbar_policy(gtk4::PolicyType::Never)
        .child(&filter_box)
        .build();

    header.append(&filter_scroll);

    let tickets_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(0)
        .margin_top(8)
        .margin_bottom(16)
        .build();

    let tickets_scroll = gtk4::ScrolledWindow::builder()
        .vexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::Never)
        .child(&tickets_box)
        .build();

    root.append(&header);
    root.append(&tickets_scroll);

    OverviewWidgets {
        root,
        filter_box,
        tickets_box,
    }
}

impl StudioWindow {
    pub(super) fn sync_dropdowns(&self) {
        let mut st = self.state.borrow_mut();
        let projects = project_boards_for(&st.boards, st.director_board.as_ref());

        // Project filter dropdown (top bar; shared by Board and Ticket views)
        *self.updating_filter.borrow_mut() = true;
        let mut filter_labels = vec!["All projects".to_string()];
        let mut filter_ids: Vec<Option<i64>> = vec![None];
        for b in &projects {
            filter_labels.push(project_label(b, st.director_board.as_ref()));
            filter_ids.push(Some(b.id));
        }
        let selected_filter_idx = st
            .selected_project_filter
            .and_then(|fid| filter_ids.iter().position(|id| *id == Some(fid)))
            .unwrap_or(0);
        *self.project_filter_ids.borrow_mut() = filter_ids;
        sync_dropdown_model(
            &self.project_filter_dropdown,
            &self.project_filter_labels,
            filter_labels,
            selected_filter_idx as u32,
        );

        // Board label and reporter filters from all loaded tickets.
        let mut all_labels: Vec<String> = Vec::new();
        let mut all_reporters: Vec<String> = Vec::new();
        for bs in st.board_states.values() {
            for t in &bs.tickets {
                for l in &t.labels {
                    let l = l.trim().to_string();
                    if !l.is_empty() && !all_labels.iter().any(|x| x.eq_ignore_ascii_case(&l)) {
                        all_labels.push(l);
                    }
                }
                let r = t.reporter.trim().to_string();
                if !r.is_empty() && !all_reporters.iter().any(|x| x.eq_ignore_ascii_case(&r)) {
                    all_reporters.push(r);
                }
            }
        }
        all_labels.sort_by_key(|s| s.to_ascii_lowercase());
        all_reporters.sort_by_key(|s| s.to_ascii_lowercase());

        let mut label_labels = vec!["All labels".to_string()];
        let mut label_ids: Vec<Option<String>> = vec![None];
        for l in all_labels {
            label_labels.push(l.clone());
            label_ids.push(Some(l));
        }
        let mut selected_label_idx = st
            .selected_label_filter
            .as_ref()
            .and_then(|want| label_ids.iter().position(|id| id == &Some(want.clone())))
            .unwrap_or(0);
        if selected_label_idx == 0 && st.selected_label_filter.is_some() {
            st.selected_label_filter = None;
        }
        if selected_label_idx >= label_ids.len() {
            selected_label_idx = 0;
            st.selected_label_filter = None;
        }
        *self.label_filter_ids.borrow_mut() = label_ids;
        sync_dropdown_model(
            &self.label_filter_dropdown,
            &self.label_filter_labels,
            label_labels,
            selected_label_idx as u32,
        );

        let mut reporter_labels = vec![
            "All reporters".to_string(),
            "User".to_string(),
            "Agents".to_string(),
        ];
        let mut reporter_ids: Vec<Option<String>> =
            vec![None, Some("user".to_string()), Some("agent".to_string())];
        for r in all_reporters {
            if r.eq_ignore_ascii_case("user") || r.eq_ignore_ascii_case("agent") {
                continue;
            }
            reporter_labels.push(r.clone());
            reporter_ids.push(Some(r));
        }
        let mut selected_reporter_idx = st
            .selected_reporter_filter
            .as_ref()
            .and_then(|want| reporter_ids.iter().position(|id| id == &Some(want.clone())))
            .unwrap_or(0);
        if selected_reporter_idx == 0 && st.selected_reporter_filter.is_some() {
            st.selected_reporter_filter = None;
        }
        if selected_reporter_idx >= reporter_ids.len() {
            selected_reporter_idx = 0;
            st.selected_reporter_filter = None;
        }
        *self.reporter_filter_ids.borrow_mut() = reporter_ids;
        sync_dropdown_model(
            &self.reporter_filter_dropdown,
            &self.reporter_filter_labels,
            reporter_labels,
            selected_reporter_idx as u32,
        );
        *self.updating_filter.borrow_mut() = false;
        drop(st);
        self.render_filter_summary();
    }

    /// Relabels the composite top-bar filter button with how many of the
    /// project, label and reporter filters are set.
    pub(super) fn render_filter_summary(&self) {
        let active = {
            let st = self.state.borrow();
            active_filter_count(
                st.selected_project_filter.is_some(),
                st.selected_label_filter.is_some(),
                st.selected_reporter_filter.is_some(),
            )
        };
        self.filter_btn.set_label(&filter_summary_label(active));
    }

    pub(super) fn render_overview_filters(self: &Rc<Self>) {
        let (items, selected_filter) = {
            let st = self.state.borrow();
            let projects = project_boards_for(&st.boards, st.director_board.as_ref());
            let mut items: Vec<(Option<i64>, String)> = Vec::with_capacity(projects.len() + 1);
            items.push((None, "All".to_string()));
            for b in &projects {
                items.push((Some(b.id), project_label(b, st.director_board.as_ref())));
            }
            let active = st
                .selected_project_filter
                .filter(|fid| projects.iter().any(|b| b.id == *fid));
            (items, active)
        };

        let key = (items.clone(), selected_filter);
        if self.last_rendered_overview_filters.borrow().as_ref() == Some(&key) {
            return;
        }
        *self.last_rendered_overview_filters.borrow_mut() = Some(key);
        clear_box(&self.overview.filter_box);

        for (filter_id, label) in items {
            let btn = gtk4::Button::builder()
                .label(&label)
                .focus_on_click(false)
                .css_classes(["overview-filter-link"])
                .build();
            if selected_filter == filter_id {
                btn.add_css_class("active");
            }
            let weak = Rc::downgrade(self);
            btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.set_project_filter(filter_id);
                }
            });
            self.overview.filter_box.append(&btn);
        }
    }

    pub(super) fn render_overview_list(self: &Rc<Self>) {
        self.render_overview_filters();

        let board_keys: Vec<OverviewBoardKey> = {
            let st = self.state.borrow();
            let projects = project_boards_for(&st.boards, st.director_board.as_ref());
            let waiting_slugs: HashSet<&str> = st.inbox.iter().map(|q| q.slug.as_str()).collect();
            let selected = st.selected_ticket.clone();

            let visible_boards: Vec<&Board> = projects
                .iter()
                .filter(|b| {
                    st.selected_project_filter
                        .map(|fid| b.id == fid)
                        .unwrap_or(true)
                })
                .collect();

            let mut out = Vec::with_capacity(visible_boards.len());
            for board in visible_boards {
                let label = project_label(board, st.director_board.as_ref()).to_uppercase();
                let Some(bs) = st.board_states.get(&board.id) else {
                    out.push(OverviewBoardKey {
                        label,
                        columns: Vec::new(),
                    });
                    continue;
                };

                let selected_col_id = selected
                    .as_ref()
                    .filter(|sel| sel.board_id == board.id)
                    .and_then(|sel| {
                        bs.tickets
                            .iter()
                            .find(|t| t.id == sel.ticket_id)
                            .map(|t| t.column_id)
                    });
                let cols = order_overview_columns(&bs.columns, selected_col_id);
                let session_by_ticket: HashMap<i64, &Session> =
                    bs.sessions.iter().map(|s| (s.ticket_id, s)).collect();

                let mut col_keys = Vec::new();
                for col in cols {
                    let mut tickets: Vec<&Ticket> = bs
                        .tickets
                        .iter()
                        .filter(|t| t.column_id == col.id && t.archived_at.is_none())
                        .collect();
                    if tickets.is_empty() {
                        continue;
                    }
                    tickets.sort_by_key(|t| t.position);

                    let mut ticket_keys = Vec::with_capacity(tickets.len());
                    for ticket in tickets {
                        let is_waiting = waiting_slugs.contains(ticket.slug.as_str());
                        let sess = session_by_ticket.get(&ticket.id).copied();
                        let harness = sess.and_then(|s| bs.session_harness(s));
                        let tag = ticket_status_tag(&col.name, is_waiting, sess, harness);
                        let is_selected = selected.as_ref()
                            == Some(&SelectedTicket {
                                board_id: board.id,
                                ticket_id: ticket.id,
                            });
                        ticket_keys.push(OverviewTicketKey {
                            board_id: board.id,
                            ticket_id: ticket.id,
                            title: ticket.title.clone(),
                            badge_label: tag.as_ref().map(|t| t.label.clone()),
                            badge_class: tag.as_ref().map(|t| t.css_class),
                            badge_tooltip: tag.as_ref().and_then(|t| t.tooltip.clone()),
                            badge_harness: tag.as_ref().and_then(|t| t.harness.clone()),
                            selected: is_selected,
                        });
                    }

                    col_keys.push(OverviewColumnKey {
                        name: col.name.clone(),
                        tickets: ticket_keys,
                    });
                }

                out.push(OverviewBoardKey {
                    label,
                    columns: col_keys,
                });
            }
            out
        };

        if self.last_rendered_overview.borrow().as_ref() == Some(&board_keys) {
            return;
        }
        *self.last_rendered_overview.borrow_mut() = Some(board_keys.clone());
        clear_box(&self.overview.tickets_box);

        if board_keys.is_empty() {
            let empty = gtk4::Label::builder()
                .label("No boards found.")
                .css_classes(["text-dim", "mono"])
                .margin_top(24)
                .build();
            self.overview.tickets_box.append(&empty);
            return;
        }

        for board in board_keys {
            let group = gtk4::Box::builder()
                .orientation(gtk4::Orientation::Vertical)
                .spacing(0)
                .build();

            let board_hdr = gtk4::Label::builder()
                .label(&board.label)
                .css_classes(["board-group-header"])
                .halign(gtk4::Align::Start)
                .build();
            group.append(&board_hdr);

            for col in board.columns {
                let col_lbl = gtk4::Label::builder()
                    .label(format!("{}  {}", col.name, col.tickets.len()))
                    .css_classes(["column-group-header"])
                    .halign(gtk4::Align::Start)
                    .build();
                group.append(&col_lbl);

                for ticket in col.tickets {
                    let row_box = gtk4::Box::builder()
                        .orientation(gtk4::Orientation::Horizontal)
                        .spacing(10)
                        .build();

                    let title_lbl = gtk4::Label::builder()
                        .label(&ticket.title)
                        .halign(gtk4::Align::Start)
                        .xalign(0.0)
                        .hexpand(true)
                        .ellipsize(gtk4::pango::EllipsizeMode::End)
                        .build();
                    row_box.append(&title_lbl);

                    if let (Some(label), Some(css_class)) =
                        (ticket.badge_label.as_deref(), ticket.badge_class)
                    {
                        let badge: gtk4::Widget = match ticket.badge_harness.as_deref() {
                            Some(harness) => {
                                harness::harness_badge(harness, label, 12, &[css_class]).upcast()
                            }
                            None => gtk4::Label::builder()
                                .label(label)
                                .css_classes([css_class])
                                .halign(gtk4::Align::End)
                                .hexpand(false)
                                .build()
                                .upcast(),
                        };
                        if let Some(tip) = ticket.badge_tooltip.as_deref() {
                            badge.set_tooltip_text(Some(tip));
                        }
                        row_box.append(&badge);
                    }

                    let btn = gtk4::Button::builder()
                        .child(&row_box)
                        .focus_on_click(false)
                        .css_classes(["ticket-row"])
                        .tooltip_text(&ticket.title)
                        .build();

                    if ticket.selected {
                        btn.add_css_class("ticket-row-selected");
                    }

                    let weak = Rc::downgrade(self);
                    let bid = ticket.board_id;
                    let tid = ticket.ticket_id;
                    btn.connect_clicked(move |_| {
                        if let Some(s) = weak.upgrade() {
                            s.open_ticket(bid, tid, None);
                        }
                    });

                    group.append(&btn);
                }
            }

            self.overview.tickets_box.append(&group);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn col(id: i64, name: &str, position: i64) -> Column {
        Column {
            id,
            name: name.to_string(),
            position,
        }
    }

    fn sess(status: &str, activity: &str, harness: Option<&str>) -> Session {
        Session {
            id: 1,
            ticket_id: 10,
            worktree_path: String::new(),
            branch_name: String::new(),
            status: status.to_string(),
            activity: activity.to_string(),
            harness: harness.map(str::to_string),
            model: None,
            pr_number: None,
        }
    }

    #[test]
    fn orders_columns_review_doing_ready_backlog_and_hides_done() {
        let cols = vec![
            col(1, "Backlog", 0),
            col(2, "Ready", 1),
            col(3, "Doing", 2),
            col(4, "Review", 3),
            col(5, "Done", 4),
        ];
        let names: Vec<&str> = order_overview_columns(&cols, None)
            .into_iter()
            .map(|c| c.name.as_str())
            .collect();
        assert_eq!(names, ["Review", "Doing", "Ready", "Backlog"]);

        // Selecting a ticket in Done keeps Done visible at the end.
        let with_done: Vec<&str> = order_overview_columns(&cols, Some(5))
            .into_iter()
            .map(|c| c.name.as_str())
            .collect();
        assert_eq!(with_done, ["Review", "Doing", "Ready", "Backlog", "Done"]);
    }

    #[test]
    fn status_tags_prioritize_inbox_then_session_then_column() {
        let working = sess("working", "working", Some("claude"));
        let tag = ticket_status_tag("Review", true, Some(&working), Some("claude")).unwrap();
        assert_eq!(tag.label, "waiting on you");
        assert_eq!(tag.css_class, "ticket-flag-waiting");

        let tag = ticket_status_tag("Doing", false, Some(&working), Some("claude")).unwrap();
        assert_eq!(tag.label, "● working");
        assert_eq!(tag.css_class, "ticket-flag-working");

        let reviewing = sess("reviewing", "reviewing", Some("opencode"));
        let tag = ticket_status_tag("Doing", false, Some(&reviewing), Some("opencode")).unwrap();
        assert_eq!(tag.label, "● reviewing");
        assert_eq!(tag.css_class, "ticket-flag-working");

        let blocked = sess("working", "prompt-blocked", Some("agy"));
        let tag = ticket_status_tag("Doing", false, Some(&blocked), Some("agy")).unwrap();
        assert_eq!(tag.label, "● blocked");
        assert_eq!(tag.css_class, "ticket-flag-stalled");

        let waiting = sess("idle", "waiting-for-input", Some("agy"));
        let tag = ticket_status_tag("Doing", false, Some(&waiting), Some("agy")).unwrap();
        assert_eq!(tag.label, "● waiting");
        assert_eq!(tag.css_class, "ticket-flag-attention");

        let idle = sess("idle", "", Some("claude"));
        let tag = ticket_status_tag("Doing", false, Some(&idle), Some("claude")).unwrap();
        assert_eq!(tag.label, "claude");
        assert_eq!(tag.css_class, "ticket-flag-session");
        assert_eq!(tag.harness.as_deref(), Some("claude"));

        // Column fallback when there is no active session
        let review = ticket_status_tag("Review", false, None, None).unwrap();
        assert_eq!(review.label, "review");
        assert_eq!(review.css_class, "ticket-flag-review");

        let blocked_col = ticket_status_tag("Blocked", false, None, None).unwrap();
        assert_eq!(blocked_col.label, "blocked");
        assert_eq!(blocked_col.css_class, "ticket-flag-stalled");

        assert!(ticket_status_tag("Backlog", false, None, None).is_none());
    }
}
