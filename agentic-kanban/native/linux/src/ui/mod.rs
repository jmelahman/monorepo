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
mod sidebar;
mod signals;
mod terminal_prefs;
mod ticket;
mod types;
mod usage_rings;
mod widgets;
mod window;

use crate::api::{
    ApiClient, Board, BoardState, DirectorStatus, FileTicket, InboxItem, InsightsResponse, Job,
    Lab, ProgressStill, QueueSummary, ResearchReport, ResearchReportSummary, UsageResponse,
};
use crate::config::AppConfig;
use crate::protocol::{project_boards_for, staff_board};
use board::BoardViewWidgets;
use dialogs::{ApiVersionBanner, OfflineWidgets, SettingsOverlay};
use director::{AnswerState, DirectorWidgets, StaffProbe};
use director_prefs::{BriefEditor, DirectorPrefs};
use form_modal::FormModal;
use gtk4::gdk;
use gtk4::glib;
use insights::InsightsWidgets;
use labs::LabsWidgets;
use overview::OverviewWidgets;
use progress::{ProgressPairKey, ProgressSidebarKey, ProgressStripKey, ProgressWidgets};
use report_load::{Generation, Load};
use research::{HandoffDraft, ResearchWidgets};
use sidebar::*;
use std::cell::{Cell, OnceCell, RefCell};
use std::collections::HashMap;
use std::time::Duration;
use ticket::TicketWidgets;
use tokio::runtime::Handle as TokioHandle;
use types::*;
use usage_rings::UsageRingsWidget;
use widgets::{clear_box, sync_dropdown_model};
use window::{report_time, show_report_warning};

const REPORT_POLL_INTERVAL: Duration = Duration::from_secs(30);
/// How soon to ask again for an Insights report the server is preparing.
const INSIGHTS_PREPARING_RETRY: Duration = Duration::from_secs(2);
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
    new_ticket_btn: gtk4::Button,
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
    answers: RefCell<AnswerState>,
    last_rendered_inbox: RefCell<(Vec<String>, Vec<InboxItem>, u64)>,
    last_rendered_board: RefCell<Option<Vec<BoardColumnKey>>>,
    last_rendered_overview_filters: RefCell<Option<OverviewFiltersKey>>,
    last_rendered_overview: RefCell<Option<Vec<OverviewBoardKey>>>,
    last_rendered_ticket_info: RefCell<Option<TicketInfoKey>>,
    last_rendered_ticket_question: RefCell<Option<(String, InboxItem, u64)>>,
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

#[cfg(test)]
mod tests {
    use super::*;
    use crate::ui::overview::OVERVIEW_WIDTH;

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
