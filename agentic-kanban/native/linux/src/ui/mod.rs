mod board;
mod chart;
mod confirm_modal;
mod dialogs;
mod director;
mod director_prefs;
mod form_modal;
mod insights;
mod labs;
mod overview;
mod progress;
mod progress_actions;
mod progress_compare;
mod report_load;
mod research;
mod terminal_prefs;
mod ticket;
mod usage_rings;
mod widgets;

use crate::api::{
    activity_label, api_version_banner, format_duration, run_sse_stream, worker_duration_seconds,
    ApiClient, Board, BoardState, DirectorStatus, FileTicket, HarnessUsage, InboxItem,
    InsightsResponse, Job, Lab, PRDetail, ProgressStill, QueueSummary, ResearchReport,
    ResearchReportSummary, SessionDiff, SseNotification, TaskRun, UsageResponse, UsageWorker,
};
use crate::config::{normalize_server_url, AppConfig, SUGGESTED_LOCAL_URL};
use crate::protocol::{director_boards, pick_director_board, project_boards_for, staff_board};
use crate::shortcuts;
use board::{build_board_view, BoardViewWidgets};
use dialogs::{
    build_api_version_banner, build_offline_page, build_settings_overlay, build_setup_page,
    ApiVersionBanner, OfflineWidgets, SettingsOverlay, SetupWidgets,
};
use director::{
    build_director_pane, clamp_director_height, DirectorWidgets, StaffProbe,
    DIRECTOR_DEFAULT_HEIGHT,
};
use director_prefs::{build_brief_editor, BriefEditor, DirectorPrefs};
use form_modal::{build_form_modal, FieldSpec, FormModal};
use gtk4::gdk;
use gtk4::gio;
use gtk4::glib;
use gtk4::prelude::*;
use insights::{
    build_insights_page, insights_window_hours, InsightsWidgets, DEFAULT_INSIGHTS_HOURS,
};
use labs::{build_labs_page, LabsWidgets};
use overview::{build_overview_pane, OverviewWidgets, OVERVIEW_WIDTH};
use progress::{
    build_progress_page, ProgressPairKey, ProgressSidebarKey, ProgressStripKey, ProgressWidgets,
};
use report_load::{Generation, Load};
use research::{build_research_page, HandoffDraft, ResearchWidgets};
use std::cell::{Cell, OnceCell, RefCell};
use std::collections::HashMap;
use std::rc::Rc;
use std::time::{Duration, Instant};
use ticket::{build_ticket_pane, TicketWidgets};
use tokio::runtime::Handle as TokioHandle;
use tokio::sync::mpsc;
use usage_rings::UsageRingsWidget;
use widgets::{
    filter_summary_label, flush_dropdown, set_active, sliders_icon, studio_dropdown,
    style_dropdown, underline_tabs,
};

const REPORT_POLL_INTERVAL: Duration = Duration::from_secs(30);
const IMAGE_RETRY_COOLDOWN: Duration = Duration::from_secs(30);
/// Below this window width the header status chip uses its compact label.
const QUEUE_CHIP_COMPACT_WIDTH: i32 = 1100;

/// Modifiers that participate in shortcut matching (lock keys ignored).
const SHORTCUT_MODIFIERS: gdk::ModifierType = gdk::ModifierType::CONTROL_MASK
    .union(gdk::ModifierType::SHIFT_MASK)
    .union(gdk::ModifierType::ALT_MASK)
    .union(gdk::ModifierType::SUPER_MASK)
    .union(gdk::ModifierType::HYPER_MASK)
    .union(gdk::ModifierType::META_MASK);

/// Default width of the ticket sidebar docked over the Board view.
pub(super) const TICKET_SIDEBAR_DEFAULT_WIDTH: i32 = 560;
/// Smallest width the ticket sidebar can be dragged to.
pub(super) const TICKET_SIDEBAR_MIN_WIDTH: i32 = 360;
/// Board width kept visible beside the ticket sidebar.
pub(super) const BOARD_MIN_WIDTH_WITH_SIDEBAR: i32 = 280;

/// Keeps the ticket sidebar readable while leaving the board usable.
pub(super) fn clamp_ticket_sidebar_width(width: i32, available: i32) -> i32 {
    let max = (available - BOARD_MIN_WIDTH_WITH_SIDEBAR).max(TICKET_SIDEBAR_MIN_WIDTH);
    width.clamp(TICKET_SIDEBAR_MIN_WIDTH, max)
}

/// Width the ticket overlay child should occupy in the main section for the
/// current view. Board view clamps the remembered width so the board stays
/// usable; Ticket view fills the space beside the fixed overview column.
pub(super) fn ticket_sidebar_view_width(
    main_view: MainView,
    sidebar_open: bool,
    total: i32,
    wanted: i32,
) -> i32 {
    if total <= 0 {
        return 0;
    }
    match main_view {
        MainView::Board if sidebar_open => clamp_ticket_sidebar_width(wanted, total),
        MainView::Board => 0,
        MainView::Ticket => (total - OVERVIEW_WIDTH).max(0),
    }
}

/// Exact right-docked rectangle for the ticket overlay child. `GtkOverlay`
/// honours this allocation over the child's natural width, so long ticket
/// content can't push the drawer wider or over the overview column.
pub(super) fn ticket_sidebar_rect(
    total_width: i32,
    total_height: i32,
    width: i32,
) -> gdk::Rectangle {
    let overlay_width = total_width.max(0);
    let width = width.clamp(0, overlay_width);
    gdk::Rectangle::new(overlay_width - width, 0, width, total_height.max(0))
}

/// Applies a ticket selection in the current main view: the Board view opens
/// (or keeps) the ticket sidebar, while the Ticket view keeps its existing
/// sidebar-open state. Returns whether the selected ticket changed.
pub(super) fn select_ticket_state(
    main_view: MainView,
    selected: &mut Option<SelectedTicket>,
    sidebar_open: &mut bool,
    next: SelectedTicket,
) -> bool {
    let changed = selected.as_ref() != Some(&next);
    *selected = Some(next);
    if main_view == MainView::Board {
        *sidebar_open = true;
    }
    changed
}

/// Clears the selected ticket and closes the ticket sidebar. Returns whether
/// anything changed.
pub(super) fn close_ticket_state(
    selected: &mut Option<SelectedTicket>,
    sidebar_open: &mut bool,
) -> bool {
    let changed = selected.is_some() || *sidebar_open;
    *selected = None;
    *sidebar_open = false;
    changed
}

/// The placeholder for an attachment whose file the server no longer has
/// (HTTP 404). Progress leaves such stills out instead of showing it.
pub(super) const IMAGE_MISSING: &str = "File missing";

#[derive(Clone)]
pub(super) enum ImageCacheEntry {
    Loaded(gdk::Texture),
    Failed {
        message: &'static str,
        failed_at: Instant,
    },
}

