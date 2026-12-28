use super::anchored_list::{place_after, AnchoredList};
use crate::api::{Board, Column, Session, Ticket, TicketWait};
use crate::harness;
use crate::protocol::project_label;
use crate::ticket_view::{agent_state, AgentStateSession};
use crate::ui::widgets::{active_filter_count, filter_summary_label};
use crate::ui::{clear_box, sync_dropdown_model, OverviewTicketKey, SelectedTicket, StudioWindow};
use gtk4::prelude::*;
use std::cell::RefCell;
use std::collections::{HashMap, HashSet};
use std::rc::Rc;

pub const OVERVIEW_WIDTH: i32 = 360;

pub struct OverviewWidgets {
    pub root: gtk4::Box,
    pub filter_box: gtk4::Box,
    tickets_box: gtk4::Box,
    list: AnchoredList,
    rows: RefCell<HashMap<RowId, (Option<Row>, gtk4::Widget)>>,
}

#[derive(Clone, Copy, Hash, PartialEq, Eq)]
enum RowId {
    Empty,
    Board(i64),
    Column(i64, i64),
    Ticket(i64, i64),
}

#[derive(PartialEq, Eq)]
enum Row {
    Empty,
    Board(String),
    Column(String),
    Ticket(OverviewTicketKey),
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

/// Computes the colored mono status tag shown at the right edge of an overview
/// row. An idle agent carries its harness icon.
pub fn ticket_status_tag(
    col_name: &str,
    is_inbox_waiting: bool,
    session: Option<&Session>,
    wait: Option<&TicketWait>,
    harness: Option<&str>,
) -> Option<StatusTag> {
    let shown = agent_state(
        col_name,
        session.map(AgentStateSession::from),
        wait,
        is_inbox_waiting,
    )?;
    let harness = harness.filter(|_| !is_inbox_waiting && session.is_some());
    let icon = harness.filter(|_| shown.label == "idle");
    Some(StatusTag {
        label: shown.label.to_string(),
        css_class: shown.tone.flag_class(),
        tooltip: Some(match harness {
            Some(h) => format!("{} Harness: {h}", shown.reason),
            None => shown.reason,
        }),
        harness: icon.map(str::to_string),
    })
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

    let list = AnchoredList::new(&tickets_box);
    let tickets_scroll = gtk4::ScrolledWindow::builder()
        .vexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::Never)
        .child(&list)
        .build();

    root.append(&header);
    root.append(&tickets_scroll);

    OverviewWidgets {
        root,
        filter_box,
        tickets_box,
        list,
        rows: RefCell::default(),
    }
}

impl StudioWindow {
    pub(super) fn sync_dropdowns(&self) {
        let mut st = self.state.borrow_mut();
        let projects = st.project_boards();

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
            let projects = st.project_boards();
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

        let rows = {
            let st = self.state.borrow();
            let projects = st.project_boards();
            let waiting: HashSet<(i64, &str)> = st
                .inbox
                .iter()
                .map(|q| (q.board_id, q.slug.as_str()))
                .collect();
            let selected = st.selected_ticket.clone();

            let visible_boards: Vec<&Board> = projects
                .iter()
                .filter(|b| {
                    st.selected_project_filter
                        .map(|fid| b.id == fid)
                        .unwrap_or(true)
                })
                .collect();

            let mut out = Vec::new();
            for board in visible_boards {
                let label = project_label(board, st.director_board.as_ref()).to_uppercase();
                out.push((RowId::Board(board.id), Row::Board(label)));
                let Some(bs) = st.board_states.get(&board.id) else {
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

                    out.push((
                        RowId::Column(board.id, col.id),
                        Row::Column(format!("{}  {}", col.name, tickets.len())),
                    ));
                    for ticket in tickets {
                        let is_waiting = waiting.contains(&(board.id, ticket.slug.as_str()));
                        let sess = session_by_ticket.get(&ticket.id).copied();
                        let harness = sess.and_then(|s| bs.session_harness(s));
                        let tag = ticket_status_tag(
                            &col.name,
                            is_waiting,
                            sess,
                            ticket.progress.as_ref().and_then(|p| p.wait.as_ref()),
                            harness,
                        );
                        let is_selected = selected.as_ref()
                            == Some(&SelectedTicket {
                                board_id: board.id,
                                ticket_id: ticket.id,
                            });
                        out.push((
                            RowId::Ticket(board.id, ticket.id),
                            Row::Ticket(OverviewTicketKey {
                                board_id: board.id,
                                ticket_id: ticket.id,
                                title: ticket.title.clone(),
                                badge_label: tag.as_ref().map(|t| t.label.clone()),
                                badge_class: tag.as_ref().map(|t| t.css_class),
                                badge_tooltip: tag.as_ref().and_then(|t| t.tooltip.clone()),
                                badge_harness: tag.as_ref().and_then(|t| t.harness.clone()),
                                selected: is_selected,
                            }),
                        ));
                    }
                }
            }
            if out.is_empty() {
                out.push((RowId::Empty, Row::Empty));
            }
            out
        };

        let weak = Rc::downgrade(self);
        self.overview.render(rows, move |bid, tid| {
            if let Some(s) = weak.upgrade() {
                s.open_ticket(bid, tid, None);
            }
        });
    }
}

