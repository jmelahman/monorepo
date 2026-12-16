use crate::api::{Board, Session, Ticket};
use crate::protocol::{director_boards, project_boards_for, project_label};
use crate::ui::{clear_box, SelectedTicket, StudioWindow};
use gtk4::prelude::*;
use std::collections::{HashMap, HashSet};
use std::rc::Rc;

pub const OVERVIEW_WIDTH: i32 = 360;

pub struct OverviewWidgets {
    pub root: gtk4::Box,
    pub tickets_box: gtk4::Box,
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
        .spacing(10)
        .height_request(44)
        .css_classes(["pane-header"])
        .build();

    let title = gtk4::Label::builder()
        .label("OVERVIEW")
        .css_classes(["section-label"])
        .halign(gtk4::Align::Start)
        .build();

    header.append(&title);

    let tickets_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(0)
        .margin_top(8)
        .margin_bottom(16)
        .build();

    let tickets_scroll = gtk4::ScrolledWindow::builder()
        .vexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::External)
        .child(&tickets_box)
        .build();

    root.append(&header);
    root.append(&tickets_scroll);

    OverviewWidgets { root, tickets_box }
}

impl StudioWindow {
    pub(super) fn sync_dropdowns(&self) {
        let st = self.state.borrow();
        let dirs = director_boards(&st.boards);
        let projects = project_boards_for(&st.boards, st.director_board.as_ref());

        // Director selector dropdown (inside driver chip popover)
        *self.updating_director_dropdown.borrow_mut() = true;
        let dir_names: Vec<String> = if dirs.is_empty() {
            vec!["No board".to_string()]
        } else {
            dirs.iter().map(|b| b.name.clone()).collect()
        };
        let dir_strs: Vec<&str> = dir_names.iter().map(String::as_str).collect();
        self.director
            .board_dropdown
            .set_model(Some(&gtk4::StringList::new(&dir_strs)));
        let dir_ids: Vec<i64> = dirs.iter().map(|b| b.id).collect();
        let selected_dir_idx = st
            .director_board
            .as_ref()
            .and_then(|d| dir_ids.iter().position(|&id| id == d.id))
            .unwrap_or(0);
        *self.director_board_ids.borrow_mut() = dir_ids;
        self.director
            .board_dropdown
            .set_selected(selected_dir_idx as u32);
        *self.updating_director_dropdown.borrow_mut() = false;

        // Project filter dropdown (top bar; shared by Board and Ticket views)
        *self.updating_filter.borrow_mut() = true;
        let mut filter_labels = vec!["All projects".to_string()];
        let mut filter_ids: Vec<Option<i64>> = vec![None];
        for b in &projects {
            filter_labels.push(project_label(b, st.director_board.as_ref()));
            filter_ids.push(Some(b.id));
        }
        let filter_strs: Vec<&str> = filter_labels.iter().map(String::as_str).collect();
        self.project_filter_dropdown
            .set_model(Some(&gtk4::StringList::new(&filter_strs)));
        let selected_filter_idx = st
            .selected_project_filter
            .and_then(|fid| filter_ids.iter().position(|id| *id == Some(fid)))
            .unwrap_or(0);
        *self.project_filter_ids.borrow_mut() = filter_ids;
        self.project_filter_dropdown
            .set_selected(selected_filter_idx as u32);
        *self.updating_filter.borrow_mut() = false;
    }

    pub(super) fn render_overview_list(self: &Rc<Self>) {
        clear_box(&self.overview.tickets_box);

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

        if visible_boards.is_empty() {
            let empty = gtk4::Label::builder()
                .label("No boards found.")
                .css_classes(["text-dim", "mono"])
                .margin_top(24)
                .build();
            self.overview.tickets_box.append(&empty);
            return;
        }

        for board in visible_boards {
            let group = gtk4::Box::builder()
                .orientation(gtk4::Orientation::Vertical)
                .spacing(0)
                .build();

            let label_text = project_label(board, st.director_board.as_ref()).to_uppercase();
            let board_hdr = gtk4::Label::builder()
                .label(&label_text)
                .css_classes(["board-group-header"])
                .halign(gtk4::Align::Start)
                .build();
            group.append(&board_hdr);

            let Some(bs) = st.board_states.get(&board.id) else {
                self.overview.tickets_box.append(&group);
                continue;
            };

            let mut cols = bs.columns.clone();
            cols.sort_by_key(|c| c.position);

            let session_by_ticket: HashMap<i64, &Session> =
                bs.sessions.iter().map(|s| (s.ticket_id, s)).collect();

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

                let col_lbl = gtk4::Label::builder()
                    .label(format!("{}  {}", col.name, tickets.len()))
                    .css_classes(["column-group-header"])
                    .halign(gtk4::Align::Start)
                    .build();
                group.append(&col_lbl);

                for ticket in tickets {
                    let row_box = gtk4::Box::builder()
                        .orientation(gtk4::Orientation::Horizontal)
                        .spacing(10)
                        .build();

                    let title_lbl = gtk4::Label::builder()
                        .label(&ticket.title)
                        .halign(gtk4::Align::Start)
                        .hexpand(true)
                        .ellipsize(gtk4::pango::EllipsizeMode::End)
                        .build();
                    row_box.append(&title_lbl);

                    if waiting_slugs.contains(ticket.slug.as_str()) {
                        let badge = gtk4::Label::builder()
                            .label("waiting on you")
                            .css_classes(["ticket-flag-waiting"])
                            .tooltip_text("Needs your answer")
                            .build();
                        row_box.append(&badge);
                    } else if let Some(sess) = session_by_ticket.get(&ticket.id) {
                        let harness = bs.session_harness(sess);
                        let tag_spec = match sess.activity.as_str() {
                            "working" => Some(("● working".to_string(), "ticket-flag-working")),
                            "waiting-for-input" => {
                                Some(("● waiting".to_string(), "ticket-flag-session"))
                            }
                            "prompt-blocked" => {
                                Some(("● prompt".to_string(), "ticket-flag-stalled"))
                            }
                            "exited" if sess.status != "stopped" => {
                                Some(("● exited".to_string(), "ticket-flag-stalled"))
                            }
                            "" if matches!(
                                sess.status.as_str(),
                                "working" | "idle" | "awaiting_perm" | "starting"
                            ) =>
                            {
                                let text = harness
                                    .map(|h| format!("● {h}"))
                                    .unwrap_or_else(|| format!("● {}", sess.status));
                                Some((text, "ticket-flag-session"))
                            }
                            _ => None,
                        };
                        if let Some((tag_text, css_class)) = tag_spec {
                            let dot = gtk4::Label::builder()
                                .label(&tag_text)
                                .css_classes([css_class])
                                .build();
                            if let Some(h) = harness {
                                dot.set_tooltip_text(Some(&format!("Harness: {h}")));
                            }
                            row_box.append(&dot);
                        }
                    }

                    let btn = gtk4::Button::builder()
                        .child(&row_box)
                        .css_classes(["ticket-row"])
                        .build();

                    if selected.as_ref()
                        == Some(&SelectedTicket {
                            board_id: board.id,
                            ticket_id: ticket.id,
                        })
                    {
                        btn.add_css_class("ticket-row-selected");
                    }

                    let weak = Rc::downgrade(self);
                    let bid = board.id;
                    let tid = ticket.id;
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
