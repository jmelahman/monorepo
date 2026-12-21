use super::progress;
use crate::api::{Job, PRDetail, ResearchReport, SessionDiff, TaskRun};
use gtk4::gdk;
use gtk4::glib;
use std::time::Instant;

/// The placeholder for an attachment whose file the server no longer has
/// (HTTP 404). Progress leaves such stills out instead of showing it.
pub(crate) const IMAGE_MISSING: &str = "File missing";

#[derive(Clone)]
pub(crate) enum ImageCacheEntry {
    Loaded(gdk::Texture),
    Failed {
        message: &'static str,
        failed_at: Instant,
    },
}

pub(crate) struct PendingImageTarget {
    pub(super) picture: glib::WeakRef<gtk4::Picture>,
    pub(super) empty_label: Option<glib::WeakRef<gtk4::Label>>,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) struct BoardCardKey {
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
    pub progress_text: Option<String>,
    pub progress_tooltip: Option<String>,
    pub progress_tone: Option<crate::ticket_view::AgentTone>,
    pub selected: bool,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) struct BoardColumnKey {
    pub name: String,
    pub cards: Vec<BoardCardKey>,
}

pub(crate) type OverviewFiltersKey = (Vec<(Option<i64>, String)>, Option<i64>);

#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) struct OverviewTicketKey {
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
pub(crate) struct OverviewColumnKey {
    pub name: String,
    pub tickets: Vec<OverviewTicketKey>,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) struct OverviewBoardKey {
    pub label: String,
    pub columns: Vec<OverviewColumnKey>,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) struct ProgressThumbKey {
    pub still: progress::BoardProgressStill,
    pub board_id: i64,
    pub slug: String,
    pub index: usize,
    pub version: String,
    pub title: String,
    pub is_current: bool,
}

pub(crate) type ResearchDocKey = (i64, String, Option<ResearchReport>, Option<String>);

#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) struct LabListItemKey {
    pub board_id: i64,
    pub name: String,
    pub display_name: String,
    pub board_label: String,
    pub selected: bool,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) struct TicketInfoKey {
    pub board_id: i64,
    pub ticket_id: i64,
    pub col_name: String,
    pub slug: String,
    /// The STATUS section's line.
    pub status_line: String,
    pub can_start: bool,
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
pub(crate) enum TicketDiffState {
    Loading,
    NoSession,
    Loaded(SessionDiff),
    Error(String),
}

#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub(crate) struct TicketTasksData {
    pub loaded: bool,
    pub jobs: Vec<Job>,
    pub task_runs: Vec<TaskRun>,
    pub pr_detail: Option<PRDetail>,
    pub error: Option<String>,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) struct TicketDiffKey {
    pub board_id: i64,
    pub ticket_id: i64,
    pub state: TicketDiffState,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) struct TicketTasksKey {
    pub board_id: i64,
    pub ticket_id: i64,
    pub loaded: bool,
    pub rows: Vec<crate::ticket_view::TaskRow>,
    pub error: Option<String>,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) struct SelectedTicket {
    pub board_id: i64,
    pub ticket_id: i64,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum TicketTab {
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

    pub(crate) fn stepped(self, delta: i32) -> Self {
        let len = Self::ALL.len() as i32;
        let next = (self.index() as i32 + delta).rem_euclid(len) as usize;
        Self::ALL[next]
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(super) enum FormModalKind {
    NewTicket,
    NewBoard,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) enum DirectorTab {
    /// The director agent's terminal.
    Director,
    /// A plain shell at the director board's checkout.
    Terminal,
    /// One of the board's configured staff agents' terminals.
    Staff(String),
}

/// What the main section above the director shows.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum MainView {
    /// The board's columns with ticket cards.
    Board,
    /// The overview list beside the selected ticket.
    Ticket,
}

impl MainView {
    pub(super) fn toggled(self) -> Self {
        match self {
            MainView::Board => MainView::Ticket,
            MainView::Ticket => MainView::Board,
        }
    }

    pub(super) fn page_name(self) -> &'static str {
        match self {
            MainView::Board => "board",
            MainView::Ticket => "ticket",
        }
    }
}
