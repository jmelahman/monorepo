use crate::ui::confirm_modal::ConfirmModal;
use crate::ui::progress_actions::PairCache;
use crate::ui::progress_compare::{CompareDraw, CompareMode};
use crate::ui::ProgressThumbKey;
use gtk4::prelude::*;
use std::cell::{Cell, RefCell};
use std::rc::Rc;

use super::layout::{grid_columns, PreviewFrame, PreviewPair};
use super::{selection::Selection, BoardProgressStill};

pub struct ProgressWidgets {
    pub root: gtk4::Stack,
    /// "grid" (every camera) or "detail" (one camera's timeline), right of
    /// the sidebar.
    pub view_stack: gtk4::Stack,
    pub camera_list_box: gtk4::Box,
    pub grid_count_label: gtk4::Label,
    pub pairs_box: gtk4::Grid,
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
    pub select_btn: gtk4::ToggleButton,
    pub cancel_select_btn: gtk4::Button,
    pub delete_btn: gtk4::Button,
    pub delete_modal: ConfirmModal,
    pub pending_delete: RefCell<Vec<BoardProgressStill>>,
    pub deleting: Cell<bool>,
    pub selection: Selection,
    pub(crate) stage_check: gtk4::Box,
    pub(crate) side_a_check: gtk4::Box,
    pub(crate) side_b_check: gtk4::Box,
    pub(crate) overlay_a_check: gtk4::Box,
    pub(crate) overlay_b_check: gtk4::Box,
    pub scrubber_row: gtk4::Box,
    pub scrubber: gtk4::Scale,
    pub scrubber_count_label: gtk4::Label,
    pub thumbs_scroll: gtk4::ScrolledWindow,
    pub thumbs_box: gtk4::Box,
    // Preview zoom.
    pub zoom_row: gtk4::Box,
    pub zoom_controls: gtk4::Box,
    pub zoom: Cell<u8>,
    pub zoom_scale: gtk4::Scale,
    pub zoom_out_btn: gtk4::Button,
    pub zoom_in_btn: gtk4::Button,
    pub(crate) updating_zoom: Cell<bool>,
    pub(super) grid_previews: RefCell<Vec<PreviewPair>>,
    pub(crate) grid_cards: RefCell<Vec<gtk4::Widget>>,
    pub(super) grid_cols: Cell<usize>,
    pub(super) grid_attached: Cell<bool>,
    pub(super) stage_preview: PreviewFrame,
    pub(super) compare_previews: PreviewPair,
    pub(crate) overlay_preview: PreviewFrame,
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

impl ProgressWidgets {
    /// The overview previews follow the scale slider.
    pub(crate) fn resize_previews(&self, zoom: u8) {
        for pair in self.grid_previews.borrow().iter() {
            pair.set_zoom(zoom);
        }
        self.reflow_grid();
    }

    /// Reassigns overview cards to the grid's current column count.
    pub(crate) fn reflow_grid(&self) {
        let cards = self.grid_cards.borrow();
        if cards.is_empty() {
            return;
        }
        let cols = grid_columns(self.grid_cols_zoom(), self.pairs_box.width());
        if self.grid_attached.get() && self.grid_cols.get() == cols {
            return;
        }
        for card in cards.iter() {
            self.pairs_box.remove(card);
        }
        for (idx, card) in cards.iter().enumerate() {
            self.pairs_box.attach(
                card,
                (idx % cols) as i32,
                (idx / cols) as i32,
                1,
                1,
            );
        }
        self.grid_cols.set(cols);
        self.grid_attached.set(true);
    }

    fn grid_cols_zoom(&self) -> u8 {
        // Kept in sync by render/resize; the widget field above is the source.
        self.zoom.get()
    }

    /// The detail stage follows the viewport and image ratio, while compare
    /// modes keep their full-width previews.
    pub(crate) fn set_detail_previews_full_width(&self) {
        let zoom = super::THUMB_ZOOM_STEPS - 1;
        self.stage_preview.set_fit(true);
        self.compare_previews.set_zoom(zoom);
    }
}

/// One side of a pair card: a 16:9 still box with a BEFORE/AFTER tag.
pub(super) fn pair_side(
    tag: &str,
    item: &ProgressThumbKey,
    zoom: u8,
) -> (gtk4::Box, gtk4::Picture, PreviewFrame, gtk4::Overlay) {
    let side = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(6)
        .hexpand(true)
        .build();
    let tag_label = gtk4::Label::builder()
        .label(format!("{tag} · {}", item.version))
        .css_classes(["mono", "progress-pair-tag"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .ellipsize(gtk4::pango::EllipsizeMode::End)
        .build();
    let (frame, overlay, picture) = PreviewFrame::new(zoom);
    frame.follow_picture_ratio(&picture);
    side.append(&tag_label);
    side.append(&frame);
    (side, picture, frame, overlay)
}

/// One sidebar row: a thumbnail-sized tile, then a title over a count.
pub(super) fn sidebar_row(
    tile: &impl IsA<gtk4::Widget>,
    title: &str,
    count: &str,
    selected: bool,
) -> gtk4::Button {
    let row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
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
    gtk4::Button::builder()
        .child(&row)
        .css_classes(if selected {
            vec!["research-item", "research-item-selected"]
        } else {
            vec!["research-item"]
        })
        .build()
}
