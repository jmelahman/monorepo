mod board;
mod chart;
mod confirm_modal;
mod dialogs;
mod director;
mod director_prefs;
mod form_modal;
mod insights;
mod labs;
mod layout;
mod modals;
mod overview;
mod palette;
mod progress;
mod progress_actions;
mod progress_compare;
mod queue_chip;
mod refresh;
mod report_load;
mod research;
mod signals;
mod terminal_prefs;
mod ticket;
mod usage_rings;
mod widgets;

use crate::api::{
    ApiClient, Board, BoardState, DirectorStatus, FileTicket, InboxItem, InsightsResponse, Job,
    Lab, PRDetail, ProgressStill, QueueSummary, ResearchReport, ResearchReportSummary, SessionDiff,
    TaskRun, UsageResponse,
};
use crate::config::AppConfig;
use crate::protocol::{project_boards_for, staff_board};
use board::{build_board_view, BoardViewWidgets};
use dialogs::{
    build_api_version_banner, build_offline_page, build_settings_overlay, build_setup_page,
    ApiVersionBanner, OfflineWidgets, SettingsOverlay,
};
use director::{build_director_pane, DirectorWidgets, StaffProbe};
use director_prefs::{build_brief_editor, BriefEditor, DirectorPrefs};
use form_modal::{build_form_modal, FormModal};
use gtk4::gdk;
use gtk4::glib;
use gtk4::prelude::*;
use insights::{build_insights_page, InsightsWidgets, DEFAULT_INSIGHTS_HOURS};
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

/// The overlay child must fill the rectangle from `ticket_sidebar_rect`.
/// `Align::End` shrinks it back to its natural/saved sidebar width, leaving
/// the Ticket view narrow and blank beside the overview.
pub(super) fn ticket_sidebar_align() -> gtk4::Align {
    gtk4::Align::Fill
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
    pub still: progress::BoardProgressStill,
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

impl TopView {
    const PAGES: [(Self, &'static str); 5] = [
        (Self::Board, "Studio"),
        (Self::Progress, "Progress"),
        (Self::Labs, "Labs"),
        (Self::Insights, "Insights"),
        (Self::Research, "Research"),
    ];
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
    usage_in_flight: bool,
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
    /// The palette can select a project outside the director's default group.
    fn project_boards(&self) -> Vec<Board> {
        let mut projects = project_boards_for(&self.boards, self.director_board.as_ref());
        if let Some(id) = self.selected_project_filter {
            if !projects.iter().any(|b| b.id == id) {
                if let Some(board) = self.boards.iter().find(|b| b.id == id) {
                    projects.push(board.clone());
                }
            }
        }
        projects
    }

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
    palette: palette::PaletteWidgets,
    main_vbox: gtk4::Box,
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
    fn ticket_sidebar_overlay_child_fills_its_allocated_rect() {
        // The overlay callback allocates the full Ticket region beside the
        // overview (or the clamped Board drawer); the child must stretch to
        // that rect rather than align End at its saved/natural sidebar width.
        let align = ticket_sidebar_align();
        assert_eq!(align, gtk4::Align::Fill);
        assert_ne!(align, gtk4::Align::End);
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
