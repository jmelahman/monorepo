use crate::api::{
    run_sse_stream, ApiClient, Board, BoardState, DirectorStatus, FileTicket, InboxItem, Session,
    SseNotification, Ticket,
};
use crate::config::{normalize_server_url, AppConfig, SUGGESTED_LOCAL_URL, SUGGESTED_TAILNET_URL};
use crate::protocol::{director_boards, pick_director_board, project_boards_for, project_label};
use crate::terminal::PtyTerminalWidget;
use gtk4::gio;
use gtk4::glib;
use gtk4::prelude::*;
use libadwaita as adw;
use libadwaita::prelude::*;
use std::cell::{Cell, RefCell};
use std::collections::{HashMap, HashSet};
use std::rc::Rc;
use std::time::Duration;
use tokio::runtime::Handle as TokioHandle;
use tokio::sync::mpsc;

#[derive(Clone, Debug, PartialEq, Eq)]
struct SelectedTicket {
    board_id: i64,
    ticket_id: i64,
}

struct AppState {
    config: AppConfig,
    server_override: Option<String>,
    api: Option<ApiClient>,
    boards: Vec<Board>,
    board_states: HashMap<i64, BoardState>,
    director_board: Option<Board>,
    director_status: Option<DirectorStatus>,
    inbox: Vec<InboxItem>,
    selected_project_filter: Option<i64>,
    selected_ticket: Option<SelectedTicket>,
    selected_file_ticket: Option<FileTicket>,
    ticket_tab: TicketTab,
    sse_abort: Option<tokio::task::AbortHandle>,
    sse_board_ids: Vec<i64>,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum TicketTab {
    Terminal,
    Info,
}

pub struct StudioWindow {
    window: adw::ApplicationWindow,
    tokio: TokioHandle,
    state: RefCell<AppState>,

    // Top-level stack: "setup", "offline", "studio"
    root_stack: gtk4::Stack,
    subtitle_label: gtk4::Label,
    offline_page: adw::StatusPage,

    // Left sidebar
    project_filter_dropdown: gtk4::DropDown,
    project_filter_ids: RefCell<Vec<Option<i64>>>,
    updating_filter: RefCell<bool>,
    tickets_box: gtk4::Box,

    // Centre director pane
    director_board_dropdown: gtk4::DropDown,
    director_board_ids: RefCell<Vec<i64>>,
    updating_director_dropdown: RefCell<bool>,
    director_agent_badge: gtk4::Label,
    director_status_badge: gtk4::Label,
    director_workers_badge: gtk4::Label,
    director_start_btn: gtk4::Button,
    director_pause_btn: gtk4::Button,
    director_stopped_btn: gtk4::Button,
    director_busy: Cell<bool>,
    needs_you_frame: gtk4::Box,
    needs_you_count: gtk4::Label,
    needs_you_list: gtk4::Box,
    last_rendered_inbox: RefCell<(Option<i64>, Vec<InboxItem>)>,
    director_body_stack: gtk4::Stack,
    director_stopped_page: adw::StatusPage,
    director_terminal: Rc<PtyTerminalWidget>,

