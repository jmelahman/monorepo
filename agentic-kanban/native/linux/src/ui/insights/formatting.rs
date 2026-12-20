use super::INSIGHTS_WINDOWS;
use crate::api::InsightsWindow;

/// Short window label (`7d`, `24h`).
pub(super) fn window_label(hours: i64) -> String {
    INSIGHTS_WINDOWS
        .iter()
        .find(|(_, h)| *h == hours)
        .map(|(label, _)| (*label).to_string())
        .unwrap_or_else(|| {
            if hours % 24 == 0 {
                format!("{}d", hours / 24)
            } else {
                format!("{hours}h")
            }
        })
}

pub(super) fn window_scope_text(window: &InsightsWindow, filtered: bool) -> String {
    if is_server_wide(window) {
        "server-wide view".to_string()
    } else if filtered {
        String::new()
    } else {
        "visible projects".to_string()
    }
}

fn is_server_wide(window: &InsightsWindow) -> bool {
    window.scope == "server"
        || (window.scope.is_empty() && window.board_id.is_none() && window.board_ids.is_empty())
}

/// The one message shown instead of charts when the report has no
/// observations at all, naming the scope and window it covers.
pub(super) fn empty_report_text(window: &InsightsWindow, filtered: bool) -> String {
    let scope = if is_server_wide(window) {
        "on this server"
    } else if filtered {
        "in this project"
    } else {
        "in the visible projects"
    };
    format!(
        "Nothing was finished, reviewed or reported {scope} in the last {}.",
        window_label(window.hours)
    )
}
