use crate::ui::confirm_modal::ConfirmModal;
use crate::ui::progress_actions::PairCache;
use crate::ui::progress_compare::{CompareDraw, CompareMode};
use crate::ui::ProgressThumbKey;
use gtk4::prelude::*;
use std::cell::{Cell, RefCell};
use std::rc::Rc;

use super::layout::{sidebar_row_orientation, still_box};
use super::model::PendingDelete;

pub struct ProgressWidgets {
    pub root: gtk4::Stack,
    /// "grid" (every camera) or "detail" (one camera's timeline), right of
    /// the sidebar.
    pub view_stack: gtk4::Stack,
    pub camera_list_box: gtk4::Box,
    pub grid_count_label: gtk4::Label,
    pub pairs_box: gtk4::FlowBox,
    pub title_label: gtk4::Label,
    /// "← All cameras": leaves one camera's timeline for the overview.
    pub back_btn: gtk4::Button,
    /// The camera last left with the back button, with its shown version and
    /// A, so reopening it shows the same image.
    pub(crate) last_camera: RefCell<Option<(String, usize, Option<usize>)>>,
    pub stage_picture: gtk4::Picture,
    pub stage_badge: gtk4::Label,
    pub stage_empty_label: gtk4::Label,
    pub meta_version_label: gtk4::Label,
    pub meta_title_label: gtk4::Label,
    pub meta_date_label: gtk4::Label,
    pub meta_slug_label: gtk4::Label,
    pub prev_btn: gtk4::Button,
    pub next_btn: gtk4::Button,
    /// Deletes the shown still (B while comparing), after confirming.
    pub delete_btn: gtk4::Button,
    pub delete_modal: ConfirmModal,
    pub pending_delete: RefCell<Option<PendingDelete>>,
    pub scrubber_row: gtk4::Box,
    pub scrubber: gtk4::Scale,
    pub scrubber_count_label: gtk4::Label,
    pub thumbs_scroll: gtk4::ScrolledWindow,
    pub thumbs_box: gtk4::Box,
    // Thumbnail zoom.
    pub zoom: Cell<u8>,
    pub zoom_scale: gtk4::Scale,
    pub zoom_out_btn: gtk4::Button,
    pub zoom_in_btn: gtk4::Button,
    pub(crate) updating_zoom: Cell<bool>,
    pub list_scroll: gtk4::ScrolledWindow,
    /// Each sidebar row's box and its tile's sizer, to resize in place.
    pub(super) sidebar_tiles: RefCell<Vec<(gtk4::Box, gtk4::Box)>>,
    /// Each grid still’s sizer, to reflow the grid without reloading images.
    pub(super) pair_sizers: RefCell<Vec<gtk4::Box>>,
    // Compare mode.
    pub mode_row: gtk4::Box,
    pub mode_btns: Vec<(CompareMode, gtk4::ToggleButton)>,
    pub compare_controls: gtk4::Box,
    pub a_dropdown: gtk4::DropDown,
    pub a_model: gtk4::StringList,
    pub b_dropdown: gtk4::DropDown,
    pub b_model: gtk4::StringList,
    pub swap_btn: gtk4::Button,
    pub diff_controls: gtk4::Box,
    pub delta_btn: gtk4::ToggleButton,
    pub tint_btn: gtk4::ToggleButton,
    pub gain_scale: gtk4::Scale,
    pub wipe_controls: gtk4::Box,
    pub wipe_scale: gtk4::Scale,
    pub stage_stack: gtk4::Stack,
    pub stage_overlay: gtk4::Overlay,
    pub side_a_picture: gtk4::Picture,
    pub side_b_picture: gtk4::Picture,
    pub side_a_tag: gtk4::Label,
    pub side_b_tag: gtk4::Label,
    pub overlay_area: gtk4::DrawingArea,
    pub overlay_status: gtk4::Label,
    pub overlay_a_tag: gtk4::Label,
    pub overlay_b_tag: gtk4::Label,
    pub overlay_info: gtk4::Label,
    pub hint_label: gtk4::Label,
    pub compare_draw: Rc<RefCell<CompareDraw>>,
    pub compare_cache: RefCell<PairCache>,
    pub compare_mode: Cell<CompareMode>,
    pub compare_a: Cell<Option<usize>>,
    /// Version labels the A/B dropdowns were last filled with.
    pub(super) compare_labels: RefCell<Vec<String>>,
    /// Set while render code changes compare controls, so their handlers
    /// don't re-render.
    pub updating_compare: Cell<bool>,
}

/// One side of a pair card: a 16:9 still box with a BEFORE/AFTER tag.
pub(super) fn pair_side(
    tag: &str,
    item: Option<&ProgressThumbKey>,
    size: (i32, i32),
) -> (gtk4::Box, Option<gtk4::Picture>, gtk4::Box) {
    let side = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(6)
        .hexpand(true)
        .build();
    let caption = match item {
        Some(k) => format!("{tag} · {}", k.version),
        None => tag.to_string(),
    };
    let tag_label = gtk4::Label::builder()
        .label(&caption)
        .css_classes(["mono", "progress-pair-tag"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .ellipsize(gtk4::pango::EllipsizeMode::End)
        .build();
    let still = still_box(size.0, size.1);
    let picture = match item {
        Some(_) => Some(still.picture.clone()),
        None => {
            still.picture.set_visible(false);
            let none = gtk4::Label::builder()
                .label("only one version")
                .css_classes(["mono", "text-dim"])
                .halign(gtk4::Align::Center)
                .valign(gtk4::Align::Center)
                .build();
            still.overlay.add_overlay(&none);
            None
        }
    };
    side.append(&tag_label);
    side.append(&still.root);
    (side, picture, still.sizer)
}

/// One sidebar row: a thumbnail-sized tile, then a title over a count.
/// Returns the button and the box laying out tile and text.
pub(super) fn sidebar_row(
    tile: &impl IsA<gtk4::Widget>,
    title: &str,
    count: &str,
    selected: bool,
    zoom: u8,
) -> (gtk4::Button, gtk4::Box) {
    let row = gtk4::Box::builder()
        .orientation(sidebar_row_orientation(zoom))
        .spacing(10)
        .build();
    let text = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(2)
        .valign(gtk4::Align::Center)
        .hexpand(true)
        .build();
    text.append(
        &gtk4::Label::builder()
            .label(title)
            .css_classes(["research-item-title"])
            .halign(gtk4::Align::Start)
            .xalign(0.0)
            .ellipsize(gtk4::pango::EllipsizeMode::End)
            .build(),
    );
    text.append(
        &gtk4::Label::builder()
            .label(count)
            .css_classes(["mono-tag", "research-item-board"])
            .halign(gtk4::Align::Start)
            .xalign(0.0)
            .build(),
    );
    row.append(tile);
    row.append(&text);
    let btn = gtk4::Button::builder()
        .child(&row)
        .css_classes(if selected {
            vec!["research-item", "research-item-selected"]
        } else {
            vec!["research-item"]
        })
        .build();
    (btn, row)
}
