use super::board::ticket_matches_search;
use super::{DirectorTab, MainView, StudioWindow, TopView};
use crate::api::Ticket;
use crate::shortcuts::{self, Binding};
use gtk4::{gdk, gio, glib, pango, prelude::*};
use std::cell::RefCell;
use std::rc::Rc;

const ROW_HEIGHT: i32 = 38;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Command {
    Page(TopView),
    View(MainView),
    Panel(bool),
    DirectorPower(bool),
    Shortcut(&'static str),
    Board(i64),
}

const NAVIGATION: [(Command, &str); 6] = [
    (Command::View(MainView::Board), "Board view"),
    (Command::View(MainView::Ticket), "Ticket view"),
    (Command::Panel(false), "Open director panel"),
    (Command::Panel(true), "Open terminal panel"),
    (Command::DirectorPower(true), "Start director"),
    (Command::DirectorPower(false), "Stop director"),
];

fn navigation() -> impl Iterator<Item = (Command, String)> {
    TopView::PAGES
        .into_iter()
        .map(|(view, name)| (Command::Page(view), format!("Go to {name}")))
        .chain(
            NAVIGATION
                .into_iter()
                .map(|(target, name)| (target, name.into())),
        )
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Target {
    Command(Command),
    Ticket(i64, i64),
}

#[derive(Clone)]
struct ResultRow {
    label: String,
    hint: String,
    target: Target,
    available: bool,
}

impl ResultRow {
    fn command(cmd: Command, label: impl Into<String>, hint: String, available: bool) -> Self {
        Self {
            label: label.into(),
            hint,
            target: Target::Command(cmd),
            available,
        }
    }
}

fn fuzzy_score(text: &str, query: &str) -> Option<u32> {
    let text = text.to_lowercase();
    let mut score = 0;
    for token in query.split_whitespace() {
        // Same ranking as web: exact word, word prefix, substring, subsequence.
        if text.split_whitespace().any(|word| word == token) {
            continue;
        }
        if text.split_whitespace().any(|word| word.starts_with(token)) {
            score += 1;
        } else if text.contains(token) {
            score += 2;
        } else {
            let mut chars = text.chars();
            if !token
                .chars()
                .all(|ch| chars.any(|candidate| candidate == ch))
            {
                return None;
            }
            score += 3;
        }
    }
    Some(score)
}

fn rank(
    commands: Vec<ResultRow>,
    tickets: impl Iterator<Item = (i64, impl std::borrow::Borrow<Ticket>)>,
    input: &str,
) -> Vec<ResultRow> {
    let query = input.trim().to_lowercase();
    let id = query.strip_prefix('#').unwrap_or(&query);
    let id_query = !id.is_empty() && id.bytes().all(|c| c.is_ascii_digit());
    let mut commands: Vec<_> = commands
        .into_iter()
        .filter_map(|row| {
            let score = if row.target == Target::Command(Command::Shortcut("app.settings")) {
                fuzzy_score("Open Settings preferences", &query)?
            } else {
                fuzzy_score(&row.label, &query)?
            };
            Some((score, row))
        })
        .collect();
    commands.sort_by_key(|(score, _)| *score);
    let commands = commands.into_iter().map(|(_, row)| row);

    let mut matches: Vec<_> = tickets
        .filter_map(|(board, ticket)| {
            let ticket = ticket.borrow();
            (!query.is_empty()
                && ticket.archived_at.is_none()
                && ticket_matches_search(ticket, &query))
            .then(|| {
                (
                    ticket.id,
                    ResultRow {
                        label: ticket.title.clone(),
                        hint: format!("#{}", ticket.id),
                        target: Target::Ticket(board, ticket.id),
                        available: true,
                    },
                )
            })
        })
        .collect();
    matches.sort_by_key(|(tid, _)| (tid.to_string() != id, std::cmp::Reverse(*tid)));
    let tickets = matches.into_iter().map(|(_, row)| row);
    if id_query {
        tickets.chain(commands).collect()
    } else {
        commands.chain(tickets).collect()
    }
}

pub(super) struct PaletteWidgets {
    pub(super) backdrop: gtk4::Overlay,
    outside: gtk4::Button,
    entry: gtk4::Entry,
    list: gtk4::ListBox,
    scroll: gtk4::ScrolledWindow,
    results: RefCell<Vec<ResultRow>>,
    previous_focus: RefCell<glib::WeakRef<gtk4::Widget>>,
}

impl PaletteWidgets {
    pub(super) fn new() -> Self {
        let outside = gtk4::Button::builder()
            .focusable(false)
            .css_classes(["palette-backdrop"])
            .build();
        let backdrop = gtk4::Overlay::builder()
            .child(&outside)
            .visible(false)
            .build();
        let panel = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .halign(gtk4::Align::Center)
            .valign(gtk4::Align::Center)
            .width_request(520)
            .css_classes(["palette-panel"])
            .accessible_role(gtk4::AccessibleRole::Dialog)
            .build();
        panel.update_property(&[
            gtk4::accessible::Property::Label("Command palette"),
            gtk4::accessible::Property::Modal(true),
        ]);
        let entry = gtk4::Entry::builder()
            .placeholder_text("Search tickets and commands…")
            .css_classes(["palette-entry"])
            .build();
        entry.update_property(&[gtk4::accessible::Property::Label(
            "Search tickets and commands",
        )]);
        let list = gtk4::ListBox::builder()
            .selection_mode(gtk4::SelectionMode::Single)
            .css_classes(["palette-results"])
            .focusable(false)
            .build();
        list.update_property(&[gtk4::accessible::Property::Label("Results")]);
        let scroll = gtk4::ScrolledWindow::builder()
            .hscrollbar_policy(gtk4::PolicyType::Never)
            .max_content_height(320)
            .propagate_natural_height(true)
            .child(&list)
            .build();
        panel.append(&entry);
        panel.append(&scroll);
        backdrop.add_overlay(&panel);
        Self {
            backdrop,
            outside,
            entry,
            list,
            scroll,
            results: RefCell::new(Vec::new()),
            previous_focus: RefCell::new(glib::WeakRef::new()),
        }
    }

    fn select(&self, index: i32) {
        if let Some(row) = self.list.row_at_index(index) {
            self.list.select_row(Some(&row));
            let top = f64::from(index * ROW_HEIGHT);
            self.scroll
                .vadjustment()
                .clamp_page(top, top + f64::from(ROW_HEIGHT));
        }
    }
}

// Use the same readable notation as the shortcut list. A modifier is required
// to avoid hijacking typing and the palette cannot shadow an existing action.
fn parse_binding(raw: &str) -> Option<Binding> {
    use gdk::ModifierType as M;
    let mut parts = raw.split('+').map(str::trim);
    let key = parts.next_back()?;
    let mut mods = M::empty();
    for part in parts {
        let modifier = match part.to_ascii_lowercase().as_str() {
            "ctrl" => M::CONTROL_MASK,
            "alt" => M::ALT_MASK,
            "shift" => M::SHIFT_MASK,
            "meta" => M::META_MASK,
            _ => return None,
        };
        if mods.contains(modifier) {
            return None;
        }
        mods |= modifier;
    }
    // Keep choices within the same named keys used by the web binding editor.
    const KEYS: &str = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789";
    const NAMED: [&str; 14] = [
        "F1", "F2", "F3", "F4", "F5", "F6", "F7", "F8", "F9", "F10", "F11", "F12", "PageUp",
        "PageDown",
    ];
    let key = KEYS
        .as_bytes()
        .as_chunks::<1>()
        .0
        .iter()
        .filter_map(|ascii| std::str::from_utf8(ascii).ok())
        .chain(NAMED)
        .find(|name| name.eq_ignore_ascii_case(key))?;
    let binding = Binding::new(
        mods.contains(M::CONTROL_MASK),
        mods.contains(M::ALT_MASK),
        mods.contains(M::SHIFT_MASK),
        mods.contains(M::META_MASK),
        key,
    );
    if !(binding.ctrl || binding.alt || binding.meta)
        || shortcuts::ACTIONS
            .iter()
            .any(|a| a.id != "board.search" && a.binding == binding)
    {
        return None;
    }
    Some(binding)
}

impl StudioWindow {
    fn palette_binding(&self) -> Binding {
        let st = self.state.borrow();
        st.config
            .command_palette_binding
            .as_deref()
            .and_then(parse_binding)
            .unwrap_or(shortcuts::PALETTE_BINDING)
    }

    pub(super) fn wire_palette(self: &Rc<Self>) {
        let ctrl = gtk4::ShortcutController::new();
        ctrl.set_propagation_phase(gtk4::PropagationPhase::Capture);
        let action = gtk4::CallbackAction::new({
            let weak = Rc::downgrade(self);
            move |_, _| {
                if let Some(s) = weak.upgrade() {
                    if s.tab_board_btn.is_mapped()
                        && s.focus_kind() == shortcuts::FocusKind::Other
                        && !s.settings.backdrop.is_visible()
                        && !s.brief_editor_open()
                        && !s.form_modal.is_open()
                        && !s.progress.delete_modal.is_open()
                        && !s.palette.backdrop.is_visible()
                    {
                        s.show_palette();
                        return glib::Propagation::Stop;
                    }
                }
                glib::Propagation::Proceed
            }
        });
        let binding = self.palette_binding();
        let shortcut = gtk4::Shortcut::new(
            gtk4::ShortcutTrigger::parse_string(&binding.gtk_accel()),
            Some(action),
        );
        ctrl.add_shortcut(shortcut.clone());
        self.window.add_controller(ctrl);
        self.settings.palette_binding.set_text(&binding.label());
        self.settings.palette_binding.connect_activate({
            let weak = Rc::downgrade(self);
            move |entry| {
                let Some(s) = weak.upgrade() else { return };
                let raw = entry.text();
                let new = if raw.trim().is_empty() {
                    None
                } else if let Some(binding) = parse_binding(&raw) {
                    Some(binding.label())
                } else {
                    s.settings
                        .palette_binding_error
                        .set_label("Enter an unused shortcut, e.g. Ctrl+J.");
                    s.settings.palette_binding_error.set_visible(true);
                    return;
                };
                let mut config = s.state.borrow().config.clone();
                config.command_palette_binding = new;
                if let Err(error) = config.save() {
                    s.settings.palette_binding_error.set_label(&error);
                    s.settings.palette_binding_error.set_visible(true);
                    return;
                }
                s.state.borrow_mut().config = config;
                s.settings.palette_binding_error.set_visible(false);
                let binding = s.palette_binding();
                shortcut.set_trigger(gtk4::ShortcutTrigger::parse_string(&binding.gtk_accel()));
                entry.set_text(&binding.label());
            }
        });
        self.palette.outside.connect_clicked({
            let weak = Rc::downgrade(self);
            move |_| {
                if let Some(s) = weak.upgrade() {
                    s.close_palette();
                }
            }
        });
        self.palette.entry.connect_changed({
            let weak = Rc::downgrade(self);
            move |_| {
                if let Some(s) = weak.upgrade() {
                    s.render_palette();
                }
            }
        });
        self.palette.list.connect_row_activated({
            let weak = Rc::downgrade(self);
            move |_, row| {
                if let Some(s) = weak.upgrade() {
                    s.activate_palette_row(row.index());
                }
            }
        });
        let keys = gtk4::EventControllerKey::new();
        keys.set_propagation_phase(gtk4::PropagationPhase::Capture);
        keys.connect_key_pressed({
            let weak = Rc::downgrade(self);
            move |_, key, _, _| {
                let Some(s) = weak.upgrade() else {
                    return glib::Propagation::Proceed;
                };
                match key {
                    gdk::Key::Escape => s.close_palette(),
                    gdk::Key::Up | gdk::Key::Down => {
                        let count = s.palette.results.borrow().len() as i32;
                        if count > 0 {
                            let index = s.palette.list.selected_row().map_or(0, |row| row.index());
                            let step = if key == gdk::Key::Down { 1 } else { -1 };
                            s.palette.select((index + step).rem_euclid(count));
                        }
                    }
                    gdk::Key::Tab | gdk::Key::ISO_Left_Tab => {}
                    _ => return glib::Propagation::Proceed,
                }
                glib::Propagation::Stop
            }
        });
        self.palette.backdrop.add_controller(keys);
        self.palette.entry.connect_activate({
            let weak = Rc::downgrade(self);
            move |_| {
                if let Some(s) = weak.upgrade() {
                    if let Some(row) = s.palette.list.selected_row() {
                        s.activate_palette_row(row.index());
                    }
                }
            }
        });
    }

    fn set_palette_modal(&self, open: bool) {
        self.main_vbox.set_sensitive(!open);
        for name in shortcuts::ACTIONS.iter().filter_map(|a| a.action) {
            if let Some(action) = self
                .window
                .lookup_action(name)
                .and_downcast::<gio::SimpleAction>()
            {
                action.set_enabled(!open);
            }
        }
    }

    fn show_palette(&self) {
        self.palette
            .previous_focus
            .borrow()
            .set(gtk4::prelude::GtkWindowExt::focus(&self.window).as_ref());
        self.set_palette_modal(true);
        self.palette.backdrop.set_visible(true);
        self.palette.entry.set_text("");
        self.render_palette();
        self.palette.entry.grab_focus();
    }

    fn close_palette(&self) {
        self.palette.backdrop.set_visible(false);
        self.set_palette_modal(false);
        if let Some(focus) = self.palette.previous_focus.borrow().upgrade() {
            focus.grab_focus();
        }
    }

    pub(super) fn render_palette(&self) {
        if !self.palette.backdrop.is_visible() {
            return;
        }
        let binding = self.palette_binding();
        let rows = {
            let st = self.state.borrow();
            let has_director = st.director_board.is_some();
            let has_ticket = st.top_view == TopView::Board && st.selected_ticket.is_some();
            let commands = navigation().map(|(cmd, label)| {
                let available = match cmd {
                    Command::Panel(_) => has_director,
                    Command::DirectorPower(_) => has_director && !self.director_busy.get(),
                    _ => true,
                };
                ResultRow::command(cmd, label, String::new(), available)
            });
            let shortcuts = shortcuts::ACTIONS.iter().map(|action| {
                let available = match action.id {
                    "terminal.copy" | "terminal.paste" => false,
                    "ticket.archive" | "studio.closeTicket" | "studio.escape" | "tab.next"
                    | "tab.prev" => has_ticket,
                    "director.hide" | "director.fullscreen" => has_director,
                    _ => true,
                };
                let binding = if action.id == "board.search" {
                    binding
                } else {
                    action.binding
                };
                ResultRow::command(
                    Command::Shortcut(action.id),
                    action.label,
                    binding.label(),
                    available,
                )
            });
            let mut boards: Vec<_> = st.boards.iter().collect();
            boards.sort_by_key(|board| board.id);
            let commands_for_boards = boards.iter().map(|board| {
                ResultRow::command(
                    Command::Board(board.id),
                    format!("Switch to board: {}", board.name),
                    String::new(),
                    true,
                )
            });
            let tickets = boards
                .iter()
                .filter_map(|board| st.board_states.get(&board.id))
                .flat_map(|bs| bs.tickets.iter().map(move |t| (bs.board.id, t)));
            rank(
                commands
                    .chain(shortcuts)
                    .chain(commands_for_boards)
                    .collect(),
                tickets,
                &self.palette.entry.text(),
            )
        };
        let list = &self.palette.list;
        while let Some(row) = list.first_child() {
            list.remove(&row);
        }
        let empty = rows.is_empty();
        for item in &rows {
            let row = gtk4::ListBoxRow::builder()
                .focusable(false)
                .activatable(item.available)
                .build();
            let content = gtk4::Box::builder()
                .spacing(12)
                .height_request(ROW_HEIGHT)
                .css_classes(["palette-row"])
                .build();
            let label = gtk4::Label::builder()
                .label(&item.label)
                .ellipsize(pango::EllipsizeMode::End)
                .xalign(0.0)
                .hexpand(true)
                .build();
            if !item.available {
                label.add_css_class("text-dim");
            }
            content.append(&label);
            if !item.hint.is_empty() {
                content.append(
                    &gtk4::Label::builder()
                        .label(&item.hint)
                        .css_classes(["palette-hint"])
                        .build(),
                );
            }
            row.set_child(Some(&content));
            list.append(&row);
        }
        *self.palette.results.borrow_mut() = rows;
        if empty {
            list.set_placeholder(Some(
                &gtk4::Label::builder()
                    .label("No results")
                    .height_request(ROW_HEIGHT)
                    .xalign(0.0)
                    .css_classes(["palette-row", "text-secondary"])
                    .build(),
            ));
        }
        self.palette.scroll.vadjustment().set_value(0.0);
        self.palette.select(0);
    }

    fn activate_palette_row(self: &Rc<Self>, index: i32) {
        let target = self
            .palette
            .results
            .borrow()
            .get(index as usize)
            .filter(|r| r.available)
            .map(|r| r.target);
        let Some(target) = target else { return };
        if target == Target::Command(Command::Shortcut("board.search")) {
            self.palette.entry.set_text("");
            self.palette.entry.grab_focus();
            return;
        }
        self.close_palette();
        match target {
            Target::Ticket(board, ticket) => {
                self.set_top_view(TopView::Board);
                self.set_director_fullscreen(false);
                self.set_director_folded(false);
                self.open_ticket(board, ticket, None);
            }
            Target::Command(command) => match command {
                Command::Page(view) => self.set_top_view(view),
                Command::View(view) => {
                    self.set_top_view(TopView::Board);
                    self.set_main_view(view);
                }
                Command::Board(board) => self.set_project_filter(Some(board)),
                Command::Panel(shell) => {
                    self.set_top_view(TopView::Board);
                    self.set_director_folded(false);
                    self.set_director_tab(if shell {
                        DirectorTab::Terminal
                    } else {
                        DirectorTab::Director
                    });
                }
                Command::DirectorPower(true) => self.start_director(),
                Command::DirectorPower(false) => self.stop_director(),
                Command::Shortcut(id) => match id {
                    "studio.escape" => self.close_ticket(),
                    "ticket.create" | "director.hide" => {
                        self.set_top_view(TopView::Board);
                        self.activate_shortcut_action(id);
                    }
                    _ => self.activate_shortcut_action(id),
                },
            },
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn targets(query: &str) -> Vec<Target> {
        let commands = navigation()
            .map(|(cmd, label)| ResultRow::command(cmd, label, String::new(), true))
            .collect();
        let ticket = Ticket {
            id: 42,
            column_id: 1,
            title: "Progress notes".into(),
            body: "Keyboard shortcut".into(),
            slug: "weekly-update".into(),
            position: 0,
            archived_at: None,
            labels: vec![],
            reporter: String::new(),
            progress: None,
        };
        let mention = Ticket {
            id: 85,
            title: "See #42".into(),
            ..ticket.clone()
        };
        let archived = Ticket {
            id: 90,
            archived_at: Some(1),
            ..mention.clone()
        };
        rank(
            commands,
            [(1, ticket), (1, mention), (1, archived)].into_iter(),
            query,
        )
        .into_iter()
        .map(|r| r.target)
        .collect()
    }

    #[test]
    fn fuzzy_navigation_and_ticket_matching() {
        assert_eq!(
            targets(" PROG "),
            [
                Target::Command(Command::Page(TopView::Progress)),
                Target::Ticket(1, 42)
            ]
        );
        assert_eq!(
            targets("gtrsrch")[0],
            Target::Command(Command::Page(TopView::Research))
        );
        assert_eq!(
            targets(" #42 "),
            [Target::Ticket(1, 42), Target::Ticket(1, 85)]
        );
        assert_eq!(targets("42")[0], Target::Ticket(1, 42));
        for query in ["keyboard shortcut", "weekly-update"] {
            assert_eq!(
                targets(query),
                [Target::Ticket(1, 85), Target::Ticket(1, 42)]
            );
        }
        assert!(targets("xyzzy").is_empty());
        assert_eq!(targets("").len(), navigation().count());
    }

    #[test]
    fn palette_binding_can_change_but_does_not_shadow_another_shortcut() {
        assert_eq!(shortcuts::PALETTE_BINDING.label(), "Ctrl+K");
        assert_eq!(
            parse_binding(" ctrl + j ").map(Binding::label).as_deref(),
            Some("Ctrl+J")
        );
        assert!(parse_binding("Ctrl+Shift+P").is_none());
        assert!(parse_binding("N").is_none());
        assert!(parse_binding("Ctrl+Unknown").is_none());
    }
}
