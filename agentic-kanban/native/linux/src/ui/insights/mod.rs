mod formatting;
mod page;
mod view_model;

pub use self::page::{build_insights_page, InsightsWidgets};

/// Default Insights report window: 7 days, so per-day charts carry a week of
/// buckets instead of two partial days at 24h.
pub const DEFAULT_INSIGHTS_HOURS: i64 = 7 * 24;

/// Report windows offered by the picker, as (label, hours). 90d is the
/// server's maximum window.
pub const INSIGHTS_WINDOWS: [(&str, i64); 4] = [
    ("24h", 24),
    ("7d", 7 * 24),
    ("30d", 30 * 24),
    ("90d", 90 * 24),
];

/// Hours for the picker's selected index (unknown indexes fall back to the
/// default window).
pub fn insights_window_hours(index: u32) -> i64 {
    INSIGHTS_WINDOWS
        .get(index as usize)
        .map_or(DEFAULT_INSIGHTS_HOURS, |(_, hours)| *hours)
}

/// Picker index showing `hours`, or the default window's index.
pub fn insights_window_index(hours: i64) -> u32 {
    let find = |h: i64| INSIGHTS_WINDOWS.iter().position(|(_, wh)| *wh == h);
    find(hours)
        .or_else(|| find(DEFAULT_INSIGHTS_HOURS))
        .unwrap_or(0) as u32
}

#[cfg(test)]
mod tests {
    use super::formatting::*;
    use super::*;
    use crate::api::InsightsWindow;

    #[test]
    fn window_scope_identifies_server_wide_view() {
        let server: InsightsWindow = serde_json::from_str(
            r#"{"hours":24,"since":"2026-12-16T12:00:00Z","until":"2026-12-17T12:00:00Z","scope":"server"}"#,
        )
        .expect("parse server window");
        assert_eq!(window_scope_text(&server, false), "server-wide view");

        // An older server omits scope; no board filter still means server-wide.
        let legacy: InsightsWindow =
            serde_json::from_str(r#"{"hours":24}"#).expect("parse legacy window");
        assert_eq!(window_scope_text(&legacy, false), "server-wide view");

        let boards: InsightsWindow =
            serde_json::from_str(r#"{"hours":168,"scope":"boards","board_ids":[1,2]}"#)
                .expect("parse boards window");
        assert_eq!(window_scope_text(&boards, false), "visible projects");
        assert_eq!(window_scope_text(&boards, true), "");
    }

    #[test]
    fn empty_report_message_names_scope_and_window() {
        let boards: InsightsWindow =
            serde_json::from_str(r#"{"hours":168,"scope":"boards","board_ids":[1]}"#)
                .expect("parse boards window");
        assert_eq!(
            empty_report_text(&boards, true),
            "Nothing was finished, reviewed or reported in this project in the last 7d."
        );
        assert_eq!(
            empty_report_text(&boards, false),
            "Nothing was finished, reviewed or reported in the visible projects in the last 7d."
        );
        let server: InsightsWindow =
            serde_json::from_str(r#"{"hours":24}"#).expect("parse legacy window");
        assert_eq!(
            empty_report_text(&server, false),
            "Nothing was finished, reviewed or reported on this server in the last 24h."
        );
    }

    #[test]
    fn default_window_is_seven_days() {
        assert_eq!(DEFAULT_INSIGHTS_HOURS, 168);
        assert_eq!(insights_window_index(DEFAULT_INSIGHTS_HOURS), 1);
    }

    #[test]
    fn window_picker_maps_indexes_to_hours() {
        assert_eq!(
            (0..4).map(insights_window_hours).collect::<Vec<_>>(),
            vec![24, 168, 720, 2160]
        );
        assert_eq!(insights_window_hours(9), DEFAULT_INSIGHTS_HOURS);
        assert_eq!(insights_window_index(720), 2);
        assert_eq!(insights_window_index(5), 1);
        assert_eq!(window_label(2160), "90d");
        assert_eq!(window_label(48), "2d");
        assert_eq!(window_label(5), "5h");
    }
}
