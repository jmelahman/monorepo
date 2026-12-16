mod dialogs;
mod director;
mod overview;
mod terminal_prefs;
mod ticket;

use crate::api::{
    run_sse_stream, ApiClient, Board, BoardState, DirectorStatus, FileTicket, InboxItem,
    SseNotification,
};
use crate::config::{normalize_server_url, AppConfig, SUGGESTED_LOCAL_URL};
use crate::protocol::{director_boards, pick_director_board};
use dialogs::{
    build_offline_page, build_placeholder_page, build_settings_overlay, build_setup_page,
    OfflineWidgets, SettingsOverlay, SetupWidgets,
};
use director::{build_director_pane, DirectorWidgets};
use gtk4::gdk;
use gtk4::gio;
use gtk4::glib;
use gtk4::prelude::*;
use overview::{build_overview_pane, OverviewWidgets};
use std::cell::{Cell, RefCell};
use std::collections::HashMap;
use std::rc::Rc;
use std::time::Duration;
use ticket::{build_ticket_pane, TicketWidgets};
use tokio::runtime::Handle as TokioHandle;
use tokio::sync::mpsc;

#[derive(Clone, Debug, PartialEq, Eq)]
pub(super) struct SelectedTicket {
    pub board_id: i64,
    pub ticket_id: i64,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(super) enum TicketTab {
    Terminal,
    Info,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(super) enum TopView {
    Board,
    Progress,
    Labs,
}

pub(super) struct AppState {
    pub config: AppConfig,
    pub server_override: Option<String>,
    pub api: Option<ApiClient>,
    pub boards: Vec<Board>,
    pub board_states: HashMap<i64, BoardState>,
    pub director_board: Option<Board>,
    pub director_status: Option<DirectorStatus>,
    pub inbox: Vec<InboxItem>,
    pub selected_project_filter: Option<i64>,
    pub selected_ticket: Option<SelectedTicket>,
    pub selected_file_ticket: Option<FileTicket>,
    pub ticket_tab: TicketTab,
    pub top_view: TopView,
    pub director_folded: bool,
    pub sse_abort: Option<tokio::task::AbortHandle>,
    pub sse_board_ids: Vec<i64>,
}

pub struct StudioWindow {
    window: gtk4::ApplicationWindow,
    tokio: TokioHandle,
    state: RefCell<AppState>,

    // Top bar
    tab_board_btn: gtk4::Button,
    tab_progress_btn: gtk4::Button,
    tab_labs_btn: gtk4::Button,
    waiting_btn: gtk4::Button,
    settings_btn: gtk4::Button,

    // Top-level stack: "setup", "offline", "studio"
    root_stack: gtk4::Stack,
    // Studio view stack: "board", "progress", "labs"
    view_stack: gtk4::Stack,
    offline: OfflineWidgets,
    settings: SettingsOverlay,

    // Three-pane studio shell
    director: DirectorWidgets,
    overview: OverviewWidgets,
    ticket: TicketWidgets,

    // Sync guards & cached UI keys
    project_filter_ids: RefCell<Vec<Option<i64>>>,
    updating_filter: RefCell<bool>,
    director_board_ids: RefCell<Vec<i64>>,
    updating_director_dropdown: RefCell<bool>,
    director_busy: Cell<bool>,
    last_rendered_inbox: RefCell<(Option<i64>, Vec<InboxItem>)>,
}

impl StudioWindow {
    pub fn build(
        app: &gtk4::Application,
        tokio: TokioHandle,
        server_override: Option<String>,
    ) -> Rc<Self> {
        let config = AppConfig::load();

        let window = gtk4::ApplicationWindow::builder()
            .application(app)
            .title("Agentic Kanban")
            .default_width(1440)
            .default_height(900)
            .decorated(false)
            .build();

        // Custom flat black top bar (no AdwHeaderBar)
        let top_bar = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .spacing(22)
            .css_classes(["top-bar"])
            .build();

        let nav_box = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .spacing(22)
            .build();

        let tab_board_btn = gtk4::Button::builder()
            .label("STUDIO")
            .css_classes(["top-tab", "active"])
            .build();
        let tab_progress_btn = gtk4::Button::builder()
            .label("PROGRESS")
            .css_classes(["top-tab"])
            .build();
        let tab_labs_btn = gtk4::Button::builder()
            .label("LABS")
            .css_classes(["top-tab"])
            .build();

        nav_box.append(&tab_board_btn);
        nav_box.append(&tab_progress_btn);
        nav_box.append(&tab_labs_btn);

        let top_spacer = gtk4::Box::builder().hexpand(true).build();

        let right_box = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .spacing(20)
            .valign(gtk4::Align::Center)
            .build();

        let waiting_btn = gtk4::Button::builder()
            .label("Nothing waiting")
            .css_classes(["top-bar-btn", "top-bar-waiting-empty"])
            .build();
        let settings_btn = gtk4::Button::builder()
            .label("Settings")
            .css_classes(["top-bar-btn"])
            .tooltip_text("Settings (Ctrl+Shift+P)")
            .build();

        right_box.append(&waiting_btn);
        right_box.append(&settings_btn);

        top_bar.append(&nav_box);
        top_bar.append(&top_spacer);
        top_bar.append(&right_box);

        // Root stack: setup / offline / studio
        let root_stack = gtk4::Stack::builder()
            .transition_type(gtk4::StackTransitionType::None)
            .hexpand(true)
            .vexpand(true)
            .build();

        let setup = build_setup_page();
        let offline = build_offline_page();
        root_stack.add_named(&setup.root, Some("setup"));
        root_stack.add_named(&offline.root, Some("offline"));

        // Studio three-pane shell: Director (380px / 40px) | Overview (360px) | Ticket (flex)
        let director = build_director_pane(tokio.clone());
        let overview = build_overview_pane();
        let ticket = build_ticket_pane(tokio.clone());

        let board_shell = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .hexpand(true)
            .vexpand(true)
            .build();
        board_shell.append(&director.root);
        board_shell.append(&overview.root);
        board_shell.append(&ticket.root);

        let progress_page = build_placeholder_page(
            "Progress",
            "Camera timeline and version stills — coming soon.",
        );
        let labs_page = build_placeholder_page(
            "Labs",
            "Parameter tuning and side-by-side renders — coming soon.",
        );

        let view_stack = gtk4::Stack::builder()
            .transition_type(gtk4::StackTransitionType::None)
            .hexpand(true)
            .vexpand(true)
            .build();
        view_stack.add_named(&board_shell, Some("board"));
        view_stack.add_named(&progress_page, Some("progress"));
        view_stack.add_named(&labs_page, Some("labs"));
        view_stack.set_visible_child_name("board");

        root_stack.add_named(&view_stack, Some("studio"));

        let top_bar_handle = gtk4::WindowHandle::builder().child(&top_bar).build();

        let main_vbox = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .hexpand(true)
            .vexpand(true)
            .css_classes(["studio-root"])
            .build();
        main_vbox.append(&top_bar_handle);
        main_vbox.append(&root_stack);

        let settings = build_settings_overlay();

        let overlay = gtk4::Overlay::new();
        overlay.set_child(Some(&main_vbox));
        overlay.add_overlay(&settings.backdrop);
        overlay.add_css_class("studio-root");

        window.set_child(Some(&overlay));

        let initial_url = server_override
            .clone()
            .or_else(|| config.server_url.clone());

        let studio = Rc::new(Self {
            window,
            tokio,
            state: RefCell::new(AppState {
                config,
                server_override,
                api: None,
                boards: Vec::new(),
                board_states: HashMap::new(),
                director_board: None,
                director_status: None,
                inbox: Vec::new(),
                selected_project_filter: None,
                selected_ticket: None,
                selected_file_ticket: None,
                ticket_tab: TicketTab::Terminal,
                top_view: TopView::Board,
                director_folded: false,
                sse_abort: None,
                sse_board_ids: Vec::new(),
            }),
            tab_board_btn,
            tab_progress_btn,
            tab_labs_btn,
            waiting_btn,
            settings_btn,
            root_stack,
            view_stack,
            offline,
            settings,
            director,
            overview,
            ticket,
            project_filter_ids: RefCell::new(vec![None]),
            updating_filter: RefCell::new(false),
            director_board_ids: RefCell::new(Vec::new()),
            updating_director_dropdown: RefCell::new(false),
            director_busy: Cell::new(false),
            last_rendered_inbox: RefCell::new((None, Vec::new())),
        });

        studio.wire_actions(app);
        studio.wire_signals(setup);
        studio.build_terminal_section();
        studio.apply_terminal_settings();

        // Periodic light poll for director status & inbox (matches web's 4s poll).
        let weak_poll = Rc::downgrade(&studio);
        glib::timeout_add_local(Duration::from_secs(4), move || {
            let Some(s) = weak_poll.upgrade() else {
                return glib::ControlFlow::Break;
            };
            if s.root_stack.visible_child_name().as_deref() == Some("studio") {
                s.refresh_director_and_inbox();
            }
            glib::ControlFlow::Continue
        });

        if let Some(url) = initial_url {
            studio.connect_to_server(url, false);
        } else {
            studio.root_stack.set_visible_child_name("setup");
        }

        studio
    }

    pub fn present(&self) {
        self.window.present();
    }

    fn set_top_view(&self, view: TopView) {
        self.state.borrow_mut().top_view = view;
        for (btn, active) in [
            (&self.tab_board_btn, view == TopView::Board),
            (&self.tab_progress_btn, view == TopView::Progress),
            (&self.tab_labs_btn, view == TopView::Labs),
        ] {
            if active {
                btn.add_css_class("active");
            } else {
                btn.remove_css_class("active");
            }
        }
        let name = match view {
            TopView::Board => "board",
            TopView::Progress => "progress",
            TopView::Labs => "labs",
        };
        self.view_stack.set_visible_child_name(name);
    }

    pub(super) fn update_waiting_counter(&self, count: usize) {
        if count > 0 {
            self.waiting_btn.set_label(&format!("{count} waiting"));
            self.waiting_btn.add_css_class("top-bar-waiting");
            self.waiting_btn.remove_css_class("top-bar-waiting-empty");
            self.director.strip_count_label.set_text(&count.to_string());
            self.director.strip_count_label.set_visible(true);
        } else {
            self.waiting_btn.set_label("Nothing waiting");
            self.waiting_btn.remove_css_class("top-bar-waiting");
            self.waiting_btn.add_css_class("top-bar-waiting-empty");
            self.director.strip_count_label.set_text("");
            self.director.strip_count_label.set_visible(false);
        }
    }

    fn wire_actions(self: &Rc<Self>, app: &gtk4::Application) {
        // Preferences / Settings: Ctrl+Shift+P
        let act_prefs = gio::SimpleAction::new("preferences", None);
        {
            let weak = Rc::downgrade(self);
            act_prefs.connect_activate(move |_, _| {
                if let Some(s) = weak.upgrade() {
                    s.show_settings();
                }
            });
        }
        self.window.add_action(&act_prefs);
        app.set_accels_for_action("win.preferences", &["<Ctrl><Shift>P"]);

        // Close selected ticket: Ctrl+Shift+W
        let act_close = gio::SimpleAction::new("close-ticket", None);
        {
            let weak = Rc::downgrade(self);
            act_close.connect_activate(move |_, _| {
                if let Some(s) = weak.upgrade() {
                    s.close_ticket();
                }
            });
        }
        self.window.add_action(&act_close);
        app.set_accels_for_action("win.close-ticket", &["<Ctrl><Shift>W"]);

        // Refresh / reconnect: Ctrl+Shift+R
        let act_refresh = gio::SimpleAction::new("refresh", None);
        {
            let weak = Rc::downgrade(self);
            act_refresh.connect_activate(move |_, _| {
                if let Some(s) = weak.upgrade() {
                    s.refresh_all();
                }
            });
        }
        self.window.add_action(&act_refresh);
        app.set_accels_for_action("win.refresh", &["<Ctrl><Shift>R"]);

        // Open in browser
        let act_browser = gio::SimpleAction::new("open-browser", None);
        {
            let weak = Rc::downgrade(self);
            act_browser.connect_activate(move |_, _| {
                if let Some(s) = weak.upgrade() {
                    s.open_in_browser();
                }
            });
        }
        self.window.add_action(&act_browser);
    }

    fn wire_signals(self: &Rc<Self>, setup: SetupWidgets) {
        // Escape closes settings overlay
        let key_ctrl = gtk4::EventControllerKey::new();
        {
            let weak = Rc::downgrade(self);
            key_ctrl.connect_key_pressed(move |_, key, _, _| {
                if key == gdk::Key::Escape {
                    if let Some(s) = weak.upgrade() {
                        if s.settings.backdrop.is_visible() {
                            s.hide_settings();
                            return glib::Propagation::Stop;
                        }
                    }
                }
                glib::Propagation::Proceed
            });
        }
        self.window.add_controller(key_ctrl);

        // Top bar tabs
        for (btn, view) in [
            (&self.tab_board_btn, TopView::Board),
            (&self.tab_progress_btn, TopView::Progress),
            (&self.tab_labs_btn, TopView::Labs),
        ] {
            let weak = Rc::downgrade(self);
            btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.set_top_view(view);
                }
            });
        }