impl OverviewWidgets {
    pub(super) fn reset(&self) {
        clear_box(&self.tickets_box);
        self.rows.borrow_mut().clear();
    }

    fn render(&self, next: Vec<(RowId, Row)>, open: impl Fn(i64, i64) + Clone + 'static) {
        let mut rows = self.rows.borrow_mut();
        let mut child = self.tickets_box.first_child();
        if rows.len() == next.len()
            && next.iter().all(|(id, row)| {
                let Some((old, widget)) = rows.get(id) else {
                    return false;
                };
                if old.as_ref() != Some(row) || child.as_ref() != Some(widget) {
                    return false;
                }
                child = widget.next_sibling();
                true
            })
        {
            return;
        }
        let ids: HashSet<_> = next.iter().map(|(id, _)| *id).collect();
        let widgets: HashSet<_> = rows
            .iter()
            .filter(|(id, _)| ids.contains(id))
            .map(|(_, (_, widget))| widget)
            .collect();
        self.list.preserve(
            std::iter::successors(self.tickets_box.first_child(), |row| row.next_sibling())
                .filter(|widget| widgets.contains(widget)),
        );
        rows.retain(|id, (_, widget)| {
            if !ids.contains(id) {
                self.tickets_box.remove(widget);
                return false;
            }
            true
        });
        let mut previous = None;
        for (id, row) in next {
            let (old, widget) = rows.entry(id).or_insert_with(|| {
                let widget = match id {
                    RowId::Ticket(bid, tid) => {
                        let button = gtk4::Button::builder()
                            .focus_on_click(false)
                            .css_classes(["ticket-row"])
                            .build();
                        let open = open.clone();
                        button.connect_clicked(move |_| open(bid, tid));
                        button.upcast()
                    }
                    _ => {
                        let label = gtk4::Label::new(None);
                        match id {
                            RowId::Empty => {
                                label.add_css_class("text-dim");
                                label.add_css_class("mono");
                                label.set_margin_top(24);
                            }
                            RowId::Board(_) => label.add_css_class("board-group-header"),
                            RowId::Column(..) => label.add_css_class("column-group-header"),
                            RowId::Ticket(..) => unreachable!(),
                        }
                        if id != RowId::Empty {
                            label.set_halign(gtk4::Align::Start);
                        }
                        label.upcast()
                    }
                };
                (None, widget)
            });
            if old.as_ref() != Some(&row) {
                match &row {
                    Row::Ticket(ticket) => {
                        let Some(button) = widget.downcast_ref::<gtk4::Button>() else {
                            continue;
                        };
                        if let Some(Row::Ticket(old)) = old {
                            old.selected = ticket.selected;
                        }
                        if old.as_ref() != Some(&row) {
                            button.set_child(Some(&row_contents(ticket)));
                            button.set_tooltip_text(Some(&ticket.title));
                        }
                        if ticket.selected {
                            button.add_css_class("ticket-row-selected");
                        } else {
                            button.remove_css_class("ticket-row-selected");
                        }
                    }
                    _ => {
                        let title = match &row {
                            Row::Board(title) | Row::Column(title) => title,
                            _ => "No boards found.",
                        };
                        if let Some(label) = widget.downcast_ref::<gtk4::Label>() {
                            label.set_label(title);
                        }
                    }
                }
                *old = Some(row);
            }
            place_after(&self.tickets_box, widget, previous.as_ref());
            previous = Some(widget.clone());
        }
    }
}

fn row_contents(ticket: &OverviewTicketKey) -> gtk4::Box {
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

    if let (Some(label), Some(css_class)) = (ticket.badge_label.as_deref(), ticket.badge_class) {
        let badge: gtk4::Widget = match ticket.badge_harness.as_deref() {
            Some(harness) => harness::harness_badge(harness, label, 12, &[css_class]).upcast(),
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

    row_box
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
            started_at: None,
            pr_number: None,
            agent_exit_code: None,
            worktree_cleaned_at: None,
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
    fn status_tags_say_the_shared_agent_state() {
        let tag = |col, waiting, sess: Option<&Session>, harness| {
            ticket_status_tag(col, waiting, sess, None, harness).map(|t| (t.label, t.css_class))
        };
        let expect = |label: &str, class| Some((label.to_string(), class));

        let working = sess("working", "working", Some("claude"));
        assert_eq!(
            tag("Review", true, Some(&working), Some("claude")),
            expect("waiting on you", "ticket-flag-waiting")
        );
        assert_eq!(
            tag("Doing", false, Some(&working), Some("claude")),
            expect("working", "ticket-flag-working")
        );

        let idle = sess("idle", "", Some("claude"));
        let shown = ticket_status_tag("Doing", false, Some(&idle), None, Some("claude")).unwrap();
        assert_eq!(shown.label, "idle");
        assert_eq!(shown.harness.as_deref(), Some("claude"));

        let exited = sess("idle", "exited", None);
        assert_eq!(
            tag("Review", false, Some(&exited), None),
            expect("ready for review", "ticket-flag-review")
        );
        let mut crashed = exited;
        crashed.agent_exit_code = Some(2);
        assert_eq!(
            tag("Review", false, Some(&crashed), None),
            expect("crashed", "ticket-flag-stalled")
        );
        assert_eq!(tag("Backlog", false, None, None), None);
    }
}
