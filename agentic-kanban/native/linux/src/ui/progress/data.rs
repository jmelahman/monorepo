use crate::api::ProgressStill;
use crate::ticket_view::parse_rfc3339_unix_nanos;
use std::collections::HashMap;

/// A progress still paired with the board it belongs to.
#[derive(Debug, Clone, PartialEq, Eq, Hash)]
pub struct BoardProgressStill {
    pub board_id: i64,
    pub still: ProgressStill,
}

/// Stills grouped by case-insensitive camera caption.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct CaptionGroup {
    pub key: String,
    pub label: String,
    pub items: Vec<BoardProgressStill>,
}

/// Groups captioned stills by normalized caption (case-insensitive, trimmed),
/// skipping empty captions. Groups are listed newest first by their latest
/// still's `added` time; each group's items keep timeline order.
pub fn group_stills_by_caption(stills: &[BoardProgressStill]) -> Vec<CaptionGroup> {
    let mut index_by_key: HashMap<String, usize> = HashMap::new();
    let mut groups: Vec<CaptionGroup> = Vec::new();
    for item in stills {
        let trimmed = item.still.caption.trim();
        if trimmed.is_empty() {
            continue;
        }
        let key = trimmed.to_ascii_lowercase();
        if let Some(&idx) = index_by_key.get(&key) {
            groups[idx].items.push(item.clone());
        } else {
            let idx = groups.len();
            index_by_key.insert(key.clone(), idx);
            groups.push(CaptionGroup {
                key,
                label: trimmed.to_string(),
                items: vec![item.clone()],
            });
        }
    }
    groups.sort_by(|a, b| {
        let latest = |group: &CaptionGroup| {
            group
                .items
                .iter()
                .filter_map(|item| parse_rfc3339_unix_nanos(&item.still.added))
                .max()
                .unwrap_or(0)
        };
        latest(b).cmp(&latest(a))
    });
    groups
}

/// Returns the display version label for a still (its `group`, or `v{idx+1}`).
pub fn version_label(still: &ProgressStill, idx: usize) -> String {
    let trimmed = still.group.trim();
    if trimmed.is_empty() {
        format!("v{}", idx + 1)
    } else {
        trimmed.to_string()
    }
}

/// Formats an RFC3339/ISO-8601 timestamp like `2026-12-15T20:10:00Z` as `Dec 15, 2026`.
pub fn format_short_date(iso: &str) -> String {
    let date_part = iso.split('T').next().unwrap_or(iso).trim();
    let mut parts = date_part.split('-');
    let (Some(year), Some(month_s), Some(day_s)) = (parts.next(), parts.next(), parts.next())
    else {
        return String::new();
    };
    let (Ok(month), Ok(day)) = (month_s.parse::<usize>(), day_s.parse::<u32>()) else {
        return String::new();
    };
    const MONTHS: [&str; 12] = [
        "Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec",
    ];
    let Some(month_name) = month.checked_sub(1).and_then(|i| MONTHS.get(i)) else {
        return String::new();
    };
    format!("{month_name} {day}, {year}")
}
