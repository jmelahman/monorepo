//! Dependency-free charts for the Insights page: Cairo geometry drawn into
//! GTK4 snapshot nodes, with Pango labels.

mod cairo;

pub use cairo::{hex_rgb, BarRow, Bullet, CairoChart, Column, Figure, Segment};

use crate::ui::progress::format_short_date;

/// Short axis label for an ISO day: `Dec 12` (no year).
pub fn compact_date(day: &str) -> String {
    let short = format_short_date(day);
    match short.split_once(',') {
        Some((month_day, _)) => month_day.to_string(),
        None if short.is_empty() => day.to_string(),
        None => short,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn compact_dates_drop_the_year() {
        assert_eq!(compact_date("2026-12-07"), "Dec 7");
        assert_eq!(compact_date("week 3"), "week 3");
    }
}
