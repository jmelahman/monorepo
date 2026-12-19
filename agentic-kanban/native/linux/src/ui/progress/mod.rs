mod build;
mod data;
mod layout;
mod model;
mod render;
mod widgets;

pub use self::build::build_progress_page;
pub use self::data::{
    format_short_date, group_stills_by_caption, version_label, BoardProgressStill, CaptionGroup,
};
pub use self::model::PendingDelete;
pub use self::widgets::ProgressWidgets;
pub use super::progress_actions::PairCache;

/// How every Progress still is fitted into its box. Before and after sit in
/// boxes of the same 16:9 size, so they only compare fairly if neither is
/// cropped: `Cover` zooms whichever still's aspect ratio differs more.
/// See REGRESSIONS.md: "Progress stills must not crop to fill their box".
pub(super) const STILL_FIT: gtk4::ContentFit = gtk4::ContentFit::Contain;

pub(super) use self::layout::{
    clamp_thumb_zoom, film_thumb_size, sidebar_thumb_size, still_box, zoom_key_step, ZoomKey,
    DEFAULT_THUMB_ZOOM, THUMB_ZOOM_STEPS,
};
pub(super) use self::model::{
    camera_pairs, index_after_delete, sidebar_entries, ProgressPairKey, ProgressSidebarKey,
    ProgressStripKey,
};

#[cfg(test)]
pub(super) use layout::grid_still_size;
