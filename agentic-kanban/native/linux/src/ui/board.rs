use super::anchored_list::{place_after, AnchoredList};
use crate::api::{BoardState, Session, Ticket};
use crate::harness;
use crate::protocol::project_label;
use crate::ticket_view::ticket_progress_chip;
use crate::ui::wrap_row::wrap_row;
use crate::ui::{BoardCardKey, BoardColumnKey, SelectedTicket, StudioWindow};
use gtk4::prelude::*;
use std::cell::RefCell;
use std::collections::{HashMap, HashSet};
use std::rc::Rc;

/// Board view order for a column name: Untriaged, Backlog, Ready, Doing (or
/// In Progress), Review, then any other column, then Done.
fn column_rank(name: &str) -> u8 {
    match name.trim().to_ascii_lowercase().as_str() {
        "untriaged" => 0,
        "backlog" => 1,
        "ready" | "todo" | "to do" => 2,
        "doing" | "in progress" => 3,
        "review" | "in review" => 4,
        "done" => 6,
        _ => 5,
    }
}

/// Small default label taxonomy suggested for tickets.
pub const DEFAULT_TAXONOMY: [&str; 5] = ["feature", "bug", "productivity", "performance", "chore"];

const BUILTIN_AGENT_ACTORS: [&str; 6] = [
    "director",
    "staff",
    "worker",
    "auto-review",
    "auto_review",
    "kanban",
];

/// Classifies a ticket's reporter actor as user or agent, given the board's
/// configured staff names when known.
pub fn reporter_kind(reporter: &str, staff: &[String]) -> &'static str {
    let actor = reporter.trim().to_ascii_lowercase();
    if actor.is_empty() {
        return "user";
    }
    if BUILTIN_AGENT_ACTORS.contains(&actor.as_str()) {
        return "agent";
    }
    if staff
        .iter()
        .any(|name| name.trim().eq_ignore_ascii_case(&actor))
    {
        return "agent";
    }
    "user"
}

/// Applies a reporter filter: empty/all, user, agent(s), or an actor name.
pub fn reporter_matches(reporter: &str, filter: &str, staff: &[String]) -> bool {
    let f = filter.trim().to_ascii_lowercase();
    if f.is_empty() || f == "all" {
        return true;
    }
    if f == "user" {
        return reporter_kind(reporter, staff) == "user";
    }
    if f == "agent" || f == "agents" {
        return reporter_kind(reporter, staff) == "agent";
    }
    reporter.trim().eq_ignore_ascii_case(filter.trim())
}

/// Returns whether a ticket passes the selected label and reporter filters.
pub fn ticket_matches_filters(
    ticket: &Ticket,
    label_filter: &str,
    reporter_filter: &str,
    staff: &[String],
) -> bool {
    let label = label_filter.trim();
    if !label.is_empty()
        && !label.eq_ignore_ascii_case("all")
        && !ticket
            .labels
            .iter()
            .any(|have| have.trim().eq_ignore_ascii_case(label))
    {
        return false;
    }
    reporter_matches(&ticket.reporter, reporter_filter, staff)
}

/// Search matches a case-insensitive text substring or a full ticket ID.
pub(super) fn ticket_matches_search(ticket: &Ticket, query: &str) -> bool {
    let term = query.trim().to_lowercase();
    term.is_empty()
        || term.strip_prefix('#').unwrap_or(&term) == ticket.id.to_string()
        || [&ticket.title, &ticket.body, &ticket.slug]
            .iter()
            .any(|field| field.to_lowercase().contains(&term))
}

/// Smallest width of one Board view column.
const BOARD_COLUMN_WIDTH: i32 = 240;

pub struct BoardViewWidgets {
    pub root: gtk4::Box,
    columns_box: gtk4::Box,
    columns: RefCell<HashMap<String, BoardColumn>>,
}

type TicketId = (i64, i64);

