use super::data::{version_label, BoardProgressStill, CaptionGroup};
use crate::ui::ProgressThumbKey;

/// One still in the overview grid, keyed for change detection.
pub(super) fn thumb_key(
    item: &BoardProgressStill,
    idx: usize,
    is_current: bool,
) -> ProgressThumbKey {
    ProgressThumbKey {
        board_id: item.board_id,
        slug: item.still.slug.clone(),
        index: item.still.index,
        version: version_label(&item.still, idx),
        title: item.still.title.clone(),
        is_current,
    }
}

/// A camera's first and latest still, as one row of the overview grid.
#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) struct ProgressPairKey {
    pub key: String,
    pub label: String,
    pub versions: usize,
    /// The first version, or `None` when the camera has only one still.
    pub before: Option<ProgressThumbKey>,
    /// The latest version.
    pub after: ProgressThumbKey,
}

/// Builds one before|after pair per camera: its first still against its
/// latest. A camera with a single still has no `before`.
pub(crate) fn camera_pairs(groups: &[CaptionGroup]) -> Vec<ProgressPairKey> {
    groups
        .iter()
        .filter_map(|g| {
            let last_idx = g.items.len().checked_sub(1)?;
            let after = thumb_key(&g.items[last_idx], last_idx, false);
            let before = (last_idx > 0).then(|| thumb_key(&g.items[0], 0, false));
            Some(ProgressPairKey {
                key: g.key.clone(),
                label: g.label.clone(),
                versions: g.items.len(),
                before,
                after,
            })
        })
        .collect()
}

/// One camera row in the sidebar, keyed for change detection.
#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) struct ProgressCameraEntry {
    pub key: String,
    pub label: String,
    pub versions: usize,
    /// The latest still, shown as the row's thumbnail.
    pub latest: ProgressThumbKey,
    pub selected: bool,
}

/// The whole sidebar: whether "All cameras" is selected, then one row per
/// camera in grid order.
#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) struct ProgressSidebarKey {
    pub all_selected: bool,
    pub cameras: Vec<ProgressCameraEntry>,
}

/// Builds the sidebar rows: "All cameras" is selected when no camera is.
pub(crate) fn sidebar_entries(
    groups: &[CaptionGroup],
    selected: Option<&str>,
) -> ProgressSidebarKey {
    let cameras: Vec<ProgressCameraEntry> = groups
        .iter()
        .filter_map(|g| {
            let last_idx = g.items.len().checked_sub(1)?;
            Some(ProgressCameraEntry {
                key: g.key.clone(),
                label: g.label.clone(),
                versions: g.items.len(),
                latest: thumb_key(&g.items[last_idx], last_idx, false),
                selected: selected == Some(g.key.as_str()),
            })
        })
        .collect();
    ProgressSidebarKey {
        all_selected: !cameras.iter().any(|c| c.selected),
        cameras,
    }
}

impl ProgressSidebarKey {
    /// The same sidebar with nothing selected: two keys that match here
    /// differ only in which row is selected.
    fn rows(&self) -> ProgressSidebarKey {
        ProgressSidebarKey {
            all_selected: false,
            cameras: self
                .cameras
                .iter()
                .map(|c| ProgressCameraEntry {
                    selected: false,
                    ..c.clone()
                })
                .collect(),
        }
    }

    /// Whether going from `self` to `next` needs only the selection moved,
    /// not the rows rebuilt (rebuilding scrolls the sidebar back to the top).
    pub(crate) fn same_rows(&self, next: &ProgressSidebarKey) -> bool {
        self.rows() == next.rows()
    }

    /// Each row's selected state in list order: "All cameras", then cameras.
    pub(crate) fn selection(&self) -> impl Iterator<Item = bool> + '_ {
        std::iter::once(self.all_selected).chain(self.cameras.iter().map(|c| c.selected))
    }
}

pub(super) fn plural(n: usize, one: &str, many: &str) -> String {
    format!("{n} {}", if n == 1 { one } else { many })
}

/// Keeps a chosen version pointing at the same still after the still at
/// `deleted` leaves a list that now has `len` items: later ones shift down
/// one, and the deleted one falls to its next neighbour (or the new last).
pub(crate) fn index_after_delete(
    selected: Option<usize>,
    deleted: usize,
    len: usize,
) -> Option<usize> {
    let selected = selected?;
    if len == 0 {
        return None;
    }
    let idx = if selected > deleted {
        selected - 1
    } else {
        selected
    };
    Some(idx.min(len - 1))
}

/// The still a delete was asked for, with its place among the camera's
/// versions at that moment.
#[derive(Clone, Debug)]
pub struct PendingDelete {
    pub camera_key: String,
    pub item: BoardProgressStill,
    pub idx: usize,
    pub count: usize,
}

/// The thumbnail strip as last rendered: its thumbs, and A's index while
/// comparing (A gets a badge).
pub(crate) type ProgressStripKey = (Vec<ProgressThumbKey>, Option<usize>);
