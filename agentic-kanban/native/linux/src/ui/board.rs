use crate::api::{BoardState, Session, Ticket};
use crate::protocol::{project_boards_for, project_label};
use crate::ui::{clear_box, BoardCardKey, BoardColumnKey, SelectedTicket, StudioWindow};
use gtk4::prelude::*;
use std::collections::{HashMap, HashSet};
use std::rc::Rc;

/// Board view order for a column name: Backlog, Ready, Doing (or In
/// Progress), Review, then any other column, then Done.
fn column_rank(name: &str) -> u8 {
    match name.trim().to_ascii_lowercase().as_str() {
        "backlog" => 0,
        "ready" | "todo" | "to do" => 1,
        "doing" | "in progress" => 2,
        "review" | "in review" => 3,
        "done" => 5,
        _ => 4,
    }
}

/// Smallest width of one Board view column.
const BOARD_COLUMN_WIDTH: i32 = 240;

pub struct BoardViewWidgets {
    pub root: gtk4::Box,
    pub columns_box: gtk4::Box,
}

/// One Board view column, merged across every visible project by name.
#[derive(Debug)]
pub struct MergedColumn<'a> {
    pub name: String,
    /// `(board id, ticket)` in project order, then ticket position.
    pub tickets: Vec<(i64, &'a Ticket)>,
}

/// Merges the columns of `states` by case-insensitive name, ordered by
/// [`column_rank`] and then by position. Only columns some board has are
/// shown; archived tickets are left out.
pub fn merge_columns<'a>(states: &[&'a BoardState]) -> Vec<MergedColumn<'a>> {
    let mut merged: Vec<(u8, i64, MergedColumn<'a>)> = Vec::new();

    for bs in states {
        let mut cols = bs.columns.clone();
        cols.sort_by_key(|c| c.position);
        for col in cols {
            let name = col.name.trim();
            let idx = match merged
                .iter()
                .position(|(_, _, m)| m.name.eq_ignore_ascii_case(name))
            {
                Some(i) => i,
                None => {
                    merged.push((
                        column_rank(name),
                        col.position,
                        MergedColumn {
                            name: name.to_string(),
                            tickets: Vec::new(),
                        },
                    ));
                    merged.len() - 1
                }
            };
            let mut tickets: Vec<&Ticket> = bs
                .tickets
                .iter()
                .filter(|t| t.column_id == col.id && t.archived_at.is_none())
                .collect();
            tickets.sort_by_key(|t| t.position);
            merged[idx]
                .2
                .tickets
                .extend(tickets.into_iter().map(|t| (bs.board.id, t)));
        }
    }

    merged.sort_by_key(|(rank, pos, _)| (*rank, *pos));
    merged.into_iter().map(|(_, _, m)| m).collect()
}

pub fn build_board_view() -> BoardViewWidgets {
    let root = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .hexpand(true)
        .vexpand(true)
        .css_classes(["pane-board"])
        .build();

    let columns_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .homogeneous(true)
        .spacing(0)
        .hexpand(true)
        .vexpand(true)
        .build();

    let scroll = gtk4::ScrolledWindow::builder()
        .hexpand(true)
        .vexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::Automatic)
        .vscrollbar_policy(gtk4::PolicyType::Never)
        // Let the columns overflow horizontally and scroll instead of
        // propagating their combined width as the window's minimum width.
        .min_content_width(0)
        .child(&columns_box)
        .build();

    root.append(&scroll);

    BoardViewWidgets { root, columns_box }
}

