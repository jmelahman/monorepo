use super::overview::OVERVIEW_WIDTH;
use super::types::{MainView, SelectedTicket};
use gtk4::gdk;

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