        // Waiting counter button: jump to Board, unfold Director, open first waiting ticket if any
        {
            let weak = Rc::downgrade(self);
            self.waiting_btn.connect_clicked(move |_| {
                let Some(s) = weak.upgrade() else { return };
                s.set_top_view(TopView::Board);
                s.set_director_folded(false);
                let first_slug = s.state.borrow().inbox.first().map(|i| i.slug.clone());
                if let Some(slug) = first_slug {
                    s.open_ticket_by_slug(&slug, TicketTab::Info);
                }
            });
        }

        // Settings button + overlay controls
        {
            let weak = Rc::downgrade(self);
            self.settings_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.show_settings();
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.settings.close_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.hide_settings();
                }
            });
        }
        let apply_settings = {
            let weak = Rc::downgrade(self);
            move || {
                let Some(s) = weak.upgrade() else { return };
                let raw = s.settings.server_entry.text().to_string();
                match normalize_server_url(&raw) {
                    Ok(url) => {
                        s.settings.error_label.set_visible(false);
                        s.hide_settings();
                        s.connect_to_server(url, true);
                    }
                    Err(msg) => {
                        s.settings.error_label.set_text(&msg);
                        s.settings.error_label.set_visible(true);
                    }
                }
            }
        };
        {
            let f = apply_settings.clone();
            self.settings.save_btn.connect_clicked(move |_| f());
        }
        self.settings
            .server_entry
            .connect_activate(move |_| apply_settings());

        // Setup connect button + Enter key
        let trigger_setup = {
            let weak = Rc::downgrade(self);
            let entry = setup.entry.clone();
            let err_lbl = setup.error_label.clone();
            move || {
                let raw = entry.text().to_string();
                match normalize_server_url(&raw) {
                    Ok(url) => {
                        err_lbl.set_visible(false);
                        if let Some(s) = weak.upgrade() {
                            s.connect_to_server(url, true);
                        }
                    }
                    Err(e) => {
                        err_lbl.set_text(&e);
                        err_lbl.set_visible(true);
                    }
                }
            }
        };
        {
            let f = trigger_setup.clone();
            setup.connect_btn.connect_clicked(move |_| f());
        }
        setup.entry.connect_activate(move |_| trigger_setup());

        // Director fold / unfold
        {
            let weak = Rc::downgrade(self);
            self.director.hide_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.set_director_folded(true);
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.director.strip_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.set_director_folded(false);
                }
            });
        }

        // Director composer: send line + CR into director PTY when connected
        {
            let weak = Rc::downgrade(self);
            self.director.composer_entry.connect_activate(move |entry| {
                let Some(s) = weak.upgrade() else { return };
                let text = entry.text().to_string();
                if text.trim().is_empty() {
                    return;
                }
                if s.director.terminal.send_input(&format!("{text}\r")) {
                    entry.set_text("");
                }
            });
        }

        // Project filter dropdown
        {
            let weak = Rc::downgrade(self);
            self.overview
                .project_filter_dropdown
                .connect_selected_notify(move |dd| {
                    let Some(s) = weak.upgrade() else { return };
                    if *s.updating_filter.borrow() {
                        return;
                    }
                    let idx = dd.selected() as usize;
                    let chosen = s.project_filter_ids.borrow().get(idx).copied().flatten();
                    s.state.borrow_mut().selected_project_filter = chosen;
                    s.render_tickets_list();
                });
        }

        // Director board dropdown
        {
            let weak = Rc::downgrade(self);
            self.director
                .board_dropdown
                .connect_selected_notify(move |dd| {
                    let Some(s) = weak.upgrade() else { return };
                    if *s.updating_director_dropdown.borrow() {
                        return;
                    }
                    let idx = dd.selected() as usize;
                    let Some(&board_id) = s.director_board_ids.borrow().get(idx) else {
                        return;
                    };
                    {
                        let mut st = s.state.borrow_mut();
                        st.config.chosen_director_board_id = Some(board_id);
                        if st.server_override.is_none() {
                            let _ = st.config.save();
                        }
                    }
                    s.director.terminal.disconnect();
                    s.refresh_all();
                });
        }

        // Director start / resume / pause buttons
        {
            let weak = Rc::downgrade(self);
            self.director.start_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.start_director();
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.director.stopped_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.start_director();
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.director.pause_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.pause_director();
                }
            });
        }

        // Ticket tab switcher
        {
            let weak = Rc::downgrade(self);
            self.ticket.tab_terminal_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.state.borrow_mut().ticket_tab = TicketTab::Terminal;
                    s.sync_ticket_view(true);
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.ticket.tab_info_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.state.borrow_mut().ticket_tab = TicketTab::Info;
                    s.sync_ticket_view(false);
                }
            });
        }
    }

    fn active_server_url(&self) -> Option<String> {
        let st = self.state.borrow();
        st.server_override
            .clone()
            .or_else(|| st.config.server_url.clone())
    }

    fn show_settings(&self) {
        let current = self
            .active_server_url()
            .unwrap_or_else(|| SUGGESTED_LOCAL_URL.to_string());
        self.settings.server_entry.set_text(&current);
        self.settings.error_label.set_visible(false);
        self.settings.backdrop.set_visible(true);
        self.settings.server_entry.grab_focus();
    }

    fn hide_settings(&self) {
        self.settings.backdrop.set_visible(false);
    }

    fn connect_to_server(self: &Rc<Self>, url: String, persist: bool) {
        let normalized = match normalize_server_url(&url) {
            Ok(u) => u,
            Err(e) => {
                self.show_offline(&url, &e);
                return;
            }
        };
        let api = match ApiClient::new(normalized.clone()) {
            Ok(c) => c,
            Err(e) => {
                self.show_offline(&normalized, &e);
                return;
            }
        };

        {
            let mut st = self.state.borrow_mut();
            st.api = Some(api);
            if persist {
                st.server_override = None;
                st.config.server_url = Some(normalized.clone());
                let _ = st.config.save();
            }
            if let Some(handle) = st.sse_abort.take() {
                handle.abort();
            }
            st.sse_board_ids.clear();
        }
        self.director.terminal.disconnect();
        self.ticket.terminal.disconnect();
        self.refresh_all();
    }

    fn show_offline(&self, url: &str, reason: &str) {
        self.offline
            .desc_label
            .set_text(&format!("{url}\n{reason}"));
        self.root_stack.set_visible_child_name("offline");
    }

    fn open_in_browser(&self) {
        let Some(base) = self.active_server_url() else {
            return;
        };
        let launcher = gtk4::UriLauncher::new(&base);
        launcher.launch(Some(&self.window), gio::Cancellable::NONE, |_| {});
    }

    fn refresh_all(self: &Rc<Self>) {
        let Some(api) = self.state.borrow().api.clone() else {
            self.root_stack.set_visible_child_name("setup");
            return;
        };
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);

        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move {
                    api.health().await?;
                    let boards = api.list_boards().await?;
                    let mut states = HashMap::new();
                    for b in &boards {
                        if let Ok(st) = api.board_state(b.id).await {
                            states.insert(b.id, st);
                        }
                    }
                    Ok::<(Vec<Board>, HashMap<i64, BoardState>), String>((boards, states))
                })
                .await;

            let Some(s) = weak.upgrade() else { return };
            match res {
                Ok(Ok((boards, states))) => {
                    let chosen = s.state.borrow().config.chosen_director_board_id;
                    let dirs = director_boards(&boards);
                    let picked = pick_director_board(&dirs, chosen);
                    let board_ids: Vec<i64> = boards.iter().map(|b| b.id).collect();
                    {
                        let mut st = s.state.borrow_mut();
                        st.boards = boards;
                        st.board_states = states;
                        st.director_board = picked;
                    }
                    s.root_stack.set_visible_child_name("studio");
                    s.sync_dropdowns();
                    s.render_tickets_list();
                    s.ensure_sse(board_ids);
                    s.refresh_director_and_inbox();
                    s.sync_ticket_view(false);
                }
                Ok(Err(err)) => {
                    let url = s.active_server_url().unwrap_or_default();
                    s.show_offline(&url, &err);
                }
                Err(err) => {
                    let url = s.active_server_url().unwrap_or_default();
                    s.show_offline(&url, &err.to_string());
                }
            }
        });
    }

    fn ensure_sse(self: &Rc<Self>, board_ids: Vec<i64>) {
        if board_ids.is_empty() {
            return;
        }
        let base_url = {
            let st = self.state.borrow();
            if st.sse_board_ids == board_ids && st.sse_abort.is_some() {
                return;
            }
            let Some(api) = st.api.as_ref() else { return };
            api.base_url().to_string()
        };

        let (tx, mut rx) = mpsc::unbounded_channel();
        let ids_clone = board_ids.clone();
        let join = self.tokio.spawn(async move {
            run_sse_stream(base_url, ids_clone, tx).await;
        });

        {
            let mut st = self.state.borrow_mut();
            if let Some(old) = st.sse_abort.take() {
                old.abort();
            }
            st.sse_abort = Some(join.abort_handle());
            st.sse_board_ids = board_ids;
        }

        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            while let Some(note) = rx.recv().await {
                let Some(s) = weak.upgrade() else { break };
                match note {
                    SseNotification::Connected => {}
                    SseNotification::Event(ev) => {
                        if ev.board_id > 0 {
                            s.refresh_single_board(ev.board_id);
                        }
                        if ev.event_type == "director_updated" {
                            s.refresh_director_and_inbox();
                        }
                    }
                    SseNotification::Disconnected => {}
                }
            }
        });
    }

    pub(super) fn refresh_single_board(self: &Rc<Self>, board_id: i64) {
        let Some(api) = self.state.borrow().api.clone() else {
            return;
        };
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.board_state(board_id).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            if let Ok(Ok(bs)) = res {
                s.state.borrow_mut().board_states.insert(board_id, bs);
                s.render_tickets_list();
                s.sync_ticket_view(false);
            }
        });
    }

    pub(super) fn refresh_director_and_inbox(self: &Rc<Self>) {
        let (api, dir_id) = {
            let st = self.state.borrow();
            let Some(api) = st.api.clone() else { return };
            let Some(dir) = st.director_board.as_ref() else {
                return;
            };
            (api, dir.id)
        };
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);

        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move {
                    let status = api.director_status(dir_id).await;
                    let inbox = api.inbox(dir_id).await.unwrap_or_default();
                    (status, inbox)
                })
                .await;
            let Some(s) = weak.upgrade() else { return };
            if let Ok((status_res, inbox)) = res {
                {
                    let mut st = s.state.borrow_mut();
                    if let Ok(status) = status_res {
                        st.director_status = Some(status);
                    }
                    st.inbox = inbox;
                }
                s.render_director();
                s.render_tickets_list();
            }
        });
    }
}

pub(super) fn clear_box(container: &gtk4::Box) {
    while let Some(child) = container.first_child() {
        container.remove(&child);
    }
}
