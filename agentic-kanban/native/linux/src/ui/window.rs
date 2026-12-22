use super::board::build_board_view;
use super::dialogs::{
    build_api_version_banner, build_offline_page, build_settings_overlay, build_setup_page,
};
use super::director::build_director_pane;
use super::director::StaffProbe;
use super::director_prefs::build_brief_editor;
use super::form_modal::build_form_modal;
use super::insights::{build_insights_page, DEFAULT_INSIGHTS_HOURS};
use super::labs::build_labs_page;
use super::overview::build_overview_pane;
use super::palette;
use super::progress::build_progress_page;
use super::report_load::Generation;
use super::research::build_research_page;
use super::research::HandoffDraft;
use super::sidebar::ticket_sidebar_align;
use super::ticket::build_ticket_pane;
use super::types::{DirectorTab, FormModalKind, MainView, TicketTab};
use super::usage_rings::UsageRingsWidget;
use super::widgets::{
    ellipsizing_dropdown_factory, filter_summary_label, flush_dropdown, set_active, sliders_icon,
    studio_dropdown, style_dropdown, underline_tabs,
};
use super::{AppState, StudioWindow, TopView, REPORT_POLL_INTERVAL};
use crate::api::Job;
use crate::config::AppConfig;
use gtk4::glib;
use gtk4::prelude::*;
use std::cell::{Cell, OnceCell, RefCell};
use std::collections::HashMap;
use std::rc::Rc;
use std::time::Duration;
use tokio::runtime::Handle as TokioHandle;

pub(super) fn report_time() -> String {
    glib::DateTime::now_local()
        .and_then(|t| t.format("%Y-%m-%d %H:%M:%S"))
        .map(|t| t.to_string())
        .unwrap_or_default()
}

fn report_page(stack: &gtk4::Stack, retry: &gtk4::Button) -> gtk4::Box {
    let page = gtk4::Box::new(gtk4::Orientation::Vertical, 0);
    retry.set_visible(false);
    page.append(retry);
    page.append(stack);
    page
}

pub(super) fn show_report_warning(retry: &gtk4::Button, warnings: Vec<String>) {
    retry.set_visible(!warnings.is_empty());
    retry.set_label(&format!("{} · Retry", warnings.join("\n")));
}