impl StudioWindow {
    pub(super) fn render_board_view(self: &Rc<Self>) {
        let column_keys: Vec<BoardColumnKey> = {
            let st = self.state.borrow();
            let projects = project_boards_for(&st.boards, st.director_board.as_ref());
            let visible: Vec<_> = projects
                .iter()
                .filter(|b| {
                    st.selected_project_filter
                        .map(|fid| b.id == fid)
                        .unwrap_or(true)
                })
                .collect();
            let states: Vec<&BoardState> = visible
                .iter()
                .filter_map(|b| st.board_states.get(&b.id))
                .collect();
            let show_project = visible.len() > 1;
            let labels: HashMap<i64, String> = visible
                .iter()
                .map(|b| (b.id, project_label(*b, st.director_board.as_ref())))
                .collect();
            let waiting: HashSet<&str> = st.inbox.iter().map(|q| q.slug.as_str()).collect();
            let sessions: HashMap<(i64, i64), (&BoardState, &Session)> = states
                .iter()
                .flat_map(|bs| {
                    bs.sessions
                        .iter()
                        .map(move |s| ((bs.board.id, s.ticket_id), (*bs, s)))
                })
                .collect();
            let selected = st.selected_ticket.clone();

            merge_columns(&states)
                .into_iter()
                .map(|col| {
                    let cards = col
                        .tickets
                        .into_iter()
                        .map(|(board_id, ticket)| {
                            let proj = labels.get(&board_id).filter(|_| show_project).cloned();
                            let (badge_text, badge_class, badge_tooltip) = if waiting
                                .contains(ticket.slug.as_str())
                            {
                                (
                                    Some("waiting on you".to_string()),
                                    Some("ticket-flag-waiting"),
                                    Some("Needs your answer".to_string()),
                                )
                            } else if let Some((bs, sess)) = sessions.get(&(board_id, ticket.id)) {
                                if matches!(
                                    sess.status.as_str(),
                                    "working" | "idle" | "awaiting_perm" | "starting"
                                ) {
                                    let tag = bs
                                        .session_harness(sess)
                                        .map(|h| format!("● {h}"))
                                        .unwrap_or_else(|| format!("● {}", sess.status));
                                    (Some(tag), Some("ticket-flag-session"), None)
                                } else {
                                    (None, None, None)
                                }
                            } else {
                                (None, None, None)
                            };
                            let is_selected = selected.as_ref()
                                == Some(&SelectedTicket {
                                    board_id,
                                    ticket_id: ticket.id,
                                });
                            BoardCardKey {
                                board_id,
                                ticket_id: ticket.id,
                                title: ticket.title.clone(),
                                project_label: proj,
                                badge_text,
                                badge_class,
                                badge_tooltip,
                                selected: is_selected,
                            }
                        })
                        .collect();
                    BoardColumnKey {
                        name: col.name,
                        cards,
                    }
                })
                .collect()
        };

        if self.last_rendered_board.borrow().as_ref() == Some(&column_keys) {
            return;
        }
        *self.last_rendered_board.borrow_mut() = Some(column_keys.clone());
        clear_box(&self.board_view.columns_box);

        for col in column_keys {
            let column = gtk4::Box::builder()
                .orientation(gtk4::Orientation::Vertical)
                .width_request(BOARD_COLUMN_WIDTH)
                .vexpand(true)
                .css_classes(["board-column"])
                .build();

            let header = gtk4::Box::builder()
                .orientation(gtk4::Orientation::Horizontal)
                .spacing(8)
                .css_classes(["board-column-header"])
                .build();
            header.append(
                &gtk4::Label::builder()
                    .label(col.name.to_uppercase())
                    .css_classes(["section-label-white"])
                    .build(),
            );
            header.append(
                &gtk4::Label::builder()
                    .label(col.cards.len().to_string())
                    .css_classes(["mono-tag"])
                    .build(),
            );
            column.append(&header);

            let cards = gtk4::Box::builder()
                .orientation(gtk4::Orientation::Vertical)
                .spacing(8)
                .css_classes(["board-column-cards"])
                .build();

            for ticket in col.cards {
                let card_box = gtk4::Box::builder()
                    .orientation(gtk4::Orientation::Vertical)
                    .spacing(6)
                    .build();
                card_box.append(
                    &gtk4::Label::builder()
                        .label(&ticket.title)
                        .css_classes(["board-card-title"])
                        .halign(gtk4::Align::Start)
                        .xalign(0.0)
                        .wrap(true)
                        .wrap_mode(gtk4::pango::WrapMode::WordChar)
                        .lines(3)
                        .ellipsize(gtk4::pango::EllipsizeMode::End)
                        .build(),
                );

                let meta = gtk4::Box::builder()
                    .orientation(gtk4::Orientation::Horizontal)
                    .spacing(10)
                    .build();
                // The project name takes the row's free space (ellipsized only
                // when a tag needs the room); otherwise a spacer right-aligns tags.
                match ticket.project_label.as_deref() {
                    Some(label) => meta.append(
                        &gtk4::Label::builder()
                            .label(label)
                            .css_classes(["mono-tag"])
                            .hexpand(true)
                            .xalign(0.0)
                            .ellipsize(gtk4::pango::EllipsizeMode::End)
                            .build(),
                    ),
                    None => meta.append(&gtk4::Box::builder().hexpand(true).build()),
                }
                if let (Some(text), Some(css_class)) =
                    (ticket.badge_text.as_deref(), ticket.badge_class)
                {
                    let badge = gtk4::Label::builder()
                        .label(text)
                        .css_classes([css_class])
                        .build();
                    if let Some(tip) = ticket.badge_tooltip.as_deref() {
                        badge.set_tooltip_text(Some(tip));
                    }
                    meta.append(&badge);
                }
                card_box.append(&meta);

                let card = gtk4::Button::builder()
                    .child(&card_box)
                    .css_classes(["board-card"])
                    .tooltip_text(&ticket.title)
                    .build();
                if ticket.selected {
                    card.add_css_class("board-card-selected");
                }
                let weak = Rc::downgrade(self);
                let (bid, tid) = (ticket.board_id, ticket.ticket_id);
                card.connect_clicked(move |_| {
                    if let Some(s) = weak.upgrade() {
                        s.open_ticket(bid, tid, None);
                    }
                });
                cards.append(&card);
            }

            let scroll = gtk4::ScrolledWindow::builder()
                .vexpand(true)
                .hscrollbar_policy(gtk4::PolicyType::Never)
                .child(&cards)
                .build();
            column.append(&scroll);
            self.board_view.columns_box.append(&column);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    fn board_state(
        id: i64,
        cols: &[(i64, &str, i64)],
        tickets: &[(i64, i64, &str, i64)],
    ) -> BoardState {
        serde_json::from_value(json!({
            "board": {"id": id, "name": format!("board-{id}")},
            "columns": cols
                .iter()
                .map(|&(id, name, position)| json!({"id": id, "name": name, "position": position}))
                .collect::<Vec<_>>(),
            "tickets": tickets
                .iter()
                .map(|&(id, column_id, title, position)| json!({
                    "id": id, "column_id": column_id, "title": title, "position": position,
                }))
                .collect::<Vec<_>>(),
        }))
        .expect("board state fixture")
    }

    fn shape(cols: &[MergedColumn]) -> Vec<(String, Vec<String>)> {
        cols.iter()
            .map(|c| {
                (
                    c.name.clone(),
                    c.tickets.iter().map(|(_, t)| t.title.clone()).collect(),
                )
            })
            .collect()
    }

    #[test]
    fn merges_projects_into_board_column_order() {
        let a = board_state(
            1,
            &[(10, "Done", 4), (11, "Backlog", 0), (12, "Doing", 2)],
            &[
                (1, 11, "a-backlog-2", 2),
                (2, 11, "a-backlog-1", 1),
                (3, 10, "a-done", 0),
            ],
        );
        let b = board_state(
            2,
            &[(20, "doing", 2), (21, "Blocked", 9), (22, "Ready", 1)],
            &[(4, 20, "b-doing", 0), (5, 21, "b-blocked", 0)],
        );
        let merged = merge_columns(&[&a, &b]);
        assert_eq!(
            shape(&merged),
            vec![
                (
                    "Backlog".into(),
                    vec!["a-backlog-1".into(), "a-backlog-2".into()]
                ),
                ("Ready".into(), vec![]),
                ("Doing".into(), vec!["b-doing".into()]),
                ("Blocked".into(), vec!["b-blocked".into()]),
                ("Done".into(), vec!["a-done".into()]),
            ]
        );
        assert_eq!(merged[2].tickets[0].0, 2, "keeps the ticket's board id");
    }

    #[test]
    fn default_columns_keep_their_order() {
        let a = board_state(
            1,
            &[
                (1, "Backlog", 0),
                (2, "In Progress", 1),
                (3, "Review", 2),
                (4, "Done", 3),
            ],
            &[],
        );
        let names: Vec<String> = merge_columns(&[&a]).into_iter().map(|c| c.name).collect();
        assert_eq!(names, ["Backlog", "In Progress", "Review", "Done"]);
    }

    #[test]
    fn leaves_out_archived_tickets() {
        let mut a = board_state(
            1,
            &[(10, "Ready", 1)],
            &[(1, 10, "live", 0), (2, 10, "gone", 1)],
        );
        a.tickets[1].archived_at = Some(1);
        let merged = merge_columns(&[&a]);
        assert_eq!(shape(&merged), vec![("Ready".into(), vec!["live".into()])]);
    }
}