pub(super) struct PendingImageTarget {
    picture: glib::WeakRef<gtk4::Picture>,
    empty_label: Option<glib::WeakRef<gtk4::Label>>,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub(super) struct BoardCardKey {
    pub board_id: i64,
    pub ticket_id: i64,
    pub title: String,
    pub project_label: Option<String>,
    pub labels: Vec<String>,
    pub reporter: String,
    pub badge_text: Option<String>,
    pub badge_class: Option<&'static str>,
    pub badge_tooltip: Option<String>,
    pub badge_harness: Option<String>,
    pub selected: bool,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub(super) struct BoardColumnKey {
    pub name: String,
    pub cards: Vec<BoardCardKey>,
}

pub(super) type OverviewFiltersKey = (Vec<(Option<i64>, String)>, Option<i64>);

#[derive(Clone, Debug, PartialEq, Eq)]
pub(super) struct OverviewTicketKey {
    pub board_id: i64,
    pub ticket_id: i64,
    pub title: String,
    pub badge_label: Option<String>,
    pub badge_class: Option<&'static str>,
    pub badge_tooltip: Option<String>,
    pub badge_harness: Option<String>,
    pub selected: bool,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub(super) struct OverviewColumnKey {
    pub name: String,
    pub tickets: Vec<OverviewTicketKey>,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub(super) struct OverviewBoardKey {
    pub label: String,
    pub columns: Vec<OverviewColumnKey>,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub(super) struct ProgressThumbKey {
    pub board_id: i64,
    pub slug: String,
    pub index: usize,
    pub version: String,
    pub title: String,
    pub is_current: bool,
}

pub(super) type ResearchDocKey = (i64, String, Option<ResearchReport>, Option<String>);

#[derive(Clone, Debug, PartialEq, Eq)]
pub(super) struct LabListItemKey {
    pub board_id: i64,
    pub name: String,
    pub display_name: String,
    pub board_label: String,
    pub selected: bool,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub(super) struct TicketInfoKey {
    pub board_id: i64,
    pub ticket_id: i64,
    pub col_name: String,
    pub slug: String,
    pub session_status: Option<String>,
    pub open_question: Option<String>,
    /// Whether the ticket's `.board/` file has loaded (notes say "Loading…"
    /// until then).
    pub file_loaded: bool,
    pub reporter: String,
    pub labels: Vec<String>,
    pub body_text: String,
    /// The latest notes, as (author, at, text).
    pub notes: Vec<(String, String, String)>,
    pub stills: crate::ticket_view::StillPair,
    /// The still on show (A or B per the toggle).
    pub shown: Option<crate::ticket_view::Still>,
    /// Whether the shown still's texture is cached, so a finished load
    /// re-renders.
    pub still_loaded: bool,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub(super) enum TicketDiffState {
    Loading,
    NoSession,
    Loaded(SessionDiff),
    Error(String),
}

#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub(super) struct TicketTasksData {
    pub loaded: bool,
    pub jobs: Vec<Job>,
    pub task_runs: Vec<TaskRun>,
    pub pr_detail: Option<PRDetail>,
    pub error: Option<String>,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub(super) struct TicketDiffKey {
    pub board_id: i64,
    pub ticket_id: i64,
    pub state: TicketDiffState,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub(super) struct TicketTasksKey {
    pub board_id: i64,
    pub ticket_id: i64,
    pub loaded: bool,
    pub rows: Vec<crate::ticket_view::TaskRow>,
    pub error: Option<String>,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub(super) struct SelectedTicket {
    pub board_id: i64,
    pub ticket_id: i64,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(super) enum TicketTab {
    /// The worker's agent terminal.
    Agent,
    /// A plain shell in the ticket's worktree.
    Terminal,
    /// Unified diff of the ticket branch against its base branch.
    Diff,
    /// Jobs, task runs, and checks for the ticket.
    Tasks,
    Info,
}

impl TicketTab {
    /// Tab order in the ticket header, used when cycling tabs.
    pub const ALL: [TicketTab; 5] = [
        TicketTab::Agent,
        TicketTab::Terminal,
        TicketTab::Diff,
        TicketTab::Tasks,
        TicketTab::Info,
    ];

    fn index(self) -> usize {
        Self::ALL.iter().position(|tab| *tab == self).unwrap_or(0)
    }

    pub(super) fn stepped(self, delta: i32) -> Self {
        let len = Self::ALL.len() as i32;
        let next = (self.index() as i32 + delta).rem_euclid(len) as usize;
        Self::ALL[next]
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum FormModalKind {
    NewTicket,
    NewBoard,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub(super) enum DirectorTab {
    /// The director agent's terminal.
    Director,
    /// A plain shell at the director board's checkout.
    Terminal,
    /// One of the board's configured staff agents' terminals.
    Staff(String),
}

/// What the main section above the director shows.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(super) enum MainView {
    /// The board's columns with ticket cards.
    Board,
    /// The overview list beside the selected ticket.
    Ticket,
}

impl MainView {
    fn toggled(self) -> Self {
        match self {
            MainView::Board => MainView::Ticket,
            MainView::Ticket => MainView::Board,
        }
    }

    fn page_name(self) -> &'static str {
        match self {
            MainView::Board => "board",
            MainView::Ticket => "ticket",
        }
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum TopView {
    Board,
    Progress,
    Labs,
    Insights,
    Research,
}

fn report_time() -> String {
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

fn show_report_warning(retry: &gtk4::Button, warnings: Vec<String>) {
    retry.set_visible(!warnings.is_empty());
    retry.set_label(&format!("{} · Retry", warnings.join("\n")));
}

pub(super) struct AppState {
    pub config: AppConfig,
    pub server_override: Option<String>,
    pub api: Option<ApiClient>,
    pub boards: Vec<Board>,
    pub board_states: HashMap<i64, BoardState>,
    pub progress_by_board: HashMap<i64, Vec<ProgressStill>>,
    connection: Generation,
    research_batch: Generation,
    insights_by_board: HashMap<(i64, i64), Load<InsightsResponse>>,
    pub insights_hours: i64,
    research_by_board: HashMap<i64, Load<Vec<ResearchReportSummary>>>,
    pub research_selected: Option<(i64, String)>,
    research_reports: HashMap<(i64, String), Load<ResearchReport>>,
    pub labs_by_board: HashMap<i64, Vec<Lab>>,
    pub jobs_by_board: HashMap<i64, Vec<Job>>,
    pub progress_selected_camera: Option<String>,
    pub progress_selected_version: Option<usize>,
    pub labs_selected: Option<(i64, String)>,
    pub lab_param_values: HashMap<(i64, String), serde_json::Map<String, serde_json::Value>>,
    pub lab_run_submitting: bool,
    pub lab_run_error: Option<String>,
    pub director_board: Option<Board>,
    pub director_status: Option<DirectorStatus>,
    pub global_paused: Option<bool>,
    pub queue_summary: Option<QueueSummary>,
    pub usage: Option<UsageResponse>,
    pub inbox: Vec<InboxItem>,
    pub selected_project_filter: Option<i64>,
    pub selected_label_filter: Option<String>,
    pub selected_reporter_filter: Option<String>,
    pub selected_ticket: Option<SelectedTicket>,
    pub selected_file_ticket: Option<FileTicket>,
    pub selected_diff: Option<TicketDiffState>,
    pub selected_tasks: Option<TicketTasksData>,
    pub ticket_tab: TicketTab,
    pub director_tab: DirectorTab,
    pub top_view: TopView,
    pub main_view: MainView,
    /// Whether the ticket sidebar is docked beside the Board view.
    pub ticket_sidebar_open: bool,
    pub director_folded: bool,
    pub director_fullscreen: bool,
    pub sse_abort: Option<tokio::task::AbortHandle>,
    pub sse_board_ids: Vec<i64>,
}

impl AppState {
    /// The project board whose staff and research the user is working with.
    /// Director routing stays on `director_board` independently.
    pub(super) fn staff_board(&self) -> Option<Board> {
        staff_board(
            &self.boards,
            self.director_board.as_ref(),
            self.selected_project_filter,
        )
    }
}

pub struct StudioWindow {
    window: gtk4::ApplicationWindow,
    tokio: TokioHandle,
    state: RefCell<AppState>,
    /// This window, for callbacks made from `&self` methods.
    self_weak: std::rc::Weak<Self>,

    // Top bar
    tab_board_btn: gtk4::Button,
    tab_progress_btn: gtk4::Button,
    tab_labs_btn: gtk4::Button,
    tab_insights_btn: gtk4::Button,
    tab_research_btn: gtk4::Button,
    view_toggle: gtk4::Box,
    view_board_btn: gtk4::Button,
    view_ticket_btn: gtk4::Button,
    project_filter_dropdown: gtk4::DropDown,
    label_filter_dropdown: gtk4::DropDown,
    reporter_filter_dropdown: gtk4::DropDown,
    filter_btn: gtk4::MenuButton,
    queue_chip_btn: gtk4::MenuButton,
    queue_chip_label: gtk4::Label,
    queue_chip_compact: Cell<bool>,
    usage_rings: UsageRingsWidget,
    queue_popover: gtk4::Popover,
    queue_popover_box: gtk4::Box,
    last_queue_popover_key: RefCell<Option<String>>,
    settings_btn: gtk4::Button,

    /// Shown while the server speaks another API version than this app.
    api_banner: ApiVersionBanner,

    // Top-level stack: "setup", "offline", "studio"
    root_stack: gtk4::Stack,
    // Studio view stack: "board", "progress", "labs"
    view_stack: gtk4::Stack,
    offline: OfflineWidgets,
    settings: SettingsOverlay,
    /// The Settings overlay's Director section, once built.
    director_prefs: OnceCell<DirectorPrefs>,
    brief_editor: BriefEditor,
    form_modal: FormModal,
    form_modal_kind: Cell<FormModalKind>,

    // Studio shell: main section (board with floating ticket sidebar, or
    // overview + ticket) over the director.
    main_overlay: gtk4::Overlay,
    main_left_stack: gtk4::Stack,
    /// The floating ticket sidebar docked on the right edge of the Board
    /// view, holding its drag handle beside the ticket pane.
    sidebar_root: gtk4::Box,
    sidebar_handle: gtk4::Box,
    /// Current right-docked allocation width of the ticket sidebar.
    sidebar_alloc_width: Cell<i32>,
    studio_paned: gtk4::Paned,
    board_view: BoardViewWidgets,
    director: DirectorWidgets,
    overview: OverviewWidgets,
    ticket: TicketWidgets,
    progress: ProgressWidgets,
    labs: LabsWidgets,
    insights: InsightsWidgets,
    research: ResearchWidgets,
    /// Paned height the divider was last placed for; a position change at
    /// the same height is a user drag, one at a new height is a resize.
    director_paned_height: Cell<i32>,
    /// Set while the app itself moves the divider, so that isn't saved.
    director_height_applying: Cell<bool>,
    director_height_save: RefCell<Option<glib::SourceId>>,
    sidebar_width_save: RefCell<Option<glib::SourceId>>,

    // Sync guards & cached UI keys
    project_filter_ids: RefCell<Vec<Option<i64>>>,
    project_filter_labels: RefCell<Vec<String>>,
    label_filter_ids: RefCell<Vec<Option<String>>>,
    label_filter_labels: RefCell<Vec<String>>,
    reporter_filter_ids: RefCell<Vec<Option<String>>>,
    reporter_filter_labels: RefCell<Vec<String>>,
    updating_filter: RefCell<bool>,
    director_busy: Cell<bool>,
    /// Board id + staff names the dock's staff tabs were built for.
    staff_tabs_key: RefCell<Option<(i64, Vec<String>)>>,
    /// Board id + staff tab + director running state last probed for liveness.
    last_staff_probe: RefCell<Option<(i64, String, bool)>>,
    last_rendered_inbox: RefCell<(Option<i64>, Vec<InboxItem>)>,
    last_rendered_board: RefCell<Option<Vec<BoardColumnKey>>>,
    last_rendered_overview_filters: RefCell<Option<OverviewFiltersKey>>,
    last_rendered_overview: RefCell<Option<Vec<OverviewBoardKey>>>,
    last_rendered_ticket_info: RefCell<Option<TicketInfoKey>>,
    last_rendered_ticket_diff: RefCell<Option<TicketDiffKey>>,
    last_rendered_ticket_tasks: RefCell<Option<TicketTasksKey>>,
    updating_progress_scrubber: RefCell<bool>,
    last_rendered_progress_thumbs: RefCell<Option<ProgressStripKey>>,
    last_rendered_progress_pairs: RefCell<Option<Vec<ProgressPairKey>>>,
    last_rendered_progress_sidebar: RefCell<Option<ProgressSidebarKey>>,
    last_rendered_insights: RefCell<Option<(i64, i64, InsightsResponse)>>,
    last_rendered_research_list: RefCell<Option<(bool, Vec<research::ResearchListItemKey>)>>,
    last_rendered_research_doc: RefCell<Option<ResearchDocKey>>,
    research_staff_names: RefCell<Vec<String>>,
    research_staff_choice: RefCell<Option<String>>,
    research_staff_probe_key: RefCell<Option<(i64, String)>>,
    research_staff_probe_gen: Cell<u64>,
    research_staff_probe: Cell<StaffProbe>,
    research_handoff_draft: RefCell<HandoffDraft>,
    updating_research_staff: Cell<bool>,
    last_rendered_labs_list: RefCell<Option<(bool, Vec<LabListItemKey>)>>,
    last_rendered_lab_params: RefCell<Option<(i64, String)>>,
    image_cache: RefCell<HashMap<String, ImageCacheEntry>>,
    image_in_flight: RefCell<HashMap<String, Vec<PendingImageTarget>>>,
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

        let (
            nav_box,
            [tab_board_btn, tab_progress_btn, tab_labs_btn, tab_insights_btn, tab_research_btn],
        ) = underline_tabs(["STUDIO", "PROGRESS", "LABS", "INSIGHTS", "RESEARCH"]);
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

        let top_spacer = gtk4::Box::builder().hexpand(true).build();

        let right_box = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .spacing(16)
            .valign(gtk4::Align::Center)
            .build();

        let queue_popover_box = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .spacing(8)
            .margin_top(8)
            .margin_bottom(8)
            .margin_start(8)
            .margin_end(8)
            .width_request(360)
            .build();
        let queue_scroll = gtk4::ScrolledWindow::builder()
            .hscrollbar_policy(gtk4::PolicyType::Never)
            .vscrollbar_policy(gtk4::PolicyType::Automatic)
            .propagate_natural_height(true)
            .max_content_height(520)
            .min_content_width(360)
            .child(&queue_popover_box)
            .build();
        let queue_popover = gtk4::Popover::builder()
            .child(&queue_scroll)
            .has_arrow(false)
            .build();
        let usage_rings = UsageRingsWidget::new();
        usage_rings.update(None);
        let queue_chip_label = gtk4::Label::builder()
            .label("○ IDLE · READY 0")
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
        top_bar.append(&filter_btn);
        top_bar.append(&view_toggle);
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
            .halign(gtk4::Align::End)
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
            filter_btn,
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
            last_rendered_inbox: RefCell::new((None, Vec::new())),
            last_rendered_board: RefCell::new(None),
            last_rendered_overview_filters: RefCell::new(None),
            last_rendered_overview: RefCell::new(None),
            last_rendered_ticket_info: RefCell::new(None),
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

    fn set_top_view(self: &Rc<Self>, view: TopView) {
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

    /// Switches the main section between Board view and Sidebar + ticket view.
    pub(super) fn set_main_view(self: &Rc<Self>, view: MainView) {
        let was_fullscreen = {
            let mut st = self.state.borrow_mut();
            st.main_view = view;
            st.director_fullscreen
        };
        set_active(
            &[self.view_board_btn.clone(), self.view_ticket_btn.clone()],
            Some(match view {
                MainView::Board => 0,
                MainView::Ticket => 1,
            }),
        );
        self.apply_main_view_layout();
        if was_fullscreen {
            self.set_director_fullscreen(false);
        }
        self.render_tickets_list();
    }

    /// Places the overview/board and floating ticket sidebar for the current
    /// main view. Board view hides the sidebar when closed and docks it over
    /// the board's right edge with a left-edge drag handle when open; Ticket
    /// view keeps the overview list in the fixed left column and the ticket
    /// fills the area beside it.
    pub(super) fn apply_main_view_layout(self: &Rc<Self>) {
        let (view, sidebar_open) = {
            let st = self.state.borrow();
            (st.main_view, st.ticket_sidebar_open)
        };
        match view {
            MainView::Board => {
                self.main_left_stack
                    .set_visible_child_name(MainView::Board.page_name());
                self.sidebar_root.set_visible(sidebar_open);
                self.ticket.root.set_visible(sidebar_open);
                self.ticket.expand_btn.set_visible(sidebar_open);
                self.sidebar_handle.set_visible(true);
                if sidebar_open {
                    self.apply_sidebar_width();
                } else {
                    self.set_sidebar_alloc_width(0);
                }
            }
            MainView::Ticket => {
                self.main_left_stack
                    .set_visible_child_name(MainView::Ticket.page_name());
                self.sidebar_root.set_visible(true);
                self.ticket.root.set_visible(true);
                self.ticket.expand_btn.set_visible(false);
                self.sidebar_handle.set_visible(false);
                self.apply_ticket_view_width();
            }
        }
        self.main_overlay.queue_allocate();
    }

    /// Width the ticket sidebar should have: remembered, or the default.
    fn wanted_ticket_sidebar_width(&self) -> i32 {
        self.state
            .borrow()
            .config
            .ticket_sidebar_width
            .unwrap_or(TICKET_SIDEBAR_DEFAULT_WIDTH)
    }

    /// Stores the exact right-docked width for the overlay child and queues a
    /// new allocation; the child's natural width never overrides this.
    fn set_sidebar_alloc_width(&self, width: i32) {
        let width = width.max(0);
        let changed = self.sidebar_alloc_width.replace(width) != width;
        self.sidebar_root.set_size_request(-1, -1);
        if changed {
            self.sidebar_root.queue_resize();
            self.main_overlay.queue_allocate();
        }
    }

    /// Sizes the floating sidebar to its remembered width, clamped so the
    /// board remains usable beside it.
    pub(super) fn apply_sidebar_width(&self) {
        let total = self.main_overlay.width();
        if total <= 0 {
            return;
        }
        let width = ticket_sidebar_view_width(
            MainView::Board,
            true,
            total,
            self.wanted_ticket_sidebar_width(),
        );
        self.set_sidebar_alloc_width(width);
    }

    /// Sizes the ticket pane beside the fixed overview column in Ticket view.
    fn apply_ticket_view_width(&self) {
        let total = self.main_overlay.width();
        if total <= 0 {
            return;
        }
        let width = ticket_sidebar_view_width(
            MainView::Ticket,
            true,
            total,
            self.wanted_ticket_sidebar_width(),
        );
        self.set_sidebar_alloc_width(width);
    }

    /// Re-applies the current view's width when the main area resizes.
    fn reapply_main_view_widths(&self) {
        let (view, sidebar_open) = {
            let st = self.state.borrow();
            (st.main_view, st.ticket_sidebar_open)
        };
        match view {
            MainView::Board if sidebar_open => self.apply_sidebar_width(),
            MainView::Ticket => self.apply_ticket_view_width(),
            _ => {}
        }
    }

    /// Keeps the Settings panel fitted to the window while it is open.
    fn wire_settings_fit(self: &Rc<Self>) {
        for prop in ["width", "height"] {
            let weak = Rc::downgrade(self);
            self.settings
                .backdrop
                .connect_notify_local(Some(prop), move |backdrop, _| {
                    let Some(s) = weak.upgrade() else { return };
                    if backdrop.is_visible() {
                        s.settings
                            .fit_to_window(backdrop.width(), backdrop.height());
                    }
                });
        }
    }

    /// Keeps the floating ticket sidebar at its remembered width as the
    /// window resizes, and remembers a new width only when the user drags the
    /// sidebar's left-edge handle.
    fn wire_sidebar_divider(self: &Rc<Self>) {
        let weak = Rc::downgrade(self);
        self.main_overlay
            .connect_get_child_position(move |overlay, _widget| {
                let s = weak.upgrade()?;
                Some(ticket_sidebar_rect(
                    overlay.width(),
                    overlay.height(),
                    s.sidebar_alloc_width.get(),
                ))
            });

        let weak = Rc::downgrade(self);
        self.main_overlay
            .connect_notify_local(Some("width"), move |overlay, _| {
                let Some(s) = weak.upgrade() else { return };
                if overlay.width() <= 0 {
                    return;
                }
                let weak = Rc::downgrade(&s);
                glib::idle_add_local_once(move || {
                    if let Some(s) = weak.upgrade() {
                        s.reapply_main_view_widths();
                    }
                });
            });

        let drag = gtk4::GestureDrag::new();
        let start_width = Rc::new(Cell::new(0));
        {
            let weak = Rc::downgrade(self);
            let start_width = Rc::clone(&start_width);
            drag.connect_drag_begin(move |_, _, _| {
                let Some(s) = weak.upgrade() else { return };
                let (view, sidebar_open) = {
                    let st = s.state.borrow();
                    (st.main_view, st.ticket_sidebar_open)
                };
                if view != MainView::Board || !sidebar_open {
                    return;
                }
                let wanted = s.wanted_ticket_sidebar_width();
                let total = s.main_overlay.width();
                let current = s.sidebar_alloc_width.get();
                start_width.set(if current > 0 {
                    current
                } else if total > 0 {
                    clamp_ticket_sidebar_width(wanted, total)
                } else {
                    wanted
                });
            });
        }
        {
            let weak = Rc::downgrade(self);
            let start_width = Rc::clone(&start_width);
            drag.connect_drag_update(move |_, offset_x, _| {
                let Some(s) = weak.upgrade() else { return };
                let (view, sidebar_open, top_view) = {
                    let st = s.state.borrow();
                    (st.main_view, st.ticket_sidebar_open, st.top_view)
                };
                if view != MainView::Board || !sidebar_open || top_view != TopView::Board {
                    return;
                }
                let total = s.main_overlay.width();
                if total <= 0 {
                    return;
                }
                let raw = start_width.get() - offset_x.round() as i32;
                let width = clamp_ticket_sidebar_width(raw, total);
                s.set_sidebar_alloc_width(width);
                if s.state.borrow().config.ticket_sidebar_width == Some(width) {
                    return;
                }
                s.state.borrow_mut().config.ticket_sidebar_width = Some(width);
                s.schedule_sidebar_width_save();
            });
        }
        self.sidebar_handle.add_controller(drag);
    }

    fn schedule_sidebar_width_save(self: &Rc<Self>) {
        if let Some(id) = self.sidebar_width_save.borrow_mut().take() {
            id.remove();
        }
        let weak = Rc::downgrade(self);
        let id = glib::timeout_add_local_once(Duration::from_millis(400), move || {
            let Some(s) = weak.upgrade() else { return };
            s.sidebar_width_save.borrow_mut().take();
            let _ = s.state.borrow().config.save();
        });
        *self.sidebar_width_save.borrow_mut() = Some(id);
    }

    /// Updates the active project filter and keeps both the top-bar dropdown
    /// and the overview sidebar filter links in sync.
    pub(super) fn set_project_filter(self: &Rc<Self>, chosen: Option<i64>) {
        {
            let mut st = self.state.borrow_mut();
            if st.selected_project_filter == chosen {
                return;
            }
            st.selected_project_filter = chosen;
            st.queue_summary = None;
        }
        *self.updating_filter.borrow_mut() = true;
        let idx = self
            .project_filter_ids
            .borrow()
            .iter()
            .position(|id| *id == chosen)
            .unwrap_or(0);
        self.project_filter_dropdown.set_selected(idx as u32);
        *self.updating_filter.borrow_mut() = false;
        self.render_filter_summary();

        self.render_queue_chip();
        self.render_tickets_list();
        self.render_progress_page();
        self.render_labs_page();
        self.render_insights_page();
        self.render_research_page();
        self.render_director();
        if self.state.borrow().top_view == TopView::Insights {
            self.refresh_insights();
        }
        if self.state.borrow().top_view == TopView::Research {
            self.refresh_research();
        }
        self.refresh_director_and_inbox();
    }

    /// Updates the Board view's label filter and re-renders open views.
    pub(super) fn set_label_filter(self: &Rc<Self>, chosen: Option<String>) {
        {
            let mut st = self.state.borrow_mut();
            if st.selected_label_filter == chosen {
                return;
            }
            st.selected_label_filter = chosen;
        }
        self.sync_dropdowns();
        self.render_tickets_list();
    }

    /// Updates the Board view's reporter filter and re-renders open views.
    pub(super) fn set_reporter_filter(self: &Rc<Self>, chosen: Option<String>) {
        {
            let mut st = self.state.borrow_mut();
            if st.selected_reporter_filter == chosen {
                return;
            }
            st.selected_reporter_filter = chosen;
        }
        self.sync_dropdowns();
        self.render_tickets_list();
    }

    /// Re-renders the currently visible board/overview view. Hidden tabs and
    /// subviews are skipped until the user switches back to them.
    pub(super) fn render_tickets_list(self: &Rc<Self>) {
        let (top_view, main_view) = {
            let st = self.state.borrow();
            (st.top_view, st.main_view)
        };
        if top_view != TopView::Board {
            return;
        }
        match main_view {
            MainView::Board => self.render_board_view(),
            MainView::Ticket => self.render_overview_list(),
        }
    }

    /// Bottom height the director should have: remembered, or the default.
    fn wanted_director_height(&self) -> i32 {
        self.state
            .borrow()
            .config
            .director_height
            .unwrap_or(DIRECTOR_DEFAULT_HEIGHT)
    }

    /// Moves the divider so the director is its remembered height.
    pub(super) fn apply_director_height(&self) {
        let total = self.studio_paned.height();
        if total <= 0 {
            return;
        }
        let height = clamp_director_height(self.wanted_director_height(), total);
        self.director_paned_height.set(total);
        self.director_height_applying.set(true);
        self.studio_paned.set_position(total - height);
        self.director_height_applying.set(false);
    }

    /// Keeps the director at its remembered height as the window resizes,
    /// and remembers a new height only when the user drags the divider.
    fn wire_director_divider(self: &Rc<Self>) {
        let weak = Rc::downgrade(self);
        self.studio_paned
            .connect_notify_local(Some("max-position"), move |paned, _| {
                let Some(s) = weak.upgrade() else { return };
                {
                    let st = s.state.borrow();
                    if paned.height() <= 0 || st.director_folded || st.director_fullscreen {
                        return;
                    }
                }
                // Defer: a position set inside size-allocate is applied next frame.
                let weak = Rc::downgrade(&s);
                glib::idle_add_local_once(move || {
                    if let Some(s) = weak.upgrade() {
                        let should_apply = {
                            let st = s.state.borrow();
                            !st.director_folded && !st.director_fullscreen
                        };
                        if should_apply {
                            s.apply_director_height();
                        }
                    }
                });
            });

        let weak = Rc::downgrade(self);
        self.studio_paned.connect_position_notify(move |paned| {
            let Some(s) = weak.upgrade() else { return };
            let total = paned.height();
            // Only a drag moves the divider without the paned changing
            // height; startup sizing and window resizes must not be saved.
            let (folded, fullscreen) = {
                let st = s.state.borrow();
                (st.director_folded, st.director_fullscreen)
            };
            if s.director_height_applying.get()
                || total <= 0
                || total != s.director_paned_height.get()
                || folded
                || fullscreen
                || !s.director.expanded_pane.is_visible()
                || !s.main_overlay.is_visible()
            {
                return;
            }
            let height = clamp_director_height(total - paned.position(), total);
            if s.state.borrow().config.director_height == Some(height) {
                return;
            }
            s.state.borrow_mut().config.director_height = Some(height);
            s.schedule_director_height_save();
        });
    }

    fn schedule_director_height_save(self: &Rc<Self>) {
        if let Some(id) = self.director_height_save.borrow_mut().take() {
            id.remove();
        }
        let weak = Rc::downgrade(self);
        let id = glib::timeout_add_local_once(Duration::from_millis(400), move || {
            let Some(s) = weak.upgrade() else { return };
            s.director_height_save.borrow_mut().take();
            let _ = s.state.borrow().config.save();
        });
        *self.director_height_save.borrow_mut() = Some(id);
    }

    pub(super) fn update_waiting_counter(&self, count: usize) {
        if count > 0 {
            self.director.strip_count_label.set_text(&count.to_string());
            self.director.strip_count_label.set_visible(true);
        } else {
            self.director.strip_count_label.set_text("");
            self.director.strip_count_label.set_visible(false);
        }
    }

    fn queue_board_ids(st: &AppState) -> Vec<i64> {
        if let Some(bid) = st.selected_project_filter {
            return vec![bid];
        }
        let mut ids: Vec<i64> = project_boards_for(&st.boards, st.director_board.as_ref())
            .into_iter()
            .map(|b| b.id)
            .collect();
        if let Some(dir) = st.director_board.as_ref() {
            if !ids.contains(&dir.id) {
                ids.insert(0, dir.id);
            }
        }
        ids
    }

    fn inbox_board_ids(st: &AppState) -> Vec<i64> {
        let mut ids = Vec::new();
        if let Some(dir) = st.director_board.as_ref() {
            ids.push(dir.id);
        }
        for b in project_boards_for(&st.boards, st.director_board.as_ref()) {
            if !ids.contains(&b.id) {
                ids.push(b.id);
            }
        }
        ids
    }

    fn effective_queue_summary(st: &AppState) -> Option<QueueSummary> {
        if let Some(q) = &st.queue_summary {
            return Some(q.clone());
        }
        let ids = Self::queue_board_ids(st);
        let states: Vec<&BoardState> = ids
            .iter()
            .filter_map(|id| st.board_states.get(id))
            .collect();
        if states.is_empty() {
            return None;
        }
        let primary_id = st
            .selected_project_filter
            .or_else(|| st.director_board.as_ref().map(|b| b.id))
            .unwrap_or(states[0].board.id);
        Some(QueueSummary::from_board_states(
            primary_id,
            &states,
            st.director_status.as_ref(),
        ))
    }

    pub(super) fn render_queue_chip(&self) {
        let (summary, usage) = {
            let st = self.state.borrow();
            (Self::effective_queue_summary(&st), st.usage.clone())
        };
        for cls in [
            "queue-running",
            "queue-stalled",
            "queue-stalled-critical",
            "queue-idle",
        ] {
            self.queue_chip_btn.remove_css_class(cls);
        }
        self.usage_rings.update(usage.as_ref());
        let compact = self.queue_chip_should_compact();
        self.queue_chip_compact.set(compact);
        let Some(q) = summary else {
            self.queue_chip_label.set_text(if compact {
                "○ IDLE · R0"
            } else {
                "○ IDLE · READY 0"
            });
            self.queue_chip_btn.add_css_class("queue-idle");
            self.queue_chip_btn
                .set_tooltip_text(Some("Agent status and usage"));
            self.render_queue_popover_if_visible(None, usage.as_ref());
            return;
        };
        self.queue_chip_label.set_text(&if compact {
            q.compact_chip_label()
        } else {
            q.chip_label()
        });
        self.queue_chip_btn.add_css_class(q.chip_css_class());
        self.queue_chip_btn
            .set_tooltip_text(Some(&q.chip_tooltip()));
        self.render_queue_popover_if_visible(Some(&q), usage.as_ref());
    }

    fn queue_chip_should_compact(&self) -> bool {
        let width = self.window.width();
        width > 0 && width < QUEUE_CHIP_COMPACT_WIDTH
    }

    fn render_queue_popover_if_visible(
        &self,
        q: Option<&QueueSummary>,
        usage: Option<&UsageResponse>,
    ) {
        if self.queue_popover.is_visible() {
            self.render_queue_popover(q, usage);
        } else {
            *self.last_queue_popover_key.borrow_mut() = None;
        }
    }

    fn render_queue_popover(&self, q: Option<&QueueSummary>, usage: Option<&UsageResponse>) {
        let usage_key = usage.map(UsageResponse::popover_cache_key);
        let key = format!("{q:?}|{usage_key:?}");
        if self.last_queue_popover_key.borrow().as_deref() == Some(key.as_str()) {
            return;
        }
        *self.last_queue_popover_key.borrow_mut() = Some(key);
        let bx = &self.queue_popover_box;
        while let Some(child) = bx.first_child() {
            bx.remove(&child);
        }

        let queue_heading = gtk4::Label::builder()
            .label("AGENT STATUS")
            .css_classes(["usage-section-label"])
            .halign(gtk4::Align::Start)
            .build();
        bx.append(&queue_heading);

        if let Some(q) = q {
            let state = if q.state.is_empty() {
                "idle"
            } else {
                q.state.as_str()
            };
            let reviewing = if q.reviewing_workers > 0 {
                format!(" · {} REVIEWING", q.reviewing_workers)
            } else {
                String::new()
            };
            let state_line = gtk4::Label::builder()
                .label(format!(
                    "{} · READY {} · {}/{} slots{}",
                    state.to_ascii_uppercase(),
                    q.ready_count,
                    q.active_workers,
                    q.slots.max(1),
                    reviewing
                ))
                .css_classes(["usage-row"])
                .halign(gtk4::Align::Start)
                .build();
            bx.append(&state_line);
            if !q.reason.is_empty() {
                let reason = gtk4::Label::builder()
                    .label(&q.reason)
                    .css_classes(["usage-dim"])
                    .halign(gtk4::Align::Start)
                    .wrap(true)
                    .xalign(0.0)
                    .build();
                bx.append(&reason);
            }
        } else {
            let idle = gtk4::Label::builder()
                .label("○ IDLE · READY 0")
                .css_classes(["usage-row"])
                .halign(gtk4::Align::Start)
                .build();
            bx.append(&idle);
        }

        bx.append(&gtk4::Separator::new(gtk4::Orientation::Horizontal));

        let harness_heading = gtk4::Label::builder()
            .label("HARNESSES")
            .css_classes(["usage-section-label"])
            .halign(gtk4::Align::Start)
            .build();
        bx.append(&harness_heading);

        let harnesses: Vec<HarnessUsage> = usage.map(|u| u.harnesses.clone()).unwrap_or_default();
        if harnesses.is_empty() {
            let none = gtk4::Label::builder()
                .label("Usage unavailable (server older than this app?)")
                .css_classes(["usage-dim"])
                .halign(gtk4::Align::Start)
                .wrap(true)
                .xalign(0.0)
                .build();
            bx.append(&none);
        } else {
            for h in &harnesses {
                let row = gtk4::Box::builder()
                    .orientation(gtk4::Orientation::Horizontal)
                    .spacing(8)
                    .css_classes(["usage-row"])
                    .build();
                let chip = gtk4::Label::builder()
                    .label(h.chip_text())
                    .css_classes(if h.warning() {
                        vec!["usage-warning"]
                    } else {
                        vec!["text-primary"]
                    })
                    .halign(gtk4::Align::Start)
                    .hexpand(true)
                    .xalign(0.0)
                    .build();
                row.append(&chip);
                if let Some(p) = &h.plan {
                    let seen = p.last_seen_text();
                    if !seen.is_empty() {
                        let tag = gtk4::Label::builder()
                            .label("last seen")
                            .css_classes(["usage-dim"])
                            .halign(gtk4::Align::End)
                            .build();
                        row.append(&tag);
                    }
                }
                row.set_tooltip_text(Some(&h.tooltip()));
                bx.append(&row);
            }
        }

        bx.append(&gtk4::Separator::new(gtk4::Orientation::Horizontal));

        let mut groups = usage.map(UsageResponse::worker_groups).unwrap_or_default();
        if groups.is_empty() {
            if let Some(q) = q {
                groups = q.fallback_worker_groups();
            }
        }
        let worker_count: usize = groups.iter().map(|g| g.workers.len()).sum();
        let workers_heading = gtk4::Label::builder()
            .label(format!("RUNNING WORKERS · {worker_count}"))
            .css_classes(["usage-section-label"])
            .halign(gtk4::Align::Start)
            .build();
        bx.append(&workers_heading);

        if groups.is_empty() {
            let none = gtk4::Label::builder()
                .label("No running workers")
                .css_classes(["usage-dim"])
                .halign(gtk4::Align::Start)
                .build();
            bx.append(&none);
        } else {
            for group in groups {
                let group_label = gtk4::Label::builder()
                    .label(format!("{} · {}", group.label, group.workers.len()))
                    .css_classes(["usage-dim"])
                    .halign(gtk4::Align::Start)
                    .build();
                bx.append(&group_label);
                for w in group.workers {
                    bx.append(&self.worker_row(&w));
                }
            }
        }
    }

    fn worker_row(&self, w: &UsageWorker) -> gtk4::Button {
        let row = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .spacing(2)
            .build();
        let title_text = if !w.title.is_empty() {
            w.title.clone()
        } else if !w.slug.is_empty() {
            w.slug.clone()
        } else {
            format!("Session {}", w.session_id)
        };
        let title = gtk4::Label::builder()
            .label(&title_text)
            .css_classes(["usage-worker-title"])
            .halign(gtk4::Align::Start)
            .xalign(0.0)
            .ellipsize(gtk4::pango::EllipsizeMode::End)
            .max_width_chars(44)
            .build();
        let meta_parts: Vec<String> = vec![
            w.project.clone(),
            activity_label(&w.activity),
            format_duration(worker_duration_seconds(w)),
        ]
        .into_iter()
        .filter(|s| !s.is_empty())
        .collect();
        let meta = gtk4::Label::builder()
            .label(meta_parts.join(" · "))
            .css_classes(["usage-worker-meta"])
            .halign(gtk4::Align::Start)
            .xalign(0.0)
            .ellipsize(gtk4::pango::EllipsizeMode::End)
            .max_width_chars(52)
            .build();
        row.append(&title);
        row.append(&meta);

        let btn = gtk4::Button::builder()
            .child(&row)
            .css_classes(["usage-worker-row"])
            .tooltip_text("Open this ticket")
            .build();
        let board_id = w.board_id;
        let ticket_id = w.ticket_id;
        let weak = self.self_weak.clone();
        btn.connect_clicked(move |_| {
            let Some(s) = weak.upgrade() else { return };
            if ticket_id > 0 && board_id > 0 {
                s.queue_popover.popdown();
                s.open_ticket(board_id, ticket_id, None);
            }
        });
        btn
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

        // Toggle Board view / Sidebar + ticket view: Ctrl+Shift+B
        let act_view = gio::SimpleAction::new("toggle-main-view", None);
        {
            let weak = Rc::downgrade(self);
            act_view.connect_activate(move |_, _| {
                if let Some(s) = weak.upgrade() {
                    let next = s.state.borrow().main_view.toggled();
                    s.set_top_view(TopView::Board);
                    s.set_main_view(next);
                }
            });
        }
        self.window.add_action(&act_view);

        // Hide / show the director: Ctrl+Shift+D
        let act_director = gio::SimpleAction::new("toggle-director", None);
        {
            let weak = Rc::downgrade(self);
            act_director.connect_activate(move |_, _| {
                if let Some(s) = weak.upgrade() {
                    let folded = s.state.borrow().director_folded;
                    s.set_director_folded(!folded);
                }
            });
        }
        self.window.add_action(&act_director);

        // Fullscreen / restore the director: Ctrl+Shift+F
        let act_director_fs = gio::SimpleAction::new("toggle-director-fullscreen", None);
        {
            let weak = Rc::downgrade(self);
            act_director_fs.connect_activate(move |_, _| {
                if let Some(s) = weak.upgrade() {
                    s.set_top_view(TopView::Board);
                    let fullscreen = s.state.borrow().director_fullscreen;
                    s.set_director_fullscreen(!fullscreen);
                }
            });
        }
        self.window.add_action(&act_director_fs);

        // Next / previous ticket tab: Ctrl+Alt+PageDown / PageUp
        let act_next_tab = gio::SimpleAction::new("next-tab", None);
        {
            let weak = Rc::downgrade(self);
            act_next_tab.connect_activate(move |_, _| {
                if let Some(s) = weak.upgrade() {
                    s.cycle_ticket_tab(1);
                }
            });
        }
        self.window.add_action(&act_next_tab);

        let act_prev_tab = gio::SimpleAction::new("prev-tab", None);
        {
            let weak = Rc::downgrade(self);
            act_prev_tab.connect_activate(move |_, _| {
                if let Some(s) = weak.upgrade() {
                    s.cycle_ticket_tab(-1);
                }
            });
        }
        self.window.add_action(&act_prev_tab);

        // New ticket: N (bare key; guarded by the key controller)
        let act_new_ticket = gio::SimpleAction::new("new-ticket", None);
        {
            let weak = Rc::downgrade(self);
            act_new_ticket.connect_activate(move |_, _| {
                if let Some(s) = weak.upgrade() {
                    s.open_new_ticket_modal();
                }
            });
        }
        self.window.add_action(&act_new_ticket);

        // New board: B (bare key; guarded by the key controller)
        let act_new_board = gio::SimpleAction::new("new-board", None);
        {
            let weak = Rc::downgrade(self);
            act_new_board.connect_activate(move |_, _| {
                if let Some(s) = weak.upgrade() {
                    s.open_new_board_modal();
                }
            });
        }
        self.window.add_action(&act_new_board);

        // Archive the open ticket: A (bare key; guarded by the key controller)
        let act_archive = gio::SimpleAction::new("archive-ticket", None);
        {
            let weak = Rc::downgrade(self);
            act_archive.connect_activate(move |_, _| {
                if let Some(s) = weak.upgrade() {
                    s.archive_selected_ticket();
                }
            });
        }
        self.window.add_action(&act_archive);

        // Register every non-bare accelerator from the shared action table so
        // the Settings list and real bindings cannot drift.
        for shortcut in &shortcuts::ACTIONS {
            let Some(action) = shortcut.action else {
                continue;
            };
            if shortcut.binding.is_bare() {
                continue;
            }
            let accel = shortcut.binding.gtk_accel();
            app.set_accels_for_action(&format!("win.{action}"), &[accel.as_str()]);
        }
    }

    fn wire_signals(self: &Rc<Self>, setup: SetupWidgets) {
        // Escape closes dialogs/settings; bare-letter shortcuts come from the
        // shared action table and only fire outside terminals and text fields.
        let key_ctrl = gtk4::EventControllerKey::new();
        {
            let weak = Rc::downgrade(self);
            key_ctrl.connect_key_pressed(move |_, key, _, state| {
                let Some(s) = weak.upgrade() else {
                    return glib::Propagation::Proceed;
                };
                if key == gdk::Key::Escape {
                    if s.form_modal.is_open() {
                        s.form_modal.close();
                        return glib::Propagation::Stop;
                    }
                    if s.progress.delete_modal.is_open() {
                        s.cancel_progress_delete();
                        return glib::Propagation::Stop;
                    }
                    if s.brief_editor_open() {
                        s.close_brief_editor();
                        return glib::Propagation::Stop;
                    }
                    if s.settings.backdrop.is_visible() {
                        s.hide_settings();
                        return glib::Propagation::Stop;
                    }
                    let sidebar_open = {
                        let st = s.state.borrow();
                        st.main_view == MainView::Board
                            && st.ticket_sidebar_open
                            && st.top_view == TopView::Board
                            && !st.director_fullscreen
                    };
                    if sidebar_open
                        && s.sidebar_root.is_visible()
                        && s.ticket.root.is_visible()
                        && s.main_overlay.is_visible()
                        && s.main_overlay.is_mapped()
                        && s.focus_kind() != shortcuts::FocusKind::Terminal
                    {
                        s.close_ticket();
                        return glib::Propagation::Stop;
                    }
                }

                let Some(key_name) = key.name() else {
                    return glib::Propagation::Proceed;
                };
                let mods = state & SHORTCUT_MODIFIERS;
                let action = shortcuts::bare_action_for(
                    key_name.as_str(),
                    mods.contains(gdk::ModifierType::CONTROL_MASK),
                    mods.contains(gdk::ModifierType::ALT_MASK),
                    mods.contains(gdk::ModifierType::SHIFT_MASK),
                    mods.contains(gdk::ModifierType::SUPER_MASK)
                        || mods.contains(gdk::ModifierType::META_MASK),
                );
                if let Some(action) = action {
                    if s.settings.backdrop.is_visible()
                        || s.brief_editor.backdrop.is_visible()
                        || s.form_modal.is_open()
                        || s.progress.delete_modal.is_open()
                    {
                        return glib::Propagation::Proceed;
                    }
                    if shortcuts::bare_shortcut_allowed(s.focus_kind()) {
                        s.activate_shortcut_action(action);
                        return glib::Propagation::Stop;
                    }
                }
                glib::Propagation::Proceed
            });
        }
        self.window.add_controller(key_ctrl);

        // Switch the header status chip to its compact label at narrow widths.
        {
            let weak = Rc::downgrade(self);
            self.window
                .connect_notify_local(Some("width"), move |_, _| {
                    let Some(s) = weak.upgrade() else { return };
                    if s.queue_chip_should_compact() != s.queue_chip_compact.get() {
                        s.render_queue_chip();
                    }
                });
        }

        // Top bar tabs
        for (btn, view) in [
            (&self.tab_board_btn, TopView::Board),
            (&self.tab_progress_btn, TopView::Progress),
            (&self.tab_labs_btn, TopView::Labs),
            (&self.tab_insights_btn, TopView::Insights),
            (&self.tab_research_btn, TopView::Research),
        ] {
            let weak = Rc::downgrade(self);
            btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.set_top_view(view);
                }
            });
        }

        // Main section view toggle
        for (btn, view) in [
            (&self.view_board_btn, MainView::Board),
            (&self.view_ticket_btn, MainView::Ticket),
        ] {
            let weak = Rc::downgrade(self);
            btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.set_main_view(view);
                }
            });
        }

        // Queue popover refreshes on open (background polls skip it while closed).
        {
            let weak = Rc::downgrade(self);
            self.queue_popover.connect_show(move |_| {
                let Some(s) = weak.upgrade() else { return };
                *s.last_queue_popover_key.borrow_mut() = None;
                let (summary, usage) = {
                    let st = s.state.borrow();
                    (Self::effective_queue_summary(&st), st.usage.clone())
                };
                s.render_queue_popover(summary.as_ref(), usage.as_ref());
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
        for (tab, btn) in &self.settings.tab_buttons {
            let btn = btn.clone();
            let tab = *tab;
            let weak = Rc::downgrade(self);
            btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.settings.show_tab(tab, true);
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
        {
            let weak = Rc::downgrade(self);
            self.form_modal.cancel_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.form_modal.close();
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.form_modal.submit_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.submit_form_modal();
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

        // Director fullscreen / restore and fold / unfold
        {
            let weak = Rc::downgrade(self);
            self.director.fullscreen_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    let fullscreen = s.state.borrow().director_fullscreen;
                    s.set_director_fullscreen(!fullscreen);
                }
            });
        }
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

        // Project filter dropdown (kept in sync with overview filter links)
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
                    s.set_project_filter(chosen);
                });
        }

        // Board label and reporter filters.
        {
            let weak = Rc::downgrade(self);
            self.label_filter_dropdown
                .connect_selected_notify(move |dd| {
                    let Some(s) = weak.upgrade() else { return };
                    if *s.updating_filter.borrow() {
                        return;
                    }
                    let idx = dd.selected() as usize;
                    let chosen = s.label_filter_ids.borrow().get(idx).cloned().flatten();
                    s.set_label_filter(chosen);
                });
        }
        {
            let weak = Rc::downgrade(self);
            self.reporter_filter_dropdown
                .connect_selected_notify(move |dd| {
                    let Some(s) = weak.upgrade() else { return };
                    if *s.updating_filter.borrow() {
                        return;
                    }
                    let idx = dd.selected() as usize;
                    let chosen = s.reporter_filter_ids.borrow().get(idx).cloned().flatten();
                    s.set_reporter_filter(chosen);
                });
        }

        // Director harness switch inside driver chip popover
        for (btn, (id, _)) in self
            .director
            .harness_btns
            .iter()
            .zip(director_prefs::DRIVERS)
        {
            let weak = Rc::downgrade(self);
            btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.switch_director_agent(id);
                }
            });
        }

        // Director start / stop buttons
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
            self.director.stop_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.stop_director();
                }
            });
        }

        // Director | Terminal switch in the dock header
        for (btn, tab) in [
            (&self.director.tab_director_btn, DirectorTab::Director),
            (&self.director.tab_terminal_btn, DirectorTab::Terminal),
        ] {
            let weak = Rc::downgrade(self);
            btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.set_director_tab(tab.clone());
                }
            });
        }

        // Expand the ticket sidebar to the full-width Ticket view.
        {
            let weak = Rc::downgrade(self);
            self.ticket.expand_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.set_main_view(MainView::Ticket);
                }
            });
        }

        // Ticket tab switcher & explicit session start
        for (btn, tab) in [
            (&self.ticket.tab_agent_btn, TicketTab::Agent),
            (&self.ticket.tab_terminal_btn, TicketTab::Terminal),
            (&self.ticket.tab_diff_btn, TicketTab::Diff),
            (&self.ticket.tab_tasks_btn, TicketTab::Tasks),
            (&self.ticket.tab_info_btn, TicketTab::Info),
        ] {
            let weak = Rc::downgrade(self);
            btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.set_ticket_tab(tab);
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.ticket.start_session_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.start_selected_ticket_session();
                }
            });
        }

        for (button, view) in [
            (&self.insights.retry, TopView::Insights),
            (&self.research.retry, TopView::Research),
        ] {
            let weak = Rc::downgrade(self);
            button.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    if view == TopView::Insights {
                        s.refresh_insights();
                    } else {
                        s.refresh_research();
                    }
                }
            });
        }
        // Ask-project-staff handoff from Research.
        {
            let weak = Rc::downgrade(self);
            self.research.send_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.send_research_question(false);
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.research.retry_send_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.send_research_question(true);
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.research.question_entry.connect_activate(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.send_research_question(false);
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.research.question_entry.connect_changed(move |entry| {
                if let Some(s) = weak.upgrade() {
                    s.research_handoff_draft.borrow_mut().text = entry.text().to_string();
                    s.render_research_handoff_controls();
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.research
                .staff_dropdown
                .connect_selected_notify(move |dd| {
                    let Some(s) = weak.upgrade() else { return };
                    if s.updating_research_staff.get() {
                        return;
                    }
                    s.select_research_staff(dd.selected());
                });
        }
        // Insights window selector: 24h / 7d / 30d / 90d
        {
            let weak = Rc::downgrade(self);
            self.insights
                .window_dropdown
                .connect_selected_notify(move |dd| {
                    let Some(s) = weak.upgrade() else { return };
                    let hours = insights_window_hours(dd.selected());
                    let changed = {
                        let mut st = s.state.borrow_mut();
                        if st.insights_hours == hours {
                            false
                        } else {
                            st.insights_hours = hours;
                            true
                        }
                    };
                    if changed {
                        *s.last_rendered_insights.borrow_mut() = None;
                        s.render_insights_page();
                        s.refresh_insights();
                    }
                });
        }

        // Progress scrubber and Prev/Next buttons
        self.wire_progress_compare();
        {
            let weak = Rc::downgrade(self);
            self.progress.scrubber.connect_value_changed(move |sc| {
                let Some(s) = weak.upgrade() else { return };
                if *s.updating_progress_scrubber.borrow() {
                    return;
                }
                let next_idx = sc.value().round().max(0.0) as usize;
                let changed = {
                    let mut st = s.state.borrow_mut();
                    if st.progress_selected_version == Some(next_idx) {
                        false
                    } else {
                        st.progress_selected_version = Some(next_idx);
                        true
                    }
                };
                if changed {
                    s.render_progress_page();
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.progress.prev_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.step_progress_version(-1);
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.progress.next_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.step_progress_version(1);
                }
            });
        }

        // Labs Render button
        {
            let weak = Rc::downgrade(self);
            self.labs.render_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.trigger_active_lab_render();
                }
            });
        }
    }

    fn focus_kind(&self) -> shortcuts::FocusKind {
        let focus = gtk4::prelude::GtkWindowExt::focus(&self.window);
        let in_terminal = focus
            .as_ref()
            .is_some_and(|widget| self.focus_is_in_terminal(widget));
        let in_text_input = focus.as_ref().is_some_and(Self::widget_is_text_input);
        shortcuts::classify_focus(in_terminal, in_text_input)
    }

    fn focus_is_in_terminal(&self, focus: &gtk4::Widget) -> bool {
        focus.is_ancestor(self.ticket.terminal.widget())
            || focus.is_ancestor(self.ticket.shell.widget())
            || focus.is_ancestor(self.director.terminal.widget())
            || focus.is_ancestor(self.director.shell.widget())
            || self
                .director
                .staff_tabs
                .borrow()
                .iter()
                .any(|pane| focus.is_ancestor(pane.terminal.widget()))
    }

    fn widget_is_text_input(widget: &gtk4::Widget) -> bool {
        let mut current = Some(widget.clone());
        while let Some(widget) = current {
            if widget.dynamic_cast_ref::<gtk4::Entry>().is_some()
                || widget.dynamic_cast_ref::<gtk4::TextView>().is_some()
                || widget.dynamic_cast_ref::<gtk4::SpinButton>().is_some()
                || widget.dynamic_cast_ref::<gtk4::Text>().is_some()
                || widget.dynamic_cast_ref::<gtk4::SearchEntry>().is_some()
            {
                return true;
            }
            current = widget.parent();
        }
        false
    }

    fn activate_shortcut_action(self: &Rc<Self>, id: &str) {
        let Some(shortcut) = shortcuts::action_by_id(id) else {
            return;
        };
        let Some(action) = shortcut.action else {
            return;
        };
        let qualified = format!("win.{action}");
        let _ = gtk4::prelude::WidgetExt::activate_action(&self.window, &qualified, None);
    }

    fn cycle_ticket_tab(self: &Rc<Self>, delta: i32) {
        let Some(next) = ({
            let st = self.state.borrow();
            st.selected_ticket
                .is_some()
                .then(|| st.ticket_tab.stepped(delta))
        }) else {
            return;
        };
        self.set_ticket_tab(next);
    }

    pub(super) fn set_ticket_tab(self: &Rc<Self>, tab: TicketTab) {
        self.state.borrow_mut().ticket_tab = tab;
        self.sync_ticket_view(matches!(tab, TicketTab::Agent | TicketTab::Terminal));
        self.fetch_active_ticket_tab_data();
    }

    fn open_new_ticket_modal(self: &Rc<Self>) {
        self.form_modal_kind.set(FormModalKind::NewTicket);
        self.form_modal.open(
            "New ticket",
            &[FieldSpec {
                label: "TITLE",
                placeholder: "ticket title",
                value: "",
                mono: false,
            }],
            "Create",
        );
    }

    fn open_new_board_modal(self: &Rc<Self>) {
        self.form_modal_kind.set(FormModalKind::NewBoard);
        self.form_modal.open(
            "New board",
            &[
                FieldSpec {
                    label: "NAME",
                    placeholder: "board name",
                    value: "",
                    mono: false,
                },
                FieldSpec {
                    label: "REPOSITORY PATH",
                    placeholder: "/host/path/to/repo",
                    value: "",
                    mono: true,
                },
                FieldSpec {
                    label: "PROJECT DIRECTORY (OPTIONAL)",
                    placeholder: "services/api",
                    value: "",
                    mono: true,
                },
            ],
            "Create",
        );
    }

    fn submit_form_modal(self: &Rc<Self>) {
        match self.form_modal_kind.get() {
            FormModalKind::NewTicket => self.submit_new_ticket(),
            FormModalKind::NewBoard => self.submit_new_board(),
        }
    }

    fn submit_new_ticket(self: &Rc<Self>) {
        let values = self.form_modal.values();
        let title = values
            .first()
            .map(|s| s.trim().to_string())
            .unwrap_or_default();
        if title.is_empty() {
            self.form_modal.show_error("Enter a ticket title.");
            return;
        }
        let target = {
            let st = self.state.borrow();
            let Some(api) = st.api.clone() else {
                self.form_modal.show_error("Not connected to a server yet.");
                return;
            };
            let projects = project_boards_for(&st.boards, st.director_board.as_ref());
            let board = st
                .selected_project_filter
                .and_then(|id| projects.iter().find(|b| b.id == id).cloned())
                .or_else(|| st.director_board.clone())
                .or_else(|| projects.first().cloned());
            let Some(board) = board else {
                self.form_modal.show_error("No board is available yet.");
                return;
            };
            let column = st.board_states.get(&board.id).and_then(|bs| {
                bs.columns
                    .iter()
                    .filter(|c| !c.name.trim().eq_ignore_ascii_case("untriaged"))
                    .min_by_key(|c| c.position)
                    .or_else(|| bs.columns.first())
                    .cloned()
            });
            let Some(column) = column else {
                self.form_modal.show_error("That board has no columns yet.");
                return;
            };
            (api, board.id, column.id)
        };
        self.form_modal.set_busy(true);
        let (api, board_id, column_id) = target;
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.create_ticket(board_id, column_id, &title).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            match res {
                Ok(Ok(ticket)) => {
                    s.form_modal.close();
                    {
                        let mut st = s.state.borrow_mut();
                        if let Some(bs) = st.board_states.get_mut(&board_id) {
                            if !bs.tickets.iter().any(|t| t.id == ticket.id) {
                                bs.tickets.push(ticket.clone());
                            }
                        }
                    }
                    s.open_ticket(board_id, ticket.id, None);
                    s.refresh_single_board(board_id);
                }
                Ok(Err(err)) => s.form_modal.show_error(&err),
                Err(err) => s.form_modal.show_error(&err.to_string()),
            }
        });
    }

    fn submit_new_board(self: &Rc<Self>) {
        let values = self.form_modal.values();
        let name = values
            .first()
            .map(|s| s.trim().to_string())
            .unwrap_or_default();
        let repo_path = values
            .get(1)
            .map(|s| s.trim().to_string())
            .unwrap_or_default();
        let project_dir = values
            .get(2)
            .map(|s| s.trim().to_string())
            .unwrap_or_default();
        if name.is_empty() {
            self.form_modal.show_error("Enter a board name.");
            return;
        }
        if repo_path.is_empty() {
            self.form_modal.show_error("Enter the repository path.");
            return;
        }
        let Some(api) = self.state.borrow().api.clone() else {
            self.form_modal.show_error("Not connected to a server yet.");
            return;
        };
        self.form_modal.set_busy(true);
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.create_board(&name, &repo_path, &project_dir).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            match res {
                Ok(Ok(board)) => {
                    s.form_modal.close();
                    s.state.borrow_mut().selected_project_filter = Some(board.id);
                    s.refresh_all();
                }
                Ok(Err(err)) => s.form_modal.show_error(&err),
                Err(err) => s.form_modal.show_error(&err.to_string()),
            }
        });
    }

    fn archive_selected_ticket(self: &Rc<Self>) {
        let (api, sel) = {
            let st = self.state.borrow();
            let Some(api) = st.api.clone() else { return };
            let Some(sel) = st.selected_ticket.clone() else {
                return;
            };
            (api, sel)
        };
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.archive_ticket(sel.ticket_id).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            if matches!(res, Ok(Ok(()))) {
                let still_selected = s.state.borrow().selected_ticket
                    == Some(SelectedTicket {
                        board_id: sel.board_id,
                        ticket_id: sel.ticket_id,
                    });
                if still_selected {
                    s.close_ticket();
                }
                s.refresh_single_board(sel.board_id);
            }
        });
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
        self.render_director_settings();
        self.settings
            .fit_to_window(self.window.width(), self.window.height());
        self.settings.backdrop.set_visible(true);
        let tab = self.settings.active_tab();
        self.settings.show_tab(tab, true);
    }

    fn hide_settings(&self) {
        self.close_brief_editor();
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
            st.progress_by_board.clear();
            st.insights_by_board.clear();
            st.research_by_board.clear();
            st.research_selected = None;
            st.research_reports.clear();
            st.connection.advance();
            st.research_batch.advance();
            st.labs_by_board.clear();
            st.jobs_by_board.clear();
            st.lab_run_error = None;
            st.usage = None;
        }
        self.image_cache.borrow_mut().clear();
        self.image_in_flight.borrow_mut().clear();
        *self.last_rendered_inbox.borrow_mut() = (None, Vec::new());
        *self.last_rendered_board.borrow_mut() = None;
        *self.last_rendered_overview_filters.borrow_mut() = None;
        *self.last_rendered_overview.borrow_mut() = None;
        *self.last_rendered_ticket_info.borrow_mut() = None;
        *self.last_rendered_progress_thumbs.borrow_mut() = None;
        *self.last_rendered_progress_pairs.borrow_mut() = None;
        *self.last_rendered_progress_sidebar.borrow_mut() = None;
        self.progress.compare_cache.borrow_mut().clear();
        *self.last_rendered_insights.borrow_mut() = None;
        *self.last_rendered_research_list.borrow_mut() = None;
        *self.last_rendered_research_doc.borrow_mut() = None;
        *self.research_staff_probe_key.borrow_mut() = None;
        self.research_staff_probe_gen
            .set(self.research_staff_probe_gen.get().wrapping_add(1));
        self.research_staff_probe.set(StaffProbe::Unchecked);
        *self.last_rendered_labs_list.borrow_mut() = None;
        *self.last_rendered_lab_params.borrow_mut() = None;
        self.render_insights_page();
        self.render_research_page();
        self.api_banner.show(None);
        self.director.terminal.disconnect();
        self.director.shell.disconnect();
        self.reset_staff_tabs();
        self.reset_worker_models();
        self.disconnect_ticket_terminals();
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
        let connection = self.state.borrow().connection.clone();
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);

        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move {
                    api.health().await?;
                    // A failure here leaves the banner as it was rather than
                    // keeping a server that does answer offline.
                    let info = api.server_info().await.ok();
                    let boards = api.list_boards().await?;
                    let mut states = HashMap::new();
                    for b in &boards {
                        if let Ok(st) = api.board_state(b.id).await {
                            states.insert(b.id, st);
                        }
                    }
                    Ok::<_, String>((info, boards, states))
                })
                .await;

            let Some(s) = weak.upgrade() else { return };
            if !s.state.borrow().connection.matches(&connection) {
                return;
            }
            match res {
                Ok(Ok((info, boards, states))) => {
                    if let Some(info) = info {
                        s.api_banner.show(api_version_banner(Some(&info)));
                    }
                    let dirs = director_boards(&boards);
                    let picked = pick_director_board(&dirs);
                    let board_ids: Vec<i64> = boards.iter().map(|b| b.id).collect();
                    {
                        let mut st = s.state.borrow_mut();
                        st.boards = boards;
                        st.board_states = states;
                        st.director_board = picked;
                    }
                    s.root_stack.set_visible_child_name("studio");
                    s.sync_dropdowns();
                    s.render_queue_chip();
                    s.render_tickets_list();
                    s.ensure_sse(board_ids);
                    s.refresh_director_and_inbox();
                    s.refresh_progress_and_labs();
                    s.refresh_insights();
                    s.refresh_research();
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
                        if ev.event_type == "job_updated" {
                            s.refresh_selected_ticket_tasks(ev.board_id);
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
                s.render_queue_chip();
                s.render_tickets_list();
                s.sync_ticket_view(false);
                s.refresh_selected_file_ticket(board_id);
                s.refresh_selected_ticket_diff(board_id);
                s.refresh_selected_ticket_tasks(board_id);
            }
        });
    }

    pub(super) fn refresh_director_and_inbox(self: &Rc<Self>) {
        let (api, dir_id, primary_queue_id, queue_board_ids, inbox_board_ids) = {
            let st = self.state.borrow();
            let Some(api) = st.api.clone() else { return };
            let Some(dir) = st.director_board.as_ref() else {
                return;
            };
            let primary_qid = st.selected_project_filter.unwrap_or(dir.id);
            let qids = Self::queue_board_ids(&st);
            let iids = Self::inbox_board_ids(&st);
            (api, dir.id, primary_qid, qids, iids)
        };
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);

        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move {
                    let status = api.director_status(dir_id).await;
                    let pause_res = api.pause_state().await;
                    let mut inbox = Vec::new();
                    for bid in inbox_board_ids {
                        if let Ok(mut items) = api.inbox(bid).await {
                            for item in &mut items {
                                item.board_id = bid;
                            }
                            inbox.extend(items);
                        }
                    }
                    let mut queues = Vec::new();
                    for bid in queue_board_ids {
                        if let Ok(q) = api.board_queue(bid).await {
                            queues.push(q);
                        }
                    }
                    let usage_res = api.usage().await;
                    (status, pause_res, inbox, queues, usage_res)
                })
                .await;
            let Some(s) = weak.upgrade() else { return };
            if let Ok((status_res, pause_res, inbox, queues, usage_res)) = res {
                {
                    let mut st = s.state.borrow_mut();
                    if let Ok(status) = status_res {
                        st.director_status = Some(status);
                    }
                    if let Ok(pause) = pause_res {
                        st.global_paused = Some(pause.paused);
                    }
                    if let Ok(usage) = usage_res {
                        st.usage = Some(usage);
                    }
                    st.inbox = inbox;
                    st.queue_summary = if queues.is_empty() {
                        None
                    } else {
                        Some(QueueSummary::aggregate(
                            primary_queue_id,
                            &queues,
                            st.director_status.as_ref(),
                        ))
                    };
                }
                s.render_queue_chip();
                s.render_director();
                s.render_tickets_list();
            }
        });
    }

    pub(super) fn refresh_progress_and_labs(self: &Rc<Self>) {
        let (api, board_ids) = {
            let st = self.state.borrow();
            let Some(api) = st.api.clone() else { return };
            let projects = project_boards_for(&st.boards, st.director_board.as_ref());
            let ids: Vec<i64> = projects.iter().map(|b| b.id).collect();
            (api, ids)
        };
        if board_ids.is_empty() {
            return;
        }
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move {
                    let mut progress = HashMap::new();
                    let mut labs = HashMap::new();
                    let mut jobs = HashMap::new();
                    for bid in board_ids {
                        if let Ok(stills) = api.board_progress(bid).await {
                            progress.insert(bid, stills);
                        }
                        if let Ok(board_labs) = api.list_labs(bid).await {
                            let has_labs = !board_labs.is_empty();
                            labs.insert(bid, board_labs);
                            if has_labs {
                                if let Ok(board_jobs) = api.list_board_jobs(bid).await {
                                    jobs.insert(bid, board_jobs);
                                }
                            }
                        }
                    }
                    (progress, labs, jobs)
                })
                .await;
            let Some(s) = weak.upgrade() else { return };
            if let Ok((progress, labs, jobs)) = res {
                {
                    let mut st = s.state.borrow_mut();
                    for (bid, stills) in progress {
                        st.progress_by_board.insert(bid, stills);
                    }
                    for (bid, board_labs) in labs {
                        st.labs_by_board.insert(bid, board_labs);
                    }
                    for (bid, board_jobs) in jobs {
                        st.jobs_by_board.insert(bid, board_jobs);
                    }
                }
                s.render_progress_page();
                s.render_labs_page();
            }
        });
    }

    pub(super) fn refresh_insights(self: &Rc<Self>) {
        let (api, board_ids, key, hours, request) = {
            let mut st = self.state.borrow_mut();
            let Some(api) = st.api.clone() else { return };
            let scope = st.selected_project_filter;
            let board_ids: Vec<i64> = match scope {
                Some(id) => vec![id],
                None => project_boards_for(&st.boards, st.director_board.as_ref())
                    .into_iter()
                    .map(|b| b.id)
                    .collect(),
            };
            let hours = st.insights_hours;
            let key = (scope.unwrap_or(0), hours);
            let request = st
                .insights_by_board
                .entry(key)
                .or_default()
                .request
                .advance();
            (api, board_ids, key, hours, request)
        };
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.insights(&board_ids, hours).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            let result = res.unwrap_or_else(|e| Err(e.to_string()));
            let accepted = s
                .state
                .borrow_mut()
                .insights_by_board
                .get_mut(&key)
                .is_some_and(|load| load.finish(&request, result, report_time));
            if accepted {
                s.render_insights_page();
            }
        });
    }

    pub(super) fn refresh_research(self: &Rc<Self>) {
        let (api, board_ids, batch) = {
            let mut st = self.state.borrow_mut();
            let Some(api) = st.api.clone() else { return };
            let ids: Vec<_> = project_boards_for(&st.boards, st.director_board.as_ref())
                .iter()
                .map(|b| b.id)
                .collect();
            let batch = st.research_batch.advance();
            for &id in &ids {
                st.research_by_board.entry(id).or_default().request = batch.clone();
            }
            (api, ids, batch)
        };
        if board_ids.is_empty() {
            self.render_research_page();
            return;
        }
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let mut lists = Vec::new();
            for bid in board_ids {
                let api = api.clone();
                let result = tokio
                    .spawn(async move { api.list_research(bid).await })
                    .await
                    .unwrap_or_else(|e| Err(e.to_string()));
                let Some(s) = weak.upgrade() else { return };
                if !s.state.borrow().research_batch.matches(&batch) {
                    return;
                }
                lists.push((bid, result, report_time()));
            }
            let Some(s) = weak.upgrade() else { return };
            {
                let mut st = s.state.borrow_mut();
                for (bid, result, time) in lists {
                    if let Some(load) = st.research_by_board.get_mut(&bid) {
                        load.finish(&batch, result, || time);
                    }
                }
            }
            s.render_research_page();
            let active = s.state.borrow().research_selected.clone();
            if let Some((bid, slug)) = active {
                s.refresh_research_report(bid, slug);
            }
        });
    }

    pub(super) fn select_research_report(self: &Rc<Self>, key: (i64, String)) {
        self.state.borrow_mut().research_selected = Some(key.clone());
        self.render_research_page();
        self.refresh_research_report(key.0, key.1);
    }

    pub(super) fn refresh_research_report(self: &Rc<Self>, board_id: i64, slug: String) {
        let Some(api) = self.state.borrow().api.clone() else {
            return;
        };
        let key = (board_id, slug.clone());
        let request = self
            .state
            .borrow_mut()
            .research_reports
            .entry(key.clone())
            .or_default()
            .request
            .advance();
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.research_report(board_id, &slug).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            let result = res.unwrap_or_else(|e| Err(e.to_string()));
            let active = {
                let mut st = s.state.borrow_mut();
                st.research_reports
                    .get_mut(&key)
                    .is_some_and(|load| load.finish(&request, result, report_time))
                    && st.research_selected.as_ref() == Some(&key)
            };
            if active {
                s.render_research_page();
            }
        });
    }

    pub(super) fn refresh_board_jobs(self: &Rc<Self>, board_id: i64) {
        let Some(api) = self.state.borrow().api.clone() else {
            return;
        };
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.list_board_jobs(board_id).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            if let Ok(Ok(jobs)) = res {
                s.state.borrow_mut().jobs_by_board.insert(board_id, jobs);
                s.render_labs_page();
            }
        });
    }

    /// Loads an image from a server-relative path into `picture`, using an
    /// in-memory cache (including failed-fetch cooldown), deduplicating
    /// in-flight requests and `GWeakRef` registrations, and ignoring stale
    /// async completions.
    pub(super) fn load_image_into_picture(
        self: &Rc<Self>,
        path: &str,
        picture: &gtk4::Picture,
        empty_label: Option<&gtk4::Label>,
    ) {
        // Fast path: picture is already displaying this exact path.
        if picture.widget_name() == path && picture.paintable().is_some() {
            if let Some(lbl) = empty_label {
                if lbl.is_visible() {
                    lbl.set_visible(false);
                }
            }
            return;
        }
        if picture.widget_name() != path {
            picture.set_widget_name(path);
        }

        if let Some(entry) = self.image_cache.borrow().get(path).cloned() {
            match entry {
                ImageCacheEntry::Loaded(tex) => {
                    picture.set_paintable(Some(&tex));
                    if let Some(lbl) = empty_label {
                        if lbl.is_visible() {
                            lbl.set_visible(false);
                        }
                    }
                    return;
                }
                ImageCacheEntry::Failed { message, failed_at }
                    if failed_at.elapsed() < IMAGE_RETRY_COOLDOWN =>
                {
                    if picture.paintable().is_some() {
                        picture.set_paintable(Option::<&gdk::Paintable>::None);
                    }
                    if let Some(lbl) = empty_label {
                        if lbl.text() != message {
                            lbl.set_text(message);
                        }
                        if !lbl.is_visible() {
                            lbl.set_visible(true);
                        }
                    }
                    return;
                }
                ImageCacheEntry::Failed { .. } => {}
            }
        }

        if picture.paintable().is_some() {
            picture.set_paintable(Option::<&gdk::Paintable>::None);
        }
        if let Some(lbl) = empty_label {
            if lbl.text() != "Loading…" {
                lbl.set_text("Loading…");
            }
            if !lbl.is_visible() {
                lbl.set_visible(true);
            }
        }

        let Some(api) = self.state.borrow().api.clone() else {
            return;
        };

        // Deduplicate concurrent fetches for the same path and avoid stacking
        // duplicate GWeakRefs on the same Picture / Label widgets.
        {
            let mut in_flight = self.image_in_flight.borrow_mut();
            if let Some(waiters) = in_flight.get_mut(path) {
                waiters.retain(|w| w.picture.upgrade().is_some());
                let already_waiting = waiters
                    .iter()
                    .any(|w| w.picture.upgrade().as_ref() == Some(picture));
                if !already_waiting {
                    waiters.push(PendingImageTarget {
                        picture: picture.downgrade(),
                        empty_label: empty_label.map(|l| l.downgrade()),
                    });
                }
                return;
            }
            in_flight.insert(
                path.to_string(),
                vec![PendingImageTarget {
                    picture: picture.downgrade(),
                    empty_label: empty_label.map(|l| l.downgrade()),
                }],
            );
        }

        let req_path = path.to_string();
        let tokio = self.tokio.clone();
        let weak_self = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let fetch_path = req_path.clone();
            let res = tokio
                .spawn(async move { api.fetch_bytes(&fetch_path).await })
                .await;
            let Some(s) = weak_self.upgrade() else { return };
            let waiters = s
                .image_in_flight
                .borrow_mut()
                .remove(&req_path)
                .unwrap_or_default();

            let entry = match res {
                Ok(Ok(bytes)) => {
                    let gbytes = glib::Bytes::from_owned(bytes);
                    match gdk::Texture::from_bytes(&gbytes) {
                        Ok(tex) => ImageCacheEntry::Loaded(tex),
                        Err(_) => ImageCacheEntry::Failed {
                            message: "Unable to decode image",
                            failed_at: Instant::now(),
                        },
                    }
                }
                Ok(Err(e)) if e.starts_with("HTTP 404") => ImageCacheEntry::Failed {
                    message: IMAGE_MISSING,
                    failed_at: Instant::now(),
                },
                _ => ImageCacheEntry::Failed {
                    message: "Image unavailable",
                    failed_at: Instant::now(),
                },
            };
            let missing = matches!(
                entry,
                ImageCacheEntry::Failed {
                    message: IMAGE_MISSING,
                    ..
                }
            );

            s.image_cache
                .borrow_mut()
                .insert(req_path.clone(), entry.clone());

            for target in waiters {
                let Some(pic) = target.picture.upgrade() else {
                    continue;
                };
                if pic.widget_name() != req_path {
                    continue;
                }
                let lbl = target.empty_label.and_then(|w| w.upgrade());
                match &entry {
                    ImageCacheEntry::Loaded(tex) => {
                        pic.set_paintable(Some(tex));
                        if let Some(lbl) = lbl {
                            lbl.set_visible(false);
                        }
                    }
                    ImageCacheEntry::Failed { message, .. } => {
                        if pic.paintable().is_some() {
                            pic.set_paintable(Option::<&gdk::Paintable>::None);
                        }
                        if let Some(lbl) = lbl {
                            lbl.set_text(message);
                            lbl.set_visible(true);
                        }
                    }
                }
            }
            // A progress still whose file is gone drops out of the timeline
            // rather than showing a broken tile.
            // See REGRESSIONS.md: "Ticket attachments must not live in a worktree".
            if missing {
                s.render_progress_page();
            }
        });
    }
}

