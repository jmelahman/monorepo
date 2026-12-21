use crate::api::{Session, WorkerModels};
use crate::terminal::PtyTerminalWidget;
use crate::ui::report_load::Generation;
use crate::ui::SelectedTicket;
use gtk4::gdk;
use std::cell::{Cell, RefCell};
use std::collections::HashMap;
use std::rc::Rc;
use std::time::{SystemTime, UNIX_EPOCH};

/// A loaded still, keyed by board, ticket slug and attachment index.
pub(super) type StillKey = (i64, String, usize);

#[derive(Clone, PartialEq, Eq)]
pub(super) struct WorkerKey {
    pub(super) board_id: i64,
    pub(super) ticket_id: i64,
    pub(super) session_id: i64,
    pub(super) harness: Option<String>,
    pub(super) model: Option<String>,
}

impl WorkerKey {
    pub(super) fn new(ticket: &SelectedTicket, session: &Session) -> Self {
        Self {
            board_id: ticket.board_id,
            ticket_id: ticket.ticket_id,
            session_id: session.id,
            harness: session.harness.clone(),
            model: session.model.clone(),
        }
    }
}

#[derive(Default)]
pub(super) struct WorkerRequest {
    pub(super) key: Option<WorkerKey>,
    pub(super) pending: bool,
    pub(super) generation: Generation,
    pub(super) value: Option<Result<WorkerModels, String>>,
}

pub struct TicketWidgets {
    pub root: gtk4::Box,
    pub content_stack: gtk4::Stack,
    pub meta_label: gtk4::Label,
    pub progress_label: gtk4::Label,
    pub title_label: gtk4::Label,
    pub expand_btn: gtk4::Button,
    pub tab_agent_btn: gtk4::Button,
    pub tab_terminal_btn: gtk4::Button,
    pub tab_diff_btn: gtk4::Button,
    pub tab_tasks_btn: gtk4::Button,
    pub tab_info_btn: gtk4::Button,
    pub body_stack: gtk4::Stack,
    pub status_title: gtk4::Label,
    pub status_desc: gtk4::Label,
    /// Starts the ticket's session on request; opening a ticket never does.
    pub start_session_btn: gtk4::Button,
    pub agent_line: gtk4::Label,
    pub(super) worker_request: RefCell<WorkerRequest>,
    /// The worker's agent terminal; typing in it talks to the worker.
    pub terminal: Rc<PtyTerminalWidget>,
    /// A plain shell in the ticket's worktree.
    pub shell: Rc<PtyTerminalWidget>,
    pub diff_box: gtk4::Box,
    pub tasks_box: gtk4::Box,
    pub info_box: gtk4::Box,
    pub question_box: gtk4::Box,
    /// Which still the Info tab shows: A (the earlier) or B (the latest).
    pub(super) show_still_a: Cell<bool>,
    pub(super) stills: RefCell<HashMap<StillKey, gdk::Texture>>,
    pub(super) stills_loading: RefCell<Vec<StillKey>>,
    /// The session whose agent the user asked to start with Start Session:
    /// only its agent socket may launch an agent (no `?attach=existing`).
    pub(super) spawn_agent_for: Cell<Option<i64>>,
}

pub(super) fn now_unix_secs() -> i64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs() as i64)
        .unwrap_or(0)
}