struct BoardColumn {
    root: gtk4::Box,
    name: gtk4::Label,
    count: gtk4::Label,
    cards: gtk4::Box,
    list: AnchoredList,
    buttons: HashMap<TicketId, (BoardCardKey, gtk4::Button)>,
    order: Vec<TicketId>,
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
#[allow(dead_code)]
pub fn merge_columns<'a>(states: &[&'a BoardState]) -> Vec<MergedColumn<'a>> {
    merge_columns_where(states, |_| true)
}

/// Like [`merge_columns`], keeping only tickets `keep` accepts (label and
/// reporter board filters).
pub fn merge_columns_where<'a, F: Fn(&Ticket) -> bool>(
    states: &[&'a BoardState],
    keep: F,
) -> Vec<MergedColumn<'a>> {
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
                .filter(|t| t.column_id == col.id && t.archived_at.is_none() && keep(t))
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

    BoardViewWidgets {
        root,
        columns_box,
        columns: RefCell::default(),
    }
}

impl StudioWindow {
    pub(super) fn render_board_view(self: &Rc<Self>) {
        self.sync_dropdowns();
        let column_keys: Vec<BoardColumnKey> = {
            let st = self.state.borrow();
            let projects = st.project_boards();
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
            let waiting: HashSet<(i64, &str)> = st
                .inbox
                .iter()
                .map(|q| (q.board_id, q.slug.as_str()))
                .collect();
            let staff: Vec<String> = visible
                .iter()
                .flat_map(|b| b.staff.iter().cloned())
                .collect();
            let label_filter = st.selected_label_filter.clone().unwrap_or_default();
            let reporter_filter = st.selected_reporter_filter.clone().unwrap_or_default();
            let sessions: HashMap<(i64, i64), (&BoardState, &Session)> = states
                .iter()
                .flat_map(|bs| {
                    bs.sessions
                        .iter()
                        .map(move |s| ((bs.board.id, s.ticket_id), (*bs, s)))
                })
                .collect();
            let selected = st.selected_ticket.clone();

            merge_columns_where(&states, |t| {
                ticket_matches_filters(t, &label_filter, &reporter_filter, &staff)
            })
            .into_iter()
            .map(|col| {
                let cards = col
                    .tickets
                    .into_iter()
                    .map(|(board_id, ticket)| {
                        let proj = labels.get(&board_id).filter(|_| show_project).cloned();
                        let now = std::time::SystemTime::now()
                            .duration_since(std::time::UNIX_EPOCH)
                            .map(|d| d.as_secs() as i64)
                            .unwrap_or(0);
                        let live_session = sessions.get(&(board_id, ticket.id)).map(|(_, s)| *s);
                        let is_waiting = waiting.contains(&(board_id, ticket.slug.as_str()));
                        // A waiting card says so in its badge; no chip repeats it.
                        let progress = ticket_progress_chip(
                            ticket.progress.as_ref(),
                            live_session,
                            &col.name,
                            false,
                            now,
                        )
                        .filter(|_| !is_waiting);
                        let (badge_text, badge_class, badge_tooltip, badge_harness) = if is_waiting
                        {
                            (
                                Some("waiting on you".to_string()),
                                Some("ticket-flag-waiting"),
                                Some("Needs your answer".to_string()),
                                None,
                            )
                        } else if let Some((bs, sess)) = sessions.get(&(board_id, ticket.id)) {
                            if matches!(
                                sess.status.as_str(),
                                "working" | "idle" | "awaiting_perm" | "starting"
                            ) {
                                match bs.session_harness(sess) {
                                    Some(h) => (
                                        Some(h.to_string()),
                                        Some("ticket-flag-session"),
                                        None,
                                        Some(h.to_string()),
                                    ),
                                    None => (None, None, None, None),
                                }
                            } else {
                                (None, None, None, None)
                            }
                        } else {
                            (None, None, None, None)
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
                            labels: ticket.labels.clone(),
                            badge_text,
                            badge_class,
                            badge_tooltip,
                            badge_harness,
                            progress_text: progress.as_ref().map(|p| p.text.clone()),
                            progress_tooltip: progress.as_ref().map(|p| p.tooltip.clone()),
                            progress_tone: progress.as_ref().map(|p| p.tone),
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

        let weak = Rc::downgrade(self);
        self.board_view.render(column_keys, move |bid, tid| {
            if let Some(s) = weak.upgrade() {
                s.open_ticket(bid, tid, None);
            }
        });
    }
}

impl BoardViewWidgets {
    pub(super) fn reset(&self) {
        super::clear_box(&self.columns_box);
        self.columns.borrow_mut().clear();
    }

    fn render(&self, keys: Vec<BoardColumnKey>, open: impl Fn(i64, i64) + Clone + 'static) {
        let mut columns = self.columns.borrow_mut();
        let mut previous = None;
        let mut names = HashSet::new();
        for key in keys {
            let name = key.name.to_ascii_lowercase();
            let col = columns.entry(name.clone()).or_insert_with(BoardColumn::new);
            col.update(key, open.clone());
            place_after(&self.columns_box, &col.root, previous.as_ref());
            previous = Some(col.root.clone().upcast());
            names.insert(name);
        }
        columns.retain(|name, col| {
            if !names.contains(name) {
                self.columns_box.remove(&col.root);
                return false;
            }
            true
        });
    }
}

impl BoardColumn {
    fn new() -> Self {
        let root = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .width_request(BOARD_COLUMN_WIDTH)
            .vexpand(true)
            .css_classes(["board-column"])
            .build();
        let header = gtk4::Box::builder()
            .spacing(8)
            .css_classes(["board-column-header"])
            .build();
        let name = gtk4::Label::builder()
            .css_classes(["section-label-white"])
            .build();
        let count = gtk4::Label::builder().css_classes(["mono-tag"]).build();
        header.append(&name);
        header.append(&count);
        root.append(&header);

        let cards = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .spacing(8)
            .css_classes(["board-column-cards"])
            .build();
        let list = AnchoredList::new(&cards);
        let scroll = gtk4::ScrolledWindow::builder()
            .vexpand(true)
            .hscrollbar_policy(gtk4::PolicyType::Never)
            .child(&list)
            .build();
        root.append(&scroll);
        Self {
            root,
            name,
            count,
            cards,
            list,
            buttons: HashMap::new(),
            order: Vec::new(),
        }
    }

    fn update(&mut self, key: BoardColumnKey, open: impl Fn(i64, i64) + Clone + 'static) {
        let title = key.name.to_uppercase();
        if self.name.label() != title {
            self.name.set_label(&title);
        }
        let count = key.cards.len().to_string();
        if self.count.label() != count {
            self.count.set_label(&count);
        }
        // Keep the scroller and buttons mounted across live updates. Change
        // selection styling without replacing even the button's contents.
        if self.order.len() == key.cards.len()
            && self.order.iter().zip(&key.cards).all(|(id, next)| {
                *id == (next.board_id, next.ticket_id) && self.buttons[id].0 == *next
            })
        {
            return;
        }
        let order: Vec<_> = key
            .cards
            .iter()
            .map(|card| (card.board_id, card.ticket_id))
            .collect();
        let ids: HashSet<_> = order.iter().copied().collect();
        self.list.preserve(
            self.order
                .iter()
                .filter(|id| ids.contains(id))
                .map(|id| self.buttons[id].1.clone().upcast()),
        );
        self.buttons.retain(|id, (_, button)| {
            if !ids.contains(id) {
                self.cards.remove(button);
                return false;
            }
            true
        });
        let mut previous = None;
        for (id, ticket) in order.iter().copied().zip(key.cards) {
            let (old, button) = self.buttons.entry(id).or_insert_with(|| {
                let button = gtk4::Button::builder().css_classes(["board-card"]).build();
                let open = open.clone();
                button.connect_clicked(move |_| open(id.0, id.1));
                (ticket.clone(), button)
            });
            old.selected = ticket.selected;
            if button.child().is_none() || *old != ticket {
                button.set_child(Some(&card_contents(&ticket)));
                button.set_tooltip_text(Some(&ticket.title));
            }
            if ticket.selected {
                button.add_css_class("board-card-selected");
            } else {
                button.remove_css_class("board-card-selected");
            }
            *old = ticket;
            place_after(&self.cards, button, previous.as_ref());
            previous = Some(button.clone().upcast());
        }
        self.order = order;
    }
}

fn card_contents(ticket: &BoardCardKey) -> gtk4::Box {
    let card_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(6)
        .build();

    // Header row: title on the left, the worker's harness in the
    // top-right corner.
    let header = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(8)
        .build();
    header.append(
        &gtk4::Label::builder()
            .label(&ticket.title)
            .css_classes(["board-card-title"])
            .halign(gtk4::Align::Start)
            .xalign(0.0)
            .hexpand(true)
            .wrap(true)
            .wrap_mode(gtk4::pango::WrapMode::WordChar)
            .lines(3)
            .ellipsize(gtk4::pango::EllipsizeMode::End)
            .build(),
    );
    if let (Some(text), Some(css_class), Some(harness)) = (
        ticket.badge_text.as_deref(),
        ticket.badge_class,
        ticket.badge_harness.as_deref(),
    ) {
        let badge = harness::harness_badge(harness, text, 12, &[css_class]);
        badge.set_halign(gtk4::Align::End);
        badge.set_valign(gtk4::Align::Start);
        header.append(&badge);
    }
    card_box.append(&header);

    if !ticket.labels.is_empty() {
        let labels_row = wrap_row(6, 4);
        for label in &ticket.labels {
            labels_row.append(
                &gtk4::Label::builder()
                    .label(label)
                    .css_classes(["board-card-label"])
                    .halign(gtk4::Align::Start)
                    .ellipsize(gtk4::pango::EllipsizeMode::End)
                    .build(),
            );
        }
        card_box.append(&labels_row);
    }

    if let Some(footer) = card_footer(ticket) {
        card_box.append(&footer);
    }

    card_box
}

/// The text, CSS classes and tooltip of the agent state in a card's
/// bottom-right corner: "waiting on you" if it is, else the progress chip.
fn footer_state(card: &BoardCardKey) -> Option<(&str, Vec<&'static str>, Option<&str>)> {
    // A badge with no harness is "waiting on you"; a harness sits in the header.
    if let (Some(text), None) = (&card.badge_text, &card.badge_harness) {
        let classes = card.badge_class.into_iter().collect();
        return Some((text, classes, card.badge_tooltip.as_deref()));
    }
    let mut classes = vec!["board-card-progress"];
    classes.extend(card.progress_tone.map(|t| t.progress_class()));
    let text = card.progress_text.as_deref()?;
    Some((text, classes, card.progress_tooltip.as_deref()))
}

/// A card's bottom row: the project on the left, the agent's state on the
/// right. A state too long to sit beside the project goes on the next line.
fn card_footer(card: &BoardCardKey) -> Option<gtk4::Box> {
    let state = footer_state(card);
    if card.project_label.is_none() && state.is_none() {
        return None;
    }
    let footer = wrap_row(10, 4);
    if let Some(label) = card.project_label.as_deref() {
        footer.append(
            &gtk4::Label::builder()
                .label(label)
                .css_classes(["mono-tag", "board-card-project"])
                .halign(gtk4::Align::Start)
                .ellipsize(gtk4::pango::EllipsizeMode::End)
                .build(),
        );
    }
    if let Some((text, classes, tooltip)) = state {
        let label = gtk4::Label::builder()
            .label(text)
            .css_classes(classes)
            .halign(gtk4::Align::End)
            .ellipsize(gtk4::pango::EllipsizeMode::End)
            .build();
        label.set_tooltip_text(tooltip);
        footer.append(&label);
    }
    Some(footer)
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn live_updates_keep_real_gtk_scroll_and_focus() {
        if std::env::var_os("DISPLAY").is_none() && std::env::var_os("WAYLAND_DISPLAY").is_none() {
            let require_display = std::env::var_os("KANBAN_REQUIRE_DISPLAY")
                .is_some_and(|v| !v.is_empty() && v != "0");
            assert!(
                !require_display,
                "GTK scroll test requires a display (KANBAN_REQUIRE_DISPLAY is set, but DISPLAY and WAYLAND_DISPLAY are unset)"
            );
            eprintln!("GTK scroll test requires a display (run ./native/linux/scripts/test.sh)");
            return;
        }
        gtk4::test_synced(|| {
            fn settle() {
                let context = gtk4::glib::MainContext::default();
                let end = std::time::Instant::now() + std::time::Duration::from_millis(65);
                while std::time::Instant::now() < end {
                    while context.iteration(false) {}
                    std::thread::sleep(std::time::Duration::from_millis(2));
                }
            }

            let board = build_board_view();
            let window = gtk4::Window::builder()
                .default_width(520)
                .default_height(340)
                .child(&board.root)
                .build();
            let card = |id| BoardCardKey {
                board_id: 1,
                ticket_id: id,
                title: format!("Ticket {id}"),
                project_label: None,
                labels: Vec::new(),
                badge_text: None,
                badge_class: None,
                badge_tooltip: None,
                badge_harness: None,
                progress_text: Some("working 4m".into()),
                progress_tooltip: None,
                progress_tone: None,
                selected: false,
            };
            let mut key = BoardColumnKey {
                name: "Doing".into(),
                cards: (1..50).map(card).collect(),
            };
            let clicked = Rc::new(std::cell::Cell::new(None));
            let render = |key| {
                let clicked = clicked.clone();
                board.render(
                    vec![
                        BoardColumnKey {
                            name: "Ready".into(),
                            cards: Vec::new(),
                        },
                        key,
                        BoardColumnKey {
                            name: "Done".into(),
                            cards: Vec::new(),
                        },
                    ],
                    move |_, id| clicked.set(Some(id)),
                );
            };
            render(key.clone());
            window.present();
            settle();

            let (list, anchor, scroll) = {
                let cols = board.columns.borrow();
                let col = &cols["doing"];
                (
                    col.list.clone(),
                    col.buttons[&(1, 15)].1.clone(),
                    col.list.adjustment().expect("vertical adjustment"),
                )
            };
            let horizontal = board
                .root
                .first_child()
                .and_downcast::<gtk4::ScrolledWindow>()
                .expect("horizontal scroller")
                .hadjustment();
            horizontal.set_value(100.0);
            let x = horizontal.value();
            assert!(x > 0.0);
            let anchor_y = || f64::from(anchor.compute_bounds(&list).expect("allocated card").y());
            anchor.grab_focus();
            scroll.set_value(anchor_y() + 3.0);
            settle();
            let offset = anchor_y() - scroll.value();
            assert_eq!(offset, -3.0);
            let check = || {
                settle();
                assert_eq!(anchor_y() - scroll.value(), offset);
                let cols = board.columns.borrow();
                assert_eq!(cols["doing"].buttons[&(1, 15)].1, anchor);
                assert_eq!(cols["doing"].list, list);
                assert!(anchor.has_focus());
                assert_eq!(horizontal.value(), x);
            };

            key.cards[14].progress_text = Some("working 5m".into());
            render(key.clone());
            check();

            key.cards[0].title = "An edited ticket above the visible area".repeat(4);
            render(key.clone());
            check();

            key.cards.insert(0, card(50));
            render(key.clone());
            check();

            let moved = key.cards.remove(0);
            key.cards.push(moved);
            render(key.clone());
            check();

            anchor.emit_clicked();
            assert_eq!(clicked.get(), Some(15));
            key.cards
                .iter_mut()
                .find(|card| card.ticket_id == 15)
                .expect("selected card")
                .selected = true;
            render(key.clone());
            check();
            assert!(anchor.has_css_class("board-card-selected"));

            // Shrinking content above the viewport must not double-adjust
            // when GTK already clamped the scrollbar at the end of the list.
            scroll.set_value(scroll.upper() - scroll.page_size());
            settle();
            key.cards.remove(0);
            render(key);
            settle();
            assert_eq!(scroll.value(), scroll.upper() - scroll.page_size());
            window.close();
        });
    }

    #[test]
    fn footer_shows_waiting_or_progress_but_not_the_harness() {
        let mut card = BoardCardKey {
            board_id: 1,
            ticket_id: 2,
            title: "t".into(),
            project_label: None,
            labels: Vec::new(),
            badge_text: Some("claude".into()),
            badge_class: Some("ticket-flag-session"),
            badge_tooltip: None,
            badge_harness: Some("claude".into()),
            progress_text: None,
            progress_tooltip: None,
            progress_tone: None,
            selected: false,
        };
        assert_eq!(footer_state(&card), None);

        card.progress_text = Some("working 4m".into());
        assert_eq!(
            footer_state(&card),
            Some(("working 4m", vec!["board-card-progress"], None))
        );

        card.progress_text = None;
        card.badge_text = Some("waiting on you".into());
        card.badge_class = Some("ticket-flag-waiting");
        card.badge_harness = None;
        assert_eq!(
            footer_state(&card),
            Some(("waiting on you", vec!["ticket-flag-waiting"], None))
        );
    }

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
    fn untriaged_comes_before_backlog() {
        let a = board_state(
            1,
            &[(1, "Backlog", 1), (2, "Untriaged", 0), (3, "Ready", 2)],
            &[],
        );
        let names: Vec<String> = merge_columns(&[&a]).into_iter().map(|c| c.name).collect();
        assert_eq!(names, ["Untriaged", "Backlog", "Ready"]);
    }

    #[test]
    fn filters_by_label_and_reporter() {
        let a = board_state(
            1,
            &[(1, "Untriaged", 0), (2, "Backlog", 1)],
            &[(1, 1, "agent filed", 0), (2, 2, "user filed", 0)],
        );
        let mut a = a;
        a.tickets[0].labels = vec!["bug".into(), "performance".into()];
        a.tickets[0].reporter = "scout".into();
        a.tickets[1].reporter = "user".into();
        let staff = vec!["scout".to_string()];
        let keep = |t: &Ticket| ticket_matches_filters(t, "bug", "agent", &staff);
        let merged = merge_columns_where(&[&a], keep);
        assert_eq!(
            shape(&merged),
            vec![
                ("Untriaged".to_string(), vec!["agent filed".to_string()]),
                ("Backlog".to_string(), vec![]),
            ]
        );
        assert!(reporter_matches("user", "user", &staff));
        assert!(reporter_matches("director", "agent", &staff));
        assert!(reporter_matches("worker", "agent", &staff));
        assert!(reporter_matches("staff", "agent", &staff));
        assert!(reporter_matches("scout", "agent", &staff));
        assert!(reporter_matches("scout", "scout", &staff));
        assert!(!reporter_matches("scout", "user", &staff));
    }

    #[test]
    fn searches_title_body_slug_and_full_id() {
        let state = board_state(1, &[(1, "Backlog", 0)], &[(1014, 1, "Résumé card", 0)]);
        let mut ticket = state.tickets.into_iter().next().unwrap();
        ticket.body = "Refresh the Queue".into();
        ticket.slug = "board-task".into();
        for query in [
            " RÉSUMÉ ",
            "the QUEUE",
            "BOARD-TASK",
            "#1014",
            "1014",
            "",
            "   ",
        ] {
            assert!(ticket_matches_search(&ticket, query), "{query:?}");
        }
        for query in ["#101", "014", "#1015", "missing"] {
            assert!(!ticket_matches_search(&ticket, query), "{query:?}");
        }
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