/// A `DropDown` item factory whose label ellipsizes instead of forcing the
/// dropdown (and the window) to at least the longest item's width.
pub(super) fn ellipsizing_dropdown_factory(max_width_chars: i32) -> gtk4::SignalListItemFactory {
    let factory = gtk4::SignalListItemFactory::new();
    factory.connect_setup(move |_, object| {
        let Some(item) = object.downcast_ref::<gtk4::ListItem>() else {
            return;
        };
        let label = gtk4::Label::builder()
            .xalign(0.0)
            .hexpand(true)
            .ellipsize(gtk4::pango::EllipsizeMode::End)
            .max_width_chars(max_width_chars)
            .build();
        item.set_child(Some(&label));
    });
    factory.connect_bind(|_, object| {
        let Some(item) = object.downcast_ref::<gtk4::ListItem>() else {
            return;
        };
        let Some(string) = item.item().and_downcast::<gtk4::StringObject>() else {
            return;
        };
        let Some(label) = item.child().and_downcast::<gtk4::Label>() else {
            return;
        };
        label.set_text(&string.string());
    });
    factory
}

/// Replaces a `DropDown`'s `StringList` model only when its labels actually
/// changed, and updates its selection only when needed. Repeatedly calling
/// `DropDown::set_model(Some(&StringList::new(...)))` on every poll churns
/// GTK4's internal selection/expression `GWeakRef`s on the long-lived widget.
pub(super) fn sync_dropdown_model(
    dropdown: &gtk4::DropDown,
    cached_labels: &RefCell<Vec<String>>,
    new_labels: Vec<String>,
    selected_idx: u32,
) {
    let mut cached = cached_labels.borrow_mut();
    if *cached != new_labels {
        let refs: Vec<&str> = new_labels.iter().map(String::as_str).collect();
        dropdown.set_model(Some(&gtk4::StringList::new(&refs)));
        *cached = new_labels;
    }
    if dropdown.selected() != selected_idx {
        dropdown.set_selected(selected_idx);
    }
}