impl StudioWindow {
    pub fn build(
        app: &gtk4::Application,
        tokio: TokioHandle,
        server_override: Option<String>,
        initial_view: TopView,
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
            .spacing(16)
            .css_classes(["top-bar"])
            .build();

        let page_labels = TopView::PAGES.map(|(_, label)| label.to_ascii_uppercase());
        let (
            nav_box,
            [tab_board_btn, tab_progress_btn, tab_labs_btn, tab_insights_btn, tab_research_btn],
        ) = underline_tabs(page_labels.each_ref().map(String::as_str));
        set_active(
            &[
                tab_board_btn.clone(),
                tab_progress_btn.clone(),
                tab_labs_btn.clone(),
                tab_insights_btn.clone(),
                tab_research_btn.clone(),
            ],
            Some(0),
        );

        // Main section switch: Board view | Sidebar + ticket view
        let (view_toggle, [view_board_btn, view_ticket_btn]) = underline_tabs(["BOARD", "TICKET"]);
        view_board_btn.set_tooltip_text(Some("Board view (Ctrl+Shift+B toggles)"));
        view_ticket_btn.set_tooltip_text(Some("Sidebar + ticket view (Ctrl+Shift+B toggles)"));
        set_active(&[view_board_btn.clone(), view_ticket_btn.clone()], Some(0));

        // One composite filter button holds the project, label and reporter
        // pickers, so the top bar stays uncrowded at narrow widths.
        let project_filter_dropdown = studio_dropdown(&["All projects"]);
        project_filter_dropdown.set_tooltip_text(Some("Project shown in both views"));
        project_filter_dropdown.set_factory(Some(&ellipsizing_dropdown_factory(28)));
        project_filter_dropdown.set_list_factory(Some(&ellipsizing_dropdown_factory(60)));

        let label_filter_dropdown = studio_dropdown(&["All labels"]);
        label_filter_dropdown.set_tooltip_text(Some("Board cards by label"));
        label_filter_dropdown.set_factory(Some(&ellipsizing_dropdown_factory(28)));
        label_filter_dropdown.set_list_factory(Some(&ellipsizing_dropdown_factory(40)));

        let reporter_filter_dropdown = studio_dropdown(&["All reporters"]);
        reporter_filter_dropdown.set_tooltip_text(Some("Board cards by reporter"));
        reporter_filter_dropdown.set_factory(Some(&ellipsizing_dropdown_factory(28)));
        reporter_filter_dropdown.set_list_factory(Some(&ellipsizing_dropdown_factory(40)));

        let filter_grid = gtk4::Grid::builder()
            .row_spacing(8)
            .column_spacing(12)
            .margin_top(10)
            .margin_bottom(10)
            .margin_start(12)
            .margin_end(12)
            .width_request(320)
            .build();
        for (row, (caption, dropdown)) in [
            ("PROJECT", &project_filter_dropdown),
            ("LABEL", &label_filter_dropdown),
            ("REPORTER", &reporter_filter_dropdown),
        ]
        .into_iter()
        .enumerate()
        {
            let caption = gtk4::Label::builder()
                .label(caption)
                .css_classes(["mono-tag"])
                .xalign(0.0)
                .build();
            dropdown.set_hexpand(true);
            filter_grid.attach(&caption, 0, row as i32, 1, 1);
            filter_grid.attach(dropdown, 1, row as i32, 1, 1);
        }
        let filter_popover = gtk4::Popover::builder()
            .child(&filter_grid)
            .has_arrow(false)
            .build();
        let filter_btn = gtk4::MenuButton::builder()
            .label(filter_summary_label(0))
            .popover(&filter_popover)
            .tooltip_text("Filter by project, label and reporter")
            .build();
        style_dropdown(&filter_btn);
        flush_dropdown(&filter_btn);

        let new_ticket_btn = gtk4::Button::builder()
            .label("New ticket")
            .css_classes(["new-ticket-btn"])
            .valign(gtk4::Align::Center)
            .tooltip_text("New ticket (N)")
            .build();

        let top_spacer = gtk4::Box::builder().hexpand(true).build();

        let right_box = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .spacing(4)
            .valign(gtk4::Align::Center)
            .build();

        let queue_popover_box = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .spacing(8)
            .margin_top(8)
            .margin_bottom(8)
            .margin_start(8)
            .margin_end(8)
            .width_request(440)
            .build();
        let queue_scroll = gtk4::ScrolledWindow::builder()
            .hscrollbar_policy(gtk4::PolicyType::Never)
            .vscrollbar_policy(gtk4::PolicyType::Automatic)
            .propagate_natural_height(true)
            .max_content_height(520)
            .min_content_width(440)
            .child(&queue_popover_box)
            .build();
        let queue_popover = gtk4::Popover::builder()
            .child(&queue_scroll)
            .has_arrow(false)
            .build();
        let usage_rings = UsageRingsWidget::new();
        usage_rings.update(None);
        let queue_chip_label = gtk4::Label::builder()
            .label("○ IDLE · QUEUED 0")
            .ellipsize(gtk4::pango::EllipsizeMode::End)
            .max_width_chars(48)
            .xalign(0.0)
            .build();
        let queue_chip_content = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .spacing(8)
            .valign(gtk4::Align::Center)
            .build();
        queue_chip_content.append(&queue_chip_label);
        queue_chip_content.append(usage_rings.root());
        let queue_chip_btn = gtk4::MenuButton::builder()
            .child(&queue_chip_content)
            .popover(&queue_popover)
            .css_classes(["queue-chip", "queue-idle"])
            .tooltip_text("Agent status and usage")
            .build();
        let settings_btn = gtk4::Button::builder()
            .child(&sliders_icon(16))
            .css_classes(["top-bar-btn", "studio-btn-icon"])
            .tooltip_text("Settings (Ctrl+Shift+P)")
            .build();
        settings_btn.update_property(&[gtk4::accessible::Property::Label("Settings")]);

        right_box.append(&queue_chip_btn);
        right_box.append(&settings_btn);

        top_bar.append(&nav_box);
        top_bar.append(&view_toggle);
        top_bar.append(&filter_btn);
        top_bar.append(&new_ticket_btn);
        top_bar.append(&top_spacer);
        top_bar.append(&right_box);

        // Root stack: setup / offline / studio
        let root_stack = gtk4::Stack::builder()
            .transition_type(gtk4::StackTransitionType::None)
            .hhomogeneous(false)
            .vhomogeneous(false)
            .hexpand(true)
            .vexpand(true)
            .build();

        let setup = build_setup_page();
        let offline = build_offline_page();
        root_stack.add_named(&setup.root, Some("setup"));
        root_stack.add_named(&offline.root, Some("offline"));

        // Studio shell: the main section (Board view, or Overview sidebar +
        // Ticket) above a full-width director terminal with a draggable divider.
        let director = build_director_pane(tokio.clone());
        let board_view = build_board_view();
        let overview = build_overview_pane();
        let ticket = build_ticket_pane(tokio.clone());

        // The left side of the main section switches between the Board and the
        // overview list; the ticket pane floats as an overlay on the right so
        // opening the sidebar never squeezes the board columns. In Ticket view
        // the same overlay sits beside the fixed-width overview list.
        overview.root.set_halign(gtk4::Align::Start);
        let main_left_stack = gtk4::Stack::builder()
            .transition_type(gtk4::StackTransitionType::None)
            .hhomogeneous(false)
            .vhomogeneous(false)
            .hexpand(true)
            .vexpand(true)
            .build();
        main_left_stack.add_named(&board_view.root, Some(MainView::Board.page_name()));
        main_left_stack.add_named(&overview.root, Some(MainView::Ticket.page_name()));
        main_left_stack.set_visible_child_name(MainView::Board.page_name());

        let sidebar_handle = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .width_request(7)
            .hexpand(false)
            .vexpand(true)
            .tooltip_text("Drag to resize the ticket sidebar")
            .css_classes(["ticket-sidebar-handle"])
            .build();
        sidebar_handle.set_cursor_from_name(Some("col-resize"));

        let sidebar_root = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .hexpand(false)
            .vexpand(true)
            // The overlay positions and sizes this child with
            // ticket_sidebar_rect (right-docked in Board view, full area
            // beside the overview in Ticket view); the child must fill it.
            .halign(ticket_sidebar_align())
            .valign(gtk4::Align::Fill)
            .css_classes(["ticket-sidebar"])
            .build();
        sidebar_root.append(&sidebar_handle);
        sidebar_root.append(&ticket.root);

        let main_overlay = gtk4::Overlay::builder()
            .hexpand(true)
            .vexpand(true)
            .css_classes(["studio-main-overlay"])
            .build();
        main_overlay.set_child(Some(&main_left_stack));
        main_overlay.add_overlay(&sidebar_root);
        main_overlay.set_measure_overlay(&sidebar_root, false);
        main_overlay.set_clip_overlay(&sidebar_root, true);

        // The director keeps its height when the window resizes; while it is
        // hidden the paned's end child is invisible, so the main section gets
        // all of the paned and the thin state bar sits below it.
        let studio_paned = gtk4::Paned::builder()
            .orientation(gtk4::Orientation::Vertical)
            .start_child(&main_overlay)
            .end_child(&director.expanded_pane)
            .resize_start_child(true)
            .resize_end_child(false)
            .shrink_start_child(false)
            .shrink_end_child(false)
            .hexpand(true)
            .vexpand(true)
            .css_classes(["studio-paned"])
            .build();

        let board_shell = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .hexpand(true)
            .vexpand(true)
            .build();
        board_shell.append(&studio_paned);
        board_shell.append(&director.folded_strip);

        let progress = build_progress_page();
        let labs = build_labs_page();
        let insights = build_insights_page();
        let research = build_research_page();

        let view_stack = gtk4::Stack::builder()
            .transition_type(gtk4::StackTransitionType::None)
            .hhomogeneous(false)
            .vhomogeneous(false)
            .hexpand(true)
            .vexpand(true)
            .build();
        view_stack.add_named(&board_shell, Some("board"));
        view_stack.add_named(&progress.root, Some("progress"));
        view_stack.add_named(&labs.root, Some("labs"));
        view_stack.add_named(
            &report_page(&insights.root, &insights.retry),
            Some("insights"),
        );
        view_stack.add_named(
            &report_page(&research.root, &research.retry),
            Some("research"),
        );
        view_stack.set_visible_child_name("board");

        root_stack.add_named(&view_stack, Some("studio"));

        let top_bar_handle = gtk4::WindowHandle::builder().child(&top_bar).build();

        let main_vbox = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .hexpand(true)
            .vexpand(true)
            .css_classes(["studio-root"])
            .build();
        let api_banner = build_api_version_banner();
        main_vbox.append(&top_bar_handle);
        main_vbox.append(&api_banner.root);
        main_vbox.append(&root_stack);

        let settings = build_settings_overlay();

        let overlay = gtk4::Overlay::new();
        overlay.set_child(Some(&main_vbox));
        overlay.add_overlay(&settings.backdrop);
        let brief_editor = build_brief_editor();
        overlay.add_overlay(&brief_editor.backdrop);
        let form_modal = build_form_modal();
        overlay.add_overlay(&form_modal.backdrop);
        overlay.add_overlay(&progress.delete_modal.backdrop);
        let palette = palette::PaletteWidgets::new();
        overlay.add_overlay(&palette.backdrop);
        overlay.add_css_class("studio-root");

        window.set_child(Some(&overlay));

        let initial_url = server_override
            .clone()
            .or_else(|| config.server_url.clone());

        let studio = Rc::new_cyclic(|self_weak| Self {
            window,
            tokio,
            self_weak: self_weak.clone(),
            state: RefCell::new(AppState {
                config,
                server_override,
                api: None,
                boards: Vec::new(),
                board_states: HashMap::new(),
                progress_by_board: HashMap::new(),
                insights_by_board: HashMap::new(),
                insights_hours: DEFAULT_INSIGHTS_HOURS,
                research_by_board: HashMap::new(),
                research_selected: None,
                research_reports: HashMap::new(),
                connection: Generation::default(),
                research_batch: Generation::default(),
                labs_by_board: HashMap::new(),
                jobs_by_board: HashMap::new(),
                progress_selected_camera: None,
                progress_selected_version: None,
                labs_selected: None,
                lab_param_values: HashMap::new(),
                lab_run_submitting: false,
                lab_run_error: None,
                director_board: None,
                director_status: None,
                global_paused: None,
                queue_summary: None,
                usage: None,
                usage_in_flight: false,
                inbox: Vec::new(),
                selected_project_filter: None,
                selected_label_filter: None,
                selected_reporter_filter: None,
                selected_ticket: None,
                selected_file_ticket: None,
                selected_diff: None,
                selected_tasks: None,
                ticket_tab: TicketTab::Agent,
                director_tab: DirectorTab::Director,
                top_view: TopView::Board,
                main_view: MainView::Board,
                ticket_sidebar_open: false,
                director_folded: false,
                director_fullscreen: false,
                sse_abort: None,
                sse_board_ids: Vec::new(),
            }),
            tab_board_btn,
            tab_progress_btn,
            tab_labs_btn,
            tab_insights_btn,
            tab_research_btn,
            view_toggle,
            view_board_btn,
            view_ticket_btn,
            project_filter_dropdown,
            label_filter_dropdown,
            reporter_filter_dropdown,
            palette,
            main_vbox,
            filter_btn,
            new_ticket_btn,
            queue_chip_btn,
            queue_chip_label,
            queue_chip_compact: Cell::new(false),
            usage_rings,
            queue_popover,
            queue_popover_box,
            last_queue_popover_key: RefCell::new(None),
            settings_btn,
            api_banner,
            root_stack,
            view_stack,
            offline,
            settings,
            director_prefs: OnceCell::new(),
            brief_editor,
            form_modal,
            form_modal_kind: Cell::new(FormModalKind::NewTicket),
            main_overlay,
            main_left_stack,
            sidebar_root,
            sidebar_handle,
            sidebar_alloc_width: Cell::new(0),
            studio_paned,
            board_view,
            director,
            overview,
            ticket,
            progress,
            labs,
            insights,
            research,
            director_paned_height: Cell::new(0),
            director_height_applying: Cell::new(false),
            director_height_save: RefCell::new(None),
            sidebar_width_save: RefCell::new(None),
            project_filter_ids: RefCell::new(vec![None]),
            project_filter_labels: RefCell::new(vec!["All projects".to_string()]),
            label_filter_ids: RefCell::new(vec![None]),
            label_filter_labels: RefCell::new(vec!["All labels".to_string()]),
            reporter_filter_ids: RefCell::new(vec![None]),
            reporter_filter_labels: RefCell::new(vec!["All reporters".to_string()]),
            updating_filter: RefCell::new(false),
            director_busy: Cell::new(false),
            staff_tabs_key: RefCell::new(None),
            last_staff_probe: RefCell::new(None),
            answers: RefCell::new(Default::default()),
            last_rendered_inbox: RefCell::new((Vec::new(), Vec::new(), 0)),
            last_rendered_board: RefCell::new(None),
            last_rendered_overview_filters: RefCell::new(None),
            last_rendered_overview: RefCell::new(None),
            last_rendered_ticket_info: RefCell::new(None),
            last_rendered_ticket_question: RefCell::new(None),
            last_rendered_ticket_diff: RefCell::new(None),
            last_rendered_ticket_tasks: RefCell::new(None),
            updating_progress_scrubber: RefCell::new(false),
            last_rendered_progress_thumbs: RefCell::new(None),
            last_rendered_progress_pairs: RefCell::new(None),
            last_rendered_progress_sidebar: RefCell::new(None),
            last_rendered_insights: RefCell::new(None),
            last_rendered_research_list: RefCell::new(None),
            last_rendered_research_doc: RefCell::new(None),
            research_staff_names: RefCell::new(Vec::new()),
            research_staff_choice: RefCell::new(None),
            research_staff_probe_key: RefCell::new(None),
            research_staff_probe_gen: Cell::new(0),
            research_staff_probe: Cell::new(StaffProbe::Unchecked),
            research_handoff_draft: RefCell::new(HandoffDraft::default()),
            updating_research_staff: Cell::new(false),
            last_rendered_labs_list: RefCell::new(None),
            last_rendered_lab_params: RefCell::new(None),
            image_cache: RefCell::new(HashMap::new()),
            image_in_flight: RefCell::new(HashMap::new()),
        });

        studio.apply_main_view_layout();
        studio.wire_actions(app);
        studio.wire_signals(setup);
        studio.build_director_settings();
        studio.build_terminal_section();
        studio.build_appearance_section();
        studio.apply_terminal_settings();
        studio.wire_director_divider();
        studio.wire_sidebar_divider();
        studio.wire_settings_fit();
        studio.set_top_view(initial_view);

        // Periodic light poll for director status, inbox, and active lab jobs.
        let weak_poll = Rc::downgrade(&studio);
        glib::timeout_add_local(Duration::from_secs(4), move || {
            let Some(s) = weak_poll.upgrade() else {
                return glib::ControlFlow::Break;
            };
            if s.root_stack.visible_child_name().as_deref() == Some("studio") {
                s.refresh_usage();
                s.refresh_director_and_inbox();
                s.refresh_worker_models();
                let (top_view, active_lab_board) = {
                    let st = s.state.borrow();
                    let active_bid = st
                        .jobs_by_board
                        .iter()
                        .find_map(|(&bid, jobs)| jobs.iter().any(Job::is_active).then_some(bid))
                        .or_else(|| {
                            (st.top_view == TopView::Labs)
                                .then(|| st.labs_selected.as_ref().map(|(bid, _)| *bid))
                                .flatten()
                        });
                    (st.top_view, active_bid)
                };
                if let Some(bid) = active_lab_board {
                    s.refresh_board_jobs(bid);
                } else if top_view == TopView::Progress {
                    s.refresh_progress_and_labs();
                }
            }
            glib::ControlFlow::Continue
        });

        // Refresh duration text on progress chips without refetching data.
        let weak_progress_tick = Rc::downgrade(&studio);
        glib::timeout_add_local(Duration::from_secs(15), move || {
            let Some(s) = weak_progress_tick.upgrade() else {
                return glib::ControlFlow::Break;
            };
            if s.root_stack.visible_child_name().as_deref() == Some("studio") {
                let (top_view, main_view, sidebar_open, selected) = {
                    let st = s.state.borrow();
                    (
                        st.top_view,
                        st.main_view,
                        st.ticket_sidebar_open,
                        st.selected_ticket.is_some(),
                    )
                };
                if top_view == TopView::Board {
                    if main_view == MainView::Board {
                        s.render_board_view();
                    }
                    if selected && (main_view == MainView::Ticket || sidebar_open) {
                        s.sync_ticket_view(false);
                    }
                }
            }
            glib::ControlFlow::Continue
        });

        // Insights and Research do not need the light status poll's cadence.
        // See REGRESSIONS.md: "Insights polling must not rescan the board".
        let weak_report_poll = Rc::downgrade(&studio);
        glib::timeout_add_local(REPORT_POLL_INTERVAL, move || {
            let Some(s) = weak_report_poll.upgrade() else {
                return glib::ControlFlow::Break;
            };
            if s.root_stack.visible_child_name().as_deref() == Some("studio") {
                let top_view = s.state.borrow().top_view;
                match top_view {
                    TopView::Insights => s.refresh_insights(),
                    TopView::Research => {
                        s.refresh_research();
                        s.reprobe_research_staff();
                    }
                    _ => {}
                }
            }
            glib::ControlFlow::Continue
        });

        // Faster 2s poll while a lab job is actively queued or running.
        let weak_job_poll = Rc::downgrade(&studio);
        glib::timeout_add_local(Duration::from_secs(2), move || {
            let Some(s) = weak_job_poll.upgrade() else {
                return glib::ControlFlow::Break;
            };
            if s.root_stack.visible_child_name().as_deref() == Some("studio") {
                let active_bids: Vec<i64> = s
                    .state
                    .borrow()
                    .jobs_by_board
                    .iter()
                    .filter_map(|(&bid, jobs)| jobs.iter().any(Job::is_active).then_some(bid))
                    .collect();
                for bid in active_bids {
                    s.refresh_board_jobs(bid);
                }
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

    pub(super) fn set_top_view(self: &Rc<Self>, view: TopView) {
        self.state.borrow_mut().top_view = view;
        set_active(
            &[
                self.tab_board_btn.clone(),
                self.tab_progress_btn.clone(),
                self.tab_labs_btn.clone(),
                self.tab_insights_btn.clone(),
                self.tab_research_btn.clone(),
            ],
            match view {
                TopView::Board => Some(0),
                TopView::Progress => Some(1),
                TopView::Labs => Some(2),
                TopView::Insights => Some(3),
                TopView::Research => Some(4),
            },
        );
        let name = match view {
            TopView::Board => "board",
            TopView::Progress => "progress",
            TopView::Labs => "labs",
            TopView::Insights => "insights",
            TopView::Research => "research",
        };
        self.view_stack.set_visible_child_name(name);
        self.view_toggle.set_visible(view == TopView::Board);
        self.new_ticket_btn.set_visible(view == TopView::Board);
        self.filter_btn.set_visible(true);
        match view {
            TopView::Progress => {
                self.render_progress_page();
                self.refresh_progress_and_labs();
            }
            TopView::Labs => {
                self.render_labs_page();
                self.refresh_progress_and_labs();
            }
            TopView::Insights => {
                self.render_insights_page();
                self.refresh_insights();
            }
            TopView::Research => {
                self.render_research_page();
                self.refresh_research();
            }
            TopView::Board => {
                self.render_tickets_list();
                self.refresh_worker_models();
            }
        }
    }
}