    // Right ticket pane
    outer_paned: gtk4::Paned,
    inner_paned: gtk4::Paned,
    ticket_pane: gtk4::Box,
    ticket_title_label: gtk4::Label,
    ticket_meta_label: gtk4::Label,
    ticket_tab_terminal_btn: gtk4::ToggleButton,
    ticket_tab_info_btn: gtk4::ToggleButton,
    ticket_body_stack: gtk4::Stack,
    ticket_terminal_status: adw::StatusPage,
    ticket_terminal: Rc<PtyTerminalWidget>,
    ticket_info_box: gtk4::Box,
}

impl StudioWindow {
    pub fn build(
        app: &adw::Application,
        tokio: TokioHandle,
        server_override: Option<String>,
    ) -> Rc<Self> {
        let config = AppConfig::load();

        let window = adw::ApplicationWindow::builder()
            .application(app)
            .title("Agentic Kanban")
            .default_width(1440)
            .default_height(900)
            .build();

        // HeaderBar
        let title_widget = adw::WindowTitle::new("Agentic Kanban", "");
        let subtitle_label = gtk4::Label::builder()
            .label("")
            .css_classes(["dim-label", "caption"])
            .build();

        let refresh_btn = gtk4::Button::builder()
            .icon_name("view-refresh-symbolic")
            .tooltip_text("Refresh (Ctrl+Shift+R)")
            .action_name("win.refresh")
            .build();

        let browser_btn = gtk4::Button::builder()
            .icon_name("web-browser-symbolic")
            .tooltip_text("Open stills, labs, and progress in browser")
            .action_name("win.open-browser")
            .build();

        let prefs_btn = gtk4::Button::builder()
            .icon_name("preferences-system-symbolic")
            .tooltip_text("Preferences (Ctrl+Shift+P)")
            .action_name("win.preferences")
            .build();

        let header = adw::HeaderBar::new();
        header.set_title_widget(Some(&title_widget));
        header.pack_start(&subtitle_label);
        header.pack_end(&prefs_btn);
        header.pack_end(&browser_btn);
        header.pack_end(&refresh_btn);

        let root_stack = gtk4::Stack::builder()
            .transition_type(gtk4::StackTransitionType::Crossfade)
            .hexpand(true)
            .vexpand(true)
            .build();

        // 1. Setup page (first run)
        let setup_page = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .halign(gtk4::Align::Center)
            .valign(gtk4::Align::Center)
            .spacing(16)
            .margin_start(32)
            .margin_end(32)
            .width_request(460)
            .build();

        let setup_status = adw::StatusPage::builder()
            .icon_name("network-server-symbolic")
            .title("Connect to Agentic Kanban")
            .description("Enter your kanban server URL to get started.")
            .build();

        let setup_entry = gtk4::Entry::builder()
            .placeholder_text(SUGGESTED_LOCAL_URL)
            .text(SUGGESTED_LOCAL_URL)
            .hexpand(true)
            .build();

        let setup_error = gtk4::Label::builder()
            .css_classes(["error", "caption"])
            .visible(false)
            .halign(gtk4::Align::Start)
            .build();

        let suggestions_box = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .spacing(8)
            .build();
        let local_chip = gtk4::Button::with_label("Local (127.0.0.1:7474)");
        let tailnet_chip = gtk4::Button::with_label("Tailnet (amber…:8443)");
        {
            let entry = setup_entry.clone();
            local_chip.connect_clicked(move |_| entry.set_text(SUGGESTED_LOCAL_URL));
        }
        {
            let entry = setup_entry.clone();
            tailnet_chip.connect_clicked(move |_| entry.set_text(SUGGESTED_TAILNET_URL));
        }
        suggestions_box.append(&local_chip);
        suggestions_box.append(&tailnet_chip);

        let connect_btn = gtk4::Button::builder()
            .label("Connect")
            .css_classes(["suggested-action", "pill"])
            .halign(gtk4::Align::Center)
            .build();

        setup_page.append(&setup_status);
        setup_page.append(&setup_entry);
        setup_page.append(&suggestions_box);
        setup_page.append(&setup_error);
        setup_page.append(&connect_btn);
        root_stack.add_named(&setup_page, Some("setup"));

        // 2. Offline page
        let offline_actions = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .spacing(12)
            .halign(gtk4::Align::Center)
            .build();
        let retry_btn = gtk4::Button::builder()
            .label("Retry")
            .css_classes(["suggested-action", "pill"])
            .action_name("win.refresh")
            .build();
        let change_server_btn = gtk4::Button::builder()
            .label("Change Server…")
            .css_classes(["pill"])
            .action_name("win.preferences")
            .build();
        offline_actions.append(&retry_btn);
        offline_actions.append(&change_server_btn);

        let offline_page = adw::StatusPage::builder()
            .icon_name("network-offline-symbolic")
            .title("Server Unreachable")
            .description("Could not connect to the kanban server.")
            .child(&offline_actions)
            .build();
        root_stack.add_named(&offline_page, Some("offline"));

        // 3. Studio 3-pane workspace
        // Left: tickets sidebar
        let left_pane = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .width_request(260)
            .css_classes(["sidebar-pane"])
            .build();

        let filter_bar = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .spacing(8)
            .margin_top(8)
            .margin_bottom(8)
            .margin_start(10)
            .margin_end(10)
            .build();
        let filter_label = gtk4::Label::builder()
            .label("Tickets")
            .css_classes(["heading"])
            .halign(gtk4::Align::Start)
            .build();
        let project_filter_dropdown = gtk4::DropDown::from_strings(&["All projects"]);
        project_filter_dropdown.set_hexpand(true);
        filter_bar.append(&filter_label);
        filter_bar.append(&project_filter_dropdown);

        let tickets_box = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .spacing(10)
            .margin_top(6)
            .margin_bottom(12)
            .margin_start(8)
            .margin_end(8)
            .build();
        let tickets_scroll = gtk4::ScrolledWindow::builder()
            .vexpand(true)
            .hscrollbar_policy(gtk4::PolicyType::Never)
            .child(&tickets_box)
            .build();

        left_pane.append(&filter_bar);
        left_pane.append(&gtk4::Separator::new(gtk4::Orientation::Horizontal));
        left_pane.append(&tickets_scroll);

        // Centre: director pane
        let centre_pane = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .hexpand(true)
            .vexpand(true)
            .build();

        let director_header = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .spacing(8)
            .margin_top(8)
            .margin_bottom(8)
            .margin_start(12)
            .margin_end(12)
            .build();

        let dir_title_lbl = gtk4::Label::builder()
            .label("Director")
            .css_classes(["heading"])
            .build();
        let director_board_dropdown = gtk4::DropDown::from_strings(&["No board"]);
        let director_agent_badge = gtk4::Label::builder()
            .label("agy")
            .css_classes(["status-pill", "agent-pill"])
            .tooltip_text("Director agent: agy")
            .build();
        let director_status_badge = gtk4::Label::builder()
            .label("Stopped")
            .css_classes(["status-pill", "status-stopped"])
            .build();
        let director_workers_badge = gtk4::Label::builder()
            .label("")
            .css_classes(["status-pill", "dim-label"])
            .visible(false)
            .build();
        let spacer = gtk4::Box::builder().hexpand(true).build();
        let director_start_btn = gtk4::Button::builder()
            .label("Start")
            .css_classes(["suggested-action"])
            .build();
        let director_pause_btn = gtk4::Button::builder().label("Pause").build();

        director_header.append(&dir_title_lbl);
        director_header.append(&director_board_dropdown);
        director_header.append(&director_agent_badge);
        director_header.append(&director_status_badge);
        director_header.append(&director_workers_badge);
        director_header.append(&spacer);
        director_header.append(&director_start_btn);
        director_header.append(&director_pause_btn);

        // Needs you inbox section
        let needs_you_frame = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .visible(false)
            .css_classes(["needs-you-section"])
            .build();
        let needs_you_hdr = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .spacing(8)
            .margin_top(6)
            .margin_bottom(6)
            .margin_start(12)
            .margin_end(12)
            .build();
        let needs_you_lbl = gtk4::Label::builder()
            .label("NEEDS YOU")
            .css_classes(["caption-heading", "accent-text"])
            .build();
        let needs_you_count = gtk4::Label::builder()
            .label("0")
            .css_classes(["status-pill", "accent-pill"])
            .build();
        needs_you_hdr.append(&needs_you_lbl);
        needs_you_hdr.append(&needs_you_count);

        let needs_you_list = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .spacing(8)
            .margin_bottom(8)
            .margin_start(12)
            .margin_end(12)
            .build();
        let needs_you_scroll = gtk4::ScrolledWindow::builder()
            .max_content_height(240)
            .propagate_natural_height(true)
            .hscrollbar_policy(gtk4::PolicyType::Never)
            .child(&needs_you_list)
            .build();

        needs_you_frame.append(&needs_you_hdr);
        needs_you_frame.append(&needs_you_scroll);
        needs_you_frame.append(&gtk4::Separator::new(gtk4::Orientation::Horizontal));

        // Director body: VTE terminal or stopped status page
        let director_terminal = PtyTerminalWidget::new(tokio.clone());
        let director_stopped_btn = gtk4::Button::builder()
            .label("Start Director")
            .css_classes(["suggested-action", "pill"])
            .halign(gtk4::Align::Center)
            .build();
        let director_stopped_page = adw::StatusPage::builder()
            .icon_name("utilities-terminal-symbolic")
            .title("Director is stopped")
            .description("Start the director to attach to its terminal here.")
            .child(&director_stopped_btn)
            .build();

        let director_body_stack = gtk4::Stack::builder().hexpand(true).vexpand(true).build();
        director_body_stack.add_named(director_terminal.widget(), Some("terminal"));
        director_body_stack.add_named(&director_stopped_page, Some("stopped"));
        director_body_stack.set_visible_child_name("stopped");

        centre_pane.append(&director_header);
        centre_pane.append(&gtk4::Separator::new(gtk4::Orientation::Horizontal));
        centre_pane.append(&needs_you_frame);
        centre_pane.append(&director_body_stack);

        // Right: closable selected ticket pane
        let ticket_pane = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .width_request(360)
            .visible(false)
            .build();

        let ticket_header = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .spacing(8)
            .margin_top(8)
            .margin_bottom(8)
            .margin_start(12)
            .margin_end(8)
            .build();

        let ticket_titles = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .hexpand(true)
            .build();
        let ticket_title_label = gtk4::Label::builder()
            .label("")
            .css_classes(["heading"])
            .halign(gtk4::Align::Start)
            .ellipsize(gtk4::pango::EllipsizeMode::End)
            .build();
        let ticket_meta_label = gtk4::Label::builder()
            .label("")
            .css_classes(["dim-label", "caption"])
            .halign(gtk4::Align::Start)
            .ellipsize(gtk4::pango::EllipsizeMode::End)
            .build();
        ticket_titles.append(&ticket_title_label);
        ticket_titles.append(&ticket_meta_label);

        let tab_box = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .css_classes(["linked"])
            .build();
        let ticket_tab_terminal_btn = gtk4::ToggleButton::builder()
            .label("Terminal")
            .active(true)
            .build();
        let ticket_tab_info_btn = gtk4::ToggleButton::builder()
            .label("Info")
            .group(&ticket_tab_terminal_btn)
            .build();
        tab_box.append(&ticket_tab_terminal_btn);
        tab_box.append(&ticket_tab_info_btn);

        let ticket_browser_btn = gtk4::Button::builder()
            .icon_name("web-browser-symbolic")
            .tooltip_text("Open stills, labs, and progress in browser")
            .action_name("win.open-browser")
            .build();
        let ticket_close_btn = gtk4::Button::builder()
            .icon_name("window-close-symbolic")
            .tooltip_text("Close ticket (Ctrl+Shift+W)")
            .action_name("win.close-ticket")
            .build();

        ticket_header.append(&ticket_titles);
        ticket_header.append(&tab_box);
        ticket_header.append(&ticket_browser_btn);
        ticket_header.append(&ticket_close_btn);

        let ticket_terminal = PtyTerminalWidget::new(tokio.clone());
        let ticket_terminal_status = adw::StatusPage::builder()
            .icon_name("system-run-symbolic")
            .title("Starting session…")
            .description("Preparing the ticket's agent terminal.")
            .build();

        let ticket_info_box = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .spacing(12)
            .margin_top(12)
            .margin_bottom(16)
            .margin_start(14)
            .margin_end(14)
            .build();
        let ticket_info_scroll = gtk4::ScrolledWindow::builder()
            .vexpand(true)
            .hscrollbar_policy(gtk4::PolicyType::Never)
            .child(&ticket_info_box)
            .build();

        let ticket_body_stack = gtk4::Stack::builder().hexpand(true).vexpand(true).build();
        ticket_body_stack.add_named(ticket_terminal.widget(), Some("terminal"));
        ticket_body_stack.add_named(&ticket_terminal_status, Some("starting"));
        ticket_body_stack.add_named(&ticket_info_scroll, Some("info"));

        ticket_pane.append(&ticket_header);
        ticket_pane.append(&gtk4::Separator::new(gtk4::Orientation::Horizontal));
        ticket_pane.append(&ticket_body_stack);

        // Nested paned: left | (centre | right)
        let inner_paned = gtk4::Paned::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .start_child(&centre_pane)
            .end_child(&ticket_pane)
            .resize_start_child(true)
            .resize_end_child(false)
            .shrink_start_child(false)
            .shrink_end_child(false)
            .position(640)
            .build();

        let outer_paned = gtk4::Paned::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .start_child(&left_pane)
            .end_child(&inner_paned)
            .resize_start_child(false)
            .resize_end_child(true)
            .shrink_start_child(false)
            .shrink_end_child(false)
            .position(300)
            .build();

        root_stack.add_named(&outer_paned, Some("studio"));

        let toolbar_view = adw::ToolbarView::new();
        toolbar_view.add_top_bar(&header);
        toolbar_view.set_content(Some(&root_stack));
        window.set_content(Some(&toolbar_view));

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
                sse_abort: None,
                sse_board_ids: Vec::new(),
            }),
            root_stack,
            subtitle_label,
            offline_page,
            project_filter_dropdown,
            project_filter_ids: RefCell::new(vec![None]),
            updating_filter: RefCell::new(false),
            tickets_box,
            director_board_dropdown,
            director_board_ids: RefCell::new(Vec::new()),
            updating_director_dropdown: RefCell::new(false),
            director_agent_badge,
            director_status_badge,
            director_workers_badge,
            director_start_btn,
            director_pause_btn,
            director_stopped_btn: director_stopped_btn.clone(),
            director_busy: Cell::new(false),
            needs_you_frame,
            needs_you_count,
            needs_you_list,
            last_rendered_inbox: RefCell::new((None, Vec::new())),
            director_body_stack,
            director_stopped_page,
            director_terminal,
            outer_paned,
            inner_paned,
            ticket_pane,
            ticket_title_label,
            ticket_meta_label,
            ticket_tab_terminal_btn,
            ticket_tab_info_btn,
            ticket_body_stack,
            ticket_terminal_status,
            ticket_terminal,
            ticket_info_box,
        });

        studio.wire_actions(app);
        studio.wire_signals(setup_entry, setup_error, connect_btn, director_stopped_btn);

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

    fn wire_actions(self: &Rc<Self>, app: &adw::Application) {
        // Preferences: Ctrl+Shift+P
        let act_prefs = gio::SimpleAction::new("preferences", None);
        {
            let weak = Rc::downgrade(self);
            act_prefs.connect_activate(move |_, _| {
                if let Some(s) = weak.upgrade() {
                    s.show_preferences_dialog();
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

        // Open stills, labs, and progress in browser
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

    fn wire_signals(
        self: &Rc<Self>,
        setup_entry: gtk4::Entry,
        setup_error: gtk4::Label,
        connect_btn: gtk4::Button,
        director_stopped_btn: gtk4::Button,
    ) {
        // Setup connect button + Enter key
        let trigger_setup = {
            let weak = Rc::downgrade(self);
            let entry = setup_entry.clone();
            let err_lbl = setup_error.clone();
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
            connect_btn.connect_clicked(move |_| f());
        }
        setup_entry.connect_activate(move |_| trigger_setup());

        // Project filter dropdown
        {
            let weak = Rc::downgrade(self);
            self.project_filter_dropdown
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
            self.director_board_dropdown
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
                    s.director_terminal.disconnect();
                    s.refresh_all();
                });
        }

        // Director start / resume / pause buttons
        {
            let weak = Rc::downgrade(self);
            self.director_start_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.start_director();
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            director_stopped_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.start_director();
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.director_pause_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.pause_director();
                }
            });
        }

        // Ticket tab switcher
        {
            let weak = Rc::downgrade(self);
            self.ticket_tab_terminal_btn.connect_toggled(move |btn| {
                if btn.is_active() {
                    if let Some(s) = weak.upgrade() {
                        s.state.borrow_mut().ticket_tab = TicketTab::Terminal;
                        s.sync_ticket_view(true);
                    }
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.ticket_tab_info_btn.connect_toggled(move |btn| {
                if btn.is_active() {
                    if let Some(s) = weak.upgrade() {
                        s.state.borrow_mut().ticket_tab = TicketTab::Info;
                        s.sync_ticket_view(false);
                    }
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
        self.director_terminal.disconnect();
        self.ticket_terminal.disconnect();
        self.subtitle_label.set_text(&normalized);
        self.refresh_all();
    }

    fn show_offline(&self, url: &str, reason: &str) {
        self.offline_page
            .set_description(Some(&format!("{url}\n{reason}")));
        self.root_stack.set_visible_child_name("offline");
    }

    fn open_in_browser(&self) {
        let Some(base) = self.active_server_url() else {
            return;
        };
        let launcher = gtk4::UriLauncher::new(&base);
        launcher.launch(Some(&self.window), gio::Cancellable::NONE, |_| {});
    }

    fn show_preferences_dialog(self: &Rc<Self>) {
        let current = self
            .active_server_url()
            .unwrap_or_else(|| SUGGESTED_LOCAL_URL.to_string());

        let dialog = adw::Dialog::builder()
            .title("Preferences")
            .content_width(440)
            .build();

        let content = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .spacing(12)
            .margin_top(16)
            .margin_bottom(16)
            .margin_start(16)
            .margin_end(16)
            .build();

        let header = adw::HeaderBar::new();
        let toolbar = adw::ToolbarView::new();
        toolbar.add_top_bar(&header);
        toolbar.set_content(Some(&content));
        dialog.set_child(Some(&toolbar));

        let lbl = gtk4::Label::builder()
            .label("Kanban Server URL")
            .halign(gtk4::Align::Start)
            .css_classes(["heading"])
            .build();
        let entry = gtk4::Entry::builder().text(&current).hexpand(true).build();
        let err_lbl = gtk4::Label::builder()
            .css_classes(["error", "caption"])
            .visible(false)
            .halign(gtk4::Align::Start)
            .build();

        let quick_box = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .spacing(8)
            .build();
        let local_btn = gtk4::Button::with_label("Local :7474");
        let tailnet_btn = gtk4::Button::with_label("Tailnet :8443");
        {
            let e = entry.clone();
            local_btn.connect_clicked(move |_| e.set_text(SUGGESTED_LOCAL_URL));
        }
        {
            let e = entry.clone();
            tailnet_btn.connect_clicked(move |_| e.set_text(SUGGESTED_TAILNET_URL));
        }
        quick_box.append(&local_btn);
        quick_box.append(&tailnet_btn);

        let save_btn = gtk4::Button::builder()
            .label("Save & Connect")
            .css_classes(["suggested-action", "pill"])
            .halign(gtk4::Align::End)
            .build();

        content.append(&lbl);
        content.append(&entry);
        content.append(&quick_box);
        content.append(&err_lbl);
        content.append(&save_btn);

        let apply = {
            let weak = Rc::downgrade(self);
            let e = entry.clone();
            let err = err_lbl.clone();
            let dlg = dialog.clone();
            move || {
                let raw = e.text().to_string();
                match normalize_server_url(&raw) {
                    Ok(url) => {
                        err.set_visible(false);
                        dlg.close();
                        if let Some(s) = weak.upgrade() {
                            s.connect_to_server(url, true);
                        }
                    }
                    Err(msg) => {
                        err.set_text(&msg);
                        err.set_visible(true);
                    }
                }
            }
        };
        {
            let f = apply.clone();
            save_btn.connect_clicked(move |_| f());
        }
        entry.connect_activate(move |_| apply());

        dialog.present(Some(&self.window));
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

    fn refresh_single_board(self: &Rc<Self>, board_id: i64) {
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

    fn refresh_director_and_inbox(self: &Rc<Self>) {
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

    fn sync_dropdowns(&self) {
        let st = self.state.borrow();
        let dirs = director_boards(&st.boards);
        let projects = project_boards_for(&st.boards, st.director_board.as_ref());

        // Director selector dropdown
        *self.updating_director_dropdown.borrow_mut() = true;
        let dir_names: Vec<String> = if dirs.is_empty() {
            vec!["No board".to_string()]
        } else {
            dirs.iter().map(|b| b.name.clone()).collect()
        };
        let dir_strs: Vec<&str> = dir_names.iter().map(String::as_str).collect();
        self.director_board_dropdown
            .set_model(Some(&gtk4::StringList::new(&dir_strs)));
        let dir_ids: Vec<i64> = dirs.iter().map(|b| b.id).collect();
        let selected_dir_idx = st
            .director_board
            .as_ref()
            .and_then(|d| dir_ids.iter().position(|&id| id == d.id))
            .unwrap_or(0);
        *self.director_board_ids.borrow_mut() = dir_ids;
        self.director_board_dropdown
            .set_selected(selected_dir_idx as u32);
        *self.updating_director_dropdown.borrow_mut() = false;

        // Project filter dropdown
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

    fn render_tickets_list(self: &Rc<Self>) {
        clear_box(&self.tickets_box);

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
                .css_classes(["dim-label"])
                .margin_top(24)
                .build();
            self.tickets_box.append(&empty);
            return;
        }

        for board in visible_boards {
            let group = gtk4::Box::builder()
                .orientation(gtk4::Orientation::Vertical)
                .spacing(4)
                .build();

            let label_text = project_label(board, st.director_board.as_ref());
            let board_hdr = gtk4::Label::builder()
                .label(&label_text)
                .css_classes(["heading", "board-group-header"])
                .halign(gtk4::Align::Start)
                .margin_start(4)
                .margin_top(4)
                .build();
            group.append(&board_hdr);

            let Some(bs) = st.board_states.get(&board.id) else {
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
                    .label(format!("{} ({})", col.name.to_uppercase(), tickets.len()))
                    .css_classes(["dim-label", "caption-heading"])
                    .halign(gtk4::Align::Start)
                    .margin_start(6)
                    .margin_top(4)
                    .build();
                group.append(&col_lbl);

                for ticket in tickets {
                    let row_box = gtk4::Box::builder()
                        .orientation(gtk4::Orientation::Horizontal)
                        .spacing(6)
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
                            .label("?")
                            .css_classes(["status-pill", "accent-pill"])
                            .tooltip_text("Needs your answer")
                            .build();
                        row_box.append(&badge);
                    } else if let Some(sess) = session_by_ticket.get(&ticket.id) {
                        if matches!(
                            sess.status.as_str(),
                            "working" | "idle" | "awaiting_perm" | "starting"
                        ) {
                            let dot = gtk4::Label::builder()
                                .label(&sess.status)
                                .css_classes(["status-pill", "dim-label"])
                                .build();
                            row_box.append(&dot);
                        }
                    }

                    let btn = gtk4::Button::builder()
                        .child(&row_box)
                        .css_classes(["flat", "ticket-row"])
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

            self.tickets_box.append(&group);
        }
    }

    fn render_director(self: &Rc<Self>) {
        let (dir_board, status, inbox, base_url, has_selected_ticket) = {
            let st = self.state.borrow();
            (
                st.director_board.clone(),
                st.director_status.clone(),
                st.inbox.clone(),
                st.api.as_ref().map(|a| a.base_url().to_string()),
                st.selected_ticket.is_some(),
            )
        };

        let running = status.as_ref().map(|s| s.running).unwrap_or(false);
        let paused = status.as_ref().map(|s| s.paused).unwrap_or(false);
        let agent = status
            .as_ref()
            .map(DirectorStatus::agent_label)
            .unwrap_or("agy");
        let busy = self.director_busy.get();

        // Agent harness badge (e.g. "agy" or "claude")
        self.director_agent_badge.set_text(agent);
        self.director_agent_badge
            .set_tooltip_text(Some(&format!("Director agent: {agent}")));

        // Status pill + action buttons
        for cls in ["status-running", "status-paused", "status-stopped"] {
            self.director_status_badge.remove_css_class(cls);
        }
        if running {
            self.director_status_badge
                .set_text(if busy { "Pausing…" } else { "Running" });
            self.director_status_badge.add_css_class("status-running");
            self.director_start_btn.set_visible(false);
            self.director_pause_btn.set_visible(true);
            self.director_pause_btn.set_sensitive(!busy);
        } else if paused {
            self.director_status_badge
                .set_text(if busy { "Starting…" } else { "Paused" });
            self.director_status_badge.add_css_class("status-paused");
            self.director_start_btn.set_label("Resume");
            self.director_start_btn.set_visible(true);
            self.director_start_btn.set_sensitive(!busy);
            self.director_pause_btn.set_visible(false);
        } else {
            self.director_status_badge
                .set_text(if busy { "Starting…" } else { "Stopped" });
            self.director_status_badge.add_css_class("status-stopped");
            self.director_start_btn.set_label("Start");
            self.director_start_btn.set_visible(true);
            self.director_start_btn.set_sensitive(!busy);
            self.director_pause_btn.set_visible(false);
        }
        self.director_stopped_btn.set_sensitive(!busy);
        self.director_stopped_btn.set_label(if paused {
            "Resume Director"
        } else {
            "Start Director"
        });

        // Active worker count pill
        let workers = status.as_ref().map(|s| s.workers.as_slice()).unwrap_or(&[]);
        if workers.is_empty() {
            self.director_workers_badge.set_visible(false);
        } else {
            let label = if workers.len() == 1 {
                "1 worker".to_string()
            } else {
                format!("{} workers", workers.len())
            };
            let tip = workers
                .iter()
                .map(|w| {
                    let name = if w.title.is_empty() {
                        w.slug.as_str()
                    } else {
                        w.title.as_str()
                    };
                    format!("{name} ({})", w.status)
                })
                .collect::<Vec<_>>()
                .join("\n");
            self.director_workers_badge.set_text(&label);
            self.director_workers_badge.set_tooltip_text(Some(&tip));
            self.director_workers_badge.set_visible(true);
        }

        // Needs you list (only rebuild when board or items actually change so in-progress
        // typed answers and focus are preserved across 4s status polls)
        let inbox_key = (dir_board.as_ref().map(|b| b.id), inbox.clone());
        if *self.last_rendered_inbox.borrow() != inbox_key {
            *self.last_rendered_inbox.borrow_mut() = inbox_key;
            clear_box(&self.needs_you_list);
            if inbox.is_empty() {
                self.needs_you_frame.set_visible(false);
            } else {
                self.needs_you_count.set_text(&inbox.len().to_string());
                self.needs_you_frame.set_visible(true);
                let dir_id = dir_board.as_ref().map(|b| b.id).unwrap_or(0);

                for item in inbox {
                    let card = gtk4::Box::builder()
                        .orientation(gtk4::Orientation::Vertical)
                        .spacing(6)
                        .css_classes(["needs-you-card"])
                        .build();

                    let title_btn = gtk4::Button::builder()
                        .label(&item.title)
                        .halign(gtk4::Align::Start)
                        .css_classes(["flat", "accent-text", "caption-heading"])
                        .build();
                    {
                        let weak = Rc::downgrade(self);
                        let slug = item.slug.clone();
                        title_btn.connect_clicked(move |_| {
                            if let Some(s) = weak.upgrade() {
                                s.open_ticket_by_slug(&slug, TicketTab::Info);
                            }
                        });
                    }

                    let q_lbl = gtk4::Label::builder()
                        .label(&item.question)
                        .halign(gtk4::Align::Start)
                        .wrap(true)
                        .xalign(0.0)
                        .build();

                    card.append(&title_btn);
                    card.append(&q_lbl);

                    if !item.options.is_empty() {
                        let opts_box = gtk4::FlowBox::builder()
                            .selection_mode(gtk4::SelectionMode::None)
                            .row_spacing(6)
                            .column_spacing(6)
                            .homogeneous(false)
                            .build();
                        for opt in &item.options {
                            let is_rec = item.recommended.as_deref() == Some(opt.as_str());
                            let label = if is_rec {
                                format!("{opt} (Recommended)")
                            } else {
                                opt.clone()
                            };
                            let btn = gtk4::Button::with_label(&label);
                            if is_rec {
                                btn.add_css_class("suggested-action");
                            }
                            let weak = Rc::downgrade(self);
                            let slug = item.slug.clone();
                            let answer_text = opt.clone();
                            btn.connect_clicked(move |_| {
                                if let Some(s) = weak.upgrade() {
                                    s.answer_inbox_question(
                                        dir_id,
                                        slug.clone(),
                                        answer_text.clone(),
                                    );
                                }
                            });
                            opts_box.insert(&btn, -1);
                        }
                        card.append(&opts_box);
                    } else {
                        let form = gtk4::Box::builder()
                            .orientation(gtk4::Orientation::Horizontal)
                            .spacing(6)
                            .build();
                        let entry = gtk4::Entry::builder()
                            .placeholder_text("Type your answer…")
                            .hexpand(true)
                            .build();
                        let send_btn = gtk4::Button::builder()
                            .label("Answer")
                            .css_classes(["suggested-action"])
                            .build();
                        let submit = {
                            let weak = Rc::downgrade(self);
                            let slug = item.slug.clone();
                            let e = entry.clone();
                            move || {
                                let text = e.text().trim().to_string();
                                if text.is_empty() {
                                    return;
                                }
                                e.set_text("");
                                if let Some(s) = weak.upgrade() {
                                    s.answer_inbox_question(dir_id, slug.clone(), text);
                                }
                            }
                        };
                        {
                            let f = submit.clone();
                            send_btn.connect_clicked(move |_| f());
                        }
                        entry.connect_activate(move |_| submit());
                        form.append(&entry);
                        form.append(&send_btn);
                        card.append(&form);
                    }

                    self.needs_you_list.append(&card);
                }
            }
        }

        // Director terminal vs stopped page
        if running {
            if let (Some(board), Some(base)) = (dir_board, base_url) {
                let ws_path = format!("/ws/boards/{}/director", board.id);
                let was_connected =
                    self.director_terminal.current_path().as_deref() == Some(&ws_path);
                self.director_body_stack.set_visible_child_name("terminal");
                self.director_terminal.connect(&base, &ws_path);
                if !was_connected && !has_selected_ticket {
                    self.director_terminal.focus_deferred();
                }
            }
        } else {
            self.director_terminal.disconnect();
            self.director_stopped_page.set_title(if paused {
                "Director is paused"
            } else {
                "Director is stopped"
            });
            self.director_stopped_page.set_description(Some(&if paused {
                format!("Resume the director ({agent}) to reconnect to its terminal here.")
            } else {
                format!("Start the director ({agent}) to attach to its terminal here.")
            }));
            self.director_body_stack.set_visible_child_name("stopped");
        }
    }

    fn start_director(self: &Rc<Self>) {
        if self.director_busy.get() {
            return;
        }
        let (api, dir_id) = {
            let st = self.state.borrow();
            let Some(api) = st.api.clone() else { return };
            let Some(dir) = st.director_board.as_ref() else {
                return;
            };
            (api, dir.id)
        };
        self.director_busy.set(true);
        self.render_director();
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.start_director(dir_id).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            s.director_busy.set(false);
            if let Ok(Ok(status)) = res {
                s.state.borrow_mut().director_status = Some(status);
                s.render_director();
                s.director_terminal.focus_deferred();
            } else {
                s.render_director();
            }
        });
    }

    fn pause_director(self: &Rc<Self>) {
        if self.director_busy.get() {
            return;
        }
        let (api, dir_id) = {
            let st = self.state.borrow();
            let Some(api) = st.api.clone() else { return };
            let Some(dir) = st.director_board.as_ref() else {
                return;
            };
            (api, dir.id)
        };
        self.director_busy.set(true);
        self.render_director();
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.stop_director(dir_id, true).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            s.director_busy.set(false);
            if let Ok(Ok(status)) = res {
                s.state.borrow_mut().director_status = Some(status);
            }
            s.render_director();
        });
    }

    fn answer_inbox_question(self: &Rc<Self>, board_id: i64, slug: String, answer: String) {
        let Some(api) = self.state.borrow().api.clone() else {
            return;
        };
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.answer_question(board_id, &slug, &answer).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            if let Ok(Ok(())) = res {
                s.refresh_director_and_inbox();
                s.refresh_single_board(board_id);
            }
        });
    }

    fn open_ticket_by_slug(self: &Rc<Self>, slug: &str, tab: TicketTab) {
        let found = {
            let st = self.state.borrow();
            st.board_states.iter().find_map(|(&bid, bs)| {
                bs.tickets
                    .iter()
                    .find(|t| t.slug == slug)
                    .map(|t| (bid, t.id))
            })
        };
        if let Some((bid, tid)) = found {
            self.open_ticket(bid, tid, Some(tab));
        }
    }

    fn open_ticket(self: &Rc<Self>, board_id: i64, ticket_id: i64, force_tab: Option<TicketTab>) {
        let changed = {
            let mut st = self.state.borrow_mut();
            let next = SelectedTicket {
                board_id,
                ticket_id,
            };
            let is_new = st.selected_ticket.as_ref() != Some(&next);
            st.selected_ticket = Some(next);
            if let Some(tab) = force_tab {
                st.ticket_tab = tab;
            }
            if is_new {
                st.selected_file_ticket = None;
            }
            is_new
        };

        if changed {
            self.ticket_terminal.disconnect();
        }
        let was_visible = self.ticket_pane.is_visible();
        self.ticket_pane.set_visible(true);
        // Set a comfortable default split when opening the ticket pane from closed;
        // preserve the user's manual divider position when switching between tickets.
        if !was_visible {
            let total = self.inner_paned.width();
            if total > 700 {
                self.inner_paned.set_position((total * 55) / 100);
            }
        }

        self.render_tickets_list();
        self.sync_ticket_view(true);
        self.ensure_and_start_ticket_session(board_id, ticket_id);
        self.fetch_selected_file_ticket(board_id, ticket_id);
    }

    fn close_ticket(self: &Rc<Self>) {
        self.state.borrow_mut().selected_ticket = None;
        self.state.borrow_mut().selected_file_ticket = None;
        self.ticket_terminal.disconnect();
        self.ticket_pane.set_visible(false);
        self.render_tickets_list();
        if self.director_body_stack.visible_child_name().as_deref() == Some("terminal") {
            self.director_terminal.focus_deferred();
        }
        let _ = self.outer_paned.position();
    }

    fn fetch_selected_file_ticket(self: &Rc<Self>, board_id: i64, ticket_id: i64) {
        let (api, slug) = {
            let st = self.state.borrow();
            let Some(api) = st.api.clone() else { return };
            let slug = st
                .board_states
                .get(&board_id)
                .and_then(|bs| bs.tickets.iter().find(|t| t.id == ticket_id))
                .map(|t| t.slug.clone())
                .unwrap_or_default();
            (api, slug)
        };
        if slug.is_empty() {
            return;
        }
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.get_file_ticket(board_id, &slug).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            if let Ok(Ok(ft)) = res {
                let matches = s.state.borrow().selected_ticket
                    == Some(SelectedTicket {
                        board_id,
                        ticket_id,
                    });
                if matches {
                    s.state.borrow_mut().selected_file_ticket = ft;
                    s.render_ticket_info();
                }
            }
        });
    }

    fn ensure_and_start_ticket_session(self: &Rc<Self>, board_id: i64, ticket_id: i64) {
        let (api, existing_session) = {
            let st = self.state.borrow();
            let Some(api) = st.api.clone() else { return };
            let sess = st
                .board_states
                .get(&board_id)
                .and_then(|bs| bs.sessions.iter().find(|s| s.ticket_id == ticket_id))
                .cloned();
            (api, sess)
        };

        let needs_start = match existing_session.as_ref() {
            None => true,
            Some(sess) => !matches!(sess.status.as_str(), "working" | "idle" | "awaiting_perm"),
        };
        if !needs_start {
            return;
        }

        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move {
                    let sess = match existing_session {
                        Some(s) => s,
                        None => api.ensure_session(ticket_id).await?,
                    };
                    if matches!(sess.status.as_str(), "working" | "idle" | "awaiting_perm") {
                        Ok(sess)
                    } else {
                        api.start_session(sess.id).await
                    }
                })
                .await;

            let Some(s) = weak.upgrade() else { return };
            match res {
                Ok(Ok(sess)) => {
                    {
                        let mut st = s.state.borrow_mut();
                        if let Some(bs) = st.board_states.get_mut(&board_id) {
                            if let Some(slot) = bs.sessions.iter_mut().find(|x| x.id == sess.id) {
                                *slot = sess;
                            } else {
                                bs.sessions.push(sess);
                            }
                        }
                    }
                    let still_selected = s.state.borrow().selected_ticket
                        == Some(SelectedTicket {
                            board_id,
                            ticket_id,
                        });
                    s.sync_ticket_view(still_selected);
                }
                Ok(Err(err)) => {
                    s.ticket_terminal_status
                        .set_title("Session failed to start");
                    s.ticket_terminal_status.set_description(Some(&err));
                }
                Err(err) => {
                    s.ticket_terminal_status
                        .set_title("Session failed to start");
                    s.ticket_terminal_status
                        .set_description(Some(&err.to_string()));
                }
            }
        });
    }

    fn sync_ticket_view(&self, focus_terminal: bool) {
        let (selected, tab, ticket, col_name, project_name, session, base_url) = {
            let st = self.state.borrow();
            let Some(sel) = st.selected_ticket.clone() else {
                self.ticket_pane.set_visible(false);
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
            let session = bs.and_then(|b| {
                b.sessions
                    .iter()
                    .find(|s| s.ticket_id == sel.ticket_id)
                    .cloned()
            });
            let base_url = st.api.as_ref().map(|a| a.base_url().to_string());
            (
                sel,
                st.ticket_tab,
                ticket,
                col_name,
                project_name,
                session,
                base_url,
            )
        };

        let Some(ticket) = ticket else {
            return;
        };
        self.ticket_title_label.set_text(&ticket.title);
        let status_str = session
            .as_ref()
            .map(|s| format!(" · {}", s.status))
            .unwrap_or_default();
        self.ticket_meta_label
            .set_text(&format!("{project_name} · {col_name}{status_str}"));

        match tab {
            TicketTab::Terminal => {
                if !self.ticket_tab_terminal_btn.is_active() {
                    self.ticket_tab_terminal_btn.set_active(true);
                }
                if let (Some(sess), Some(base)) = (session, base_url) {
                    if matches!(sess.status.as_str(), "working" | "idle" | "awaiting_perm") {
                        let ws_path = format!("/ws/sessions/{}/pty", sess.id);
                        self.ticket_body_stack.set_visible_child_name("terminal");
                        if self.ticket_terminal.current_path().as_deref() != Some(&ws_path) {
                            self.ticket_terminal.connect(&base, &ws_path);
                        }
                        if focus_terminal {
                            self.ticket_terminal.focus_deferred();
                        }
                    } else {
                        self.ticket_terminal_status.set_title("Starting session…");
                        self.ticket_terminal_status.set_description(Some(&format!(
                            "Ticket #{} ({})",
                            selected.ticket_id, sess.status
                        )));
                        self.ticket_body_stack.set_visible_child_name("starting");
                    }
                } else {
                    self.ticket_terminal_status.set_title("Starting session…");
                    self.ticket_terminal_status
                        .set_description(Some("Creating session worktree and sandbox…"));
                    self.ticket_body_stack.set_visible_child_name("starting");
                }
            }
            TicketTab::Info => {
                if !self.ticket_tab_info_btn.is_active() {
                    self.ticket_tab_info_btn.set_active(true);
                }
                self.render_ticket_info();
                self.ticket_body_stack.set_visible_child_name("info");
            }
        }
    }

    fn render_ticket_info(&self) {
        clear_box(&self.ticket_info_box);

        let st = self.state.borrow();
        let Some(sel) = st.selected_ticket.as_ref() else {
            return;
        };
        let Some(bs) = st.board_states.get(&sel.board_id) else {
            return;
        };
        let Some(ticket) = bs.tickets.iter().find(|t| t.id == sel.ticket_id) else {
            return;
        };
        let col_name = bs
            .columns
            .iter()
            .find(|c| c.id == ticket.column_id)
            .map(|c| c.name.as_str())
            .unwrap_or("Unknown");

        let title_lbl = gtk4::Label::builder()
            .label(&ticket.title)
            .css_classes(["title-3"])
            .halign(gtk4::Align::Start)
            .wrap(true)
            .xalign(0.0)
            .selectable(true)
            .build();
        self.ticket_info_box.append(&title_lbl);

        let meta_lbl = gtk4::Label::builder()
            .label(format!("Column: {col_name}   ·   Slug: {}", ticket.slug))
            .css_classes(["dim-label", "caption"])
            .halign(gtk4::Align::Start)
            .selectable(true)
            .build();
        self.ticket_info_box.append(&meta_lbl);

        if let Some(sess) = bs.sessions.iter().find(|s| s.ticket_id == sel.ticket_id) {
            let mut parts = vec![format!("Session: {}", sess.status)];
            if let Some(h) = sess.harness.as_deref().filter(|s| !s.is_empty()) {
                parts.push(format!("Harness: {h}"));
            }
            if !sess.branch_name.is_empty() {
                parts.push(format!("Branch: {}", sess.branch_name));
            }
            if !sess.worktree_path.is_empty() {
                parts.push(format!("Worktree: {}", sess.worktree_path));
            }
            let sess_lbl = gtk4::Label::builder()
                .label(parts.join("   ·   "))
                .css_classes(["dim-label", "caption"])
                .halign(gtk4::Align::Start)
                .wrap(true)
                .xalign(0.0)
                .selectable(true)
                .build();
            self.ticket_info_box.append(&sess_lbl);
        }

        let body_text = st
            .selected_file_ticket
            .as_ref()
            .and_then(|ft| ft.body.as_deref())
            .filter(|b| !b.trim().is_empty())
            .unwrap_or(ticket.body.as_str());

        if !body_text.trim().is_empty() {
            let body_hdr = gtk4::Label::builder()
                .label("Description")
                .css_classes(["heading"])
                .halign(gtk4::Align::Start)
                .margin_top(6)
                .build();
            let body_lbl = gtk4::Label::builder()
                .label(body_text.trim())
                .halign(gtk4::Align::Start)
                .wrap(true)
                .xalign(0.0)
                .selectable(true)
                .build();
            self.ticket_info_box.append(&body_hdr);
            self.ticket_info_box.append(&body_lbl);
        }

        if let Some(ft) = st.selected_file_ticket.as_ref() {
            if !ft.notes.is_empty() {
                let notes_hdr = gtk4::Label::builder()
                    .label(format!("Notes ({})", ft.notes.len()))
                    .css_classes(["heading"])
                    .halign(gtk4::Align::Start)
                    .margin_top(8)
                    .build();
                self.ticket_info_box.append(&notes_hdr);

                for note in &ft.notes {
                    let note_card = gtk4::Box::builder()
                        .orientation(gtk4::Orientation::Vertical)
                        .spacing(4)
                        .css_classes(["needs-you-card"])
                        .build();
                    let who = gtk4::Label::builder()
                        .label(format!("{} · {}", note.author, note.at))
                        .css_classes(["dim-label", "caption"])
                        .halign(gtk4::Align::Start)
                        .build();
                    let text = gtk4::Label::builder()
                        .label(&note.text)
                        .halign(gtk4::Align::Start)
                        .wrap(true)
                        .xalign(0.0)
                        .selectable(true)
                        .build();
                    note_card.append(&who);
                    note_card.append(&text);
                    self.ticket_info_box.append(&note_card);
                }
            }
        }
    }
}

fn clear_box(container: &gtk4::Box) {
    while let Some(child) = container.first_child() {
        container.remove(&child);
    }
}