pub(super) fn clear_box(container: &gtk4::Box) {
    while let Some(child) = container.first_child() {
        container.remove(&child);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn idle_reports_poll_is_at_least_thirty_seconds() {
        let interval = std::hint::black_box(REPORT_POLL_INTERVAL);
        assert!(interval >= Duration::from_secs(30));
    }

    #[test]
    fn ticket_sidebar_width_keeps_board_usable() {
        assert_eq!(clamp_ticket_sidebar_width(560, 1600), 560);
        assert_eq!(
            clamp_ticket_sidebar_width(100, 1600),
            TICKET_SIDEBAR_MIN_WIDTH
        );
        assert_eq!(
            clamp_ticket_sidebar_width(5000, 1600),
            1600 - BOARD_MIN_WIDTH_WITH_SIDEBAR
        );
        assert_eq!(
            clamp_ticket_sidebar_width(5000, 400),
            TICKET_SIDEBAR_MIN_WIDTH
        );
    }

    #[test]
    fn board_selection_opens_swaps_and_close_clears_sidebar() {
        let a = SelectedTicket {
            board_id: 1,
            ticket_id: 10,
        };
        let b = SelectedTicket {
            board_id: 1,
            ticket_id: 11,
        };
        let mut selected = None;
        let mut sidebar_open = false;

        assert!(select_ticket_state(
            MainView::Board,
            &mut selected,
            &mut sidebar_open,
            a.clone()
        ));
        assert_eq!(selected, Some(a.clone()));
        assert!(sidebar_open);

        // Reselecting the same ticket leaves the open sidebar alone.
        assert!(!select_ticket_state(
            MainView::Board,
            &mut selected,
            &mut sidebar_open,
            a.clone()
        ));
        assert_eq!(selected, Some(a));
        assert!(sidebar_open);

        // Selecting another ticket swaps it in place.
        assert!(select_ticket_state(
            MainView::Board,
            &mut selected,
            &mut sidebar_open,
            b.clone()
        ));
        assert_eq!(selected, Some(b));
        assert!(sidebar_open);

        assert!(close_ticket_state(&mut selected, &mut sidebar_open));
        assert_eq!(selected, None);
        assert!(!sidebar_open);
        assert!(!close_ticket_state(&mut selected, &mut sidebar_open));
    }

    #[test]
    fn ticket_sidebar_geometry_caps_width_and_keeps_overview_visible() {
        // Long ticket titles/content are not part of the geometry: the
        // overlay child gets exactly the dragged/saved width.
        let long_ticket_content = "Very long ticket title and diff line ".repeat(80);
        assert!(long_ticket_content.len() > 2000);

        let board_width = ticket_sidebar_view_width(MainView::Board, true, 1440, 742);
        assert_eq!(board_width, 742);
        let board_rect = ticket_sidebar_rect(1440, 700, board_width);
        assert_eq!(board_rect.x(), 1440 - 742);
        assert_eq!(board_rect.width(), 742);
        assert_eq!(board_rect.y(), 0);
        assert_eq!(board_rect.height(), 700);

        // Dragging/reloading a huge saved width is capped to leave the board
        // minimum visible, even with long content.
        let capped = ticket_sidebar_view_width(MainView::Board, true, 1440, 5000);
        assert_eq!(capped, 1440 - BOARD_MIN_WIDTH_WITH_SIDEBAR);
        assert_eq!(
            ticket_sidebar_view_width(MainView::Board, true, 400, 5000),
            TICKET_SIDEBAR_MIN_WIDTH
        );
        assert_eq!(
            ticket_sidebar_view_width(MainView::Board, false, 1440, 742),
            0
        );

        // Ticket view fills only the area after the fixed overview column and
        // never overlaps it.
        let ticket_width = ticket_sidebar_view_width(MainView::Ticket, true, 1440, 742);
        assert_eq!(ticket_width, 1440 - OVERVIEW_WIDTH);
        let ticket_rect = ticket_sidebar_rect(1440, 700, ticket_width);
        assert_eq!(ticket_rect.x(), OVERVIEW_WIDTH);
        assert_eq!(ticket_rect.width(), 1440 - OVERVIEW_WIDTH);
        assert!(ticket_rect.x() >= OVERVIEW_WIDTH);
        assert_eq!(ticket_rect.x() + ticket_rect.width(), 1440);

        let tight_width = ticket_sidebar_view_width(MainView::Ticket, true, 300, 742);
        assert_eq!(tight_width, 0);
        let tight_rect = ticket_sidebar_rect(300, 700, tight_width);
        assert_eq!(tight_rect.x(), 300);
        assert_eq!(tight_rect.width(), 0);
    }

    #[test]
    fn ticket_view_selection_keeps_full_view_without_opening_sidebar() {
        let a = SelectedTicket {
            board_id: 2,
            ticket_id: 7,
        };
        let mut selected = None;
        let mut sidebar_open = false;
        assert!(select_ticket_state(
            MainView::Ticket,
            &mut selected,
            &mut sidebar_open,
            a.clone()
        ));
        assert_eq!(selected, Some(a));
        assert!(!sidebar_open);
    }
}
