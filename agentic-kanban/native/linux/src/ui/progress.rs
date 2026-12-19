mod build;
mod data;

use crate::api::attachment_path;
use crate::ui::confirm_modal::ConfirmModal;
use crate::ui::progress_compare::{CompareDraw, CompareMode};
use crate::ui::{ProgressThumbKey, StudioWindow, TopView};
use gtk4::prelude::*;
use gtk4::{gdk, glib};
use std::cell::{Cell, RefCell};
use std::rc::Rc;

pub use self::build::build_progress_page;
pub use self::data::{
    format_short_date, group_stills_by_caption, version_label, BoardProgressStill, CaptionGroup,
};
pub use super::progress_actions::PairCache;

/// One still in the overview grid, keyed for change detection.
fn thumb_key(item: &BoardProgressStill, idx: usize, is_current: bool) -> ProgressThumbKey {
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
pub(super) struct ProgressPairKey {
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
pub(super) fn camera_pairs(groups: &[CaptionGroup]) -> Vec<ProgressPairKey> {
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
pub(super) struct ProgressCameraEntry {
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
pub(super) struct ProgressSidebarKey {
    pub all_selected: bool,
    pub cameras: Vec<ProgressCameraEntry>,
}

/// Builds the sidebar rows: "All cameras" is selected when no camera is.
pub(super) fn sidebar_entries(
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
    pub(super) fn same_rows(&self, next: &ProgressSidebarKey) -> bool {
        self.rows() == next.rows()
    }

    /// Each row's selected state in list order: "All cameras", then cameras.
    pub(super) fn selection(&self) -> impl Iterator<Item = bool> + '_ {
        std::iter::once(self.all_selected).chain(self.cameras.iter().map(|c| c.selected))
    }
}

fn plural(n: usize, one: &str, many: &str) -> String {
    format!("{n} {}", if n == 1 { one } else { many })
}

/// How every Progress still is fitted into its box. Before and after sit in
/// boxes of the same 16:9 size, so they only compare fairly if neither is
/// cropped: `Cover` zooms whichever still's aspect ratio differs more.
/// See REGRESSIONS.md: "Progress stills must not crop to fill their box".
pub(super) const STILL_FIT: gtk4::ContentFit = gtk4::ContentFit::Contain;

/// A 16:9 box that letterboxes a still inside it.
struct StillBox {
    root: gtk4::AspectFrame,
    overlay: gtk4::Overlay,
    picture: gtk4::Picture,
}

/// Builds a 16:9 still box whose size comes from `width`×`height` alone. The
/// picture is an overlay child, which `Overlay` leaves out of its measurement:
/// as the main child, a `Picture`'s natural size follows its image, so two
/// stills of different shapes would get boxes of different sizes.
fn still_box(width: i32, height: i32) -> StillBox {
    let sizer = gtk4::Box::builder()
        .width_request(width)
        .height_request(height)
        .build();
    let picture = gtk4::Picture::builder()
        .can_shrink(true)
        .content_fit(STILL_FIT)
        .halign(gtk4::Align::Fill)
        .valign(gtk4::Align::Fill)
        .build();
    let overlay = gtk4::Overlay::builder()
        .child(&sizer)
        .overflow(gtk4::Overflow::Hidden)
        .css_classes(["still-frame"])
        .build();
    overlay.add_overlay(&picture);
    let root = gtk4::AspectFrame::builder()
        .ratio(16.0 / 9.0)
        .obey_child(false)
        .xalign(0.5)
        .yalign(0.0)
        .hexpand(true)
        .child(&overlay)
        .build();
    StillBox {
        root,
        overlay,
        picture,
    }
}

/// Keeps a chosen version pointing at the same still after the still at
/// `deleted` leaves a list that now has `len` items: later ones shift down
/// one, and the deleted one falls to its next neighbour (or the new last).
pub(super) fn index_after_delete(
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
    pub item: BoardProgressStill,
    pub idx: usize,
    pub count: usize,
}

/// The thumbnail strip as last rendered: its thumbs, and A's index while
/// comparing (A gets a badge).
pub(super) type ProgressStripKey = (Vec<ProgressThumbKey>, Option<usize>);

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
    pub(super) last_camera: RefCell<Option<(String, usize, Option<usize>)>>,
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
    compare_labels: RefCell<Vec<String>>,
    /// Set while render code changes compare controls, so their handlers
    /// don't re-render.
    pub updating_compare: Cell<bool>,
}

/// One side of a pair card: a 16:9 still box with a BEFORE/AFTER tag.
fn pair_side(tag: &str, item: Option<&ProgressThumbKey>) -> (gtk4::Box, Option<gtk4::Picture>) {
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
        .build();
    let still = still_box(344, 194);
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
    (side, picture)
}

const SIDEBAR_THUMB_W: i32 = 64;
const SIDEBAR_THUMB_H: i32 = 36;

/// One sidebar row: a thumbnail-sized tile, then a title over a count.
fn sidebar_row(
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

impl StudioWindow {
    pub(super) fn render_progress_page(self: &Rc<Self>) {
        if self.state.borrow().top_view != TopView::Progress {
            return;
        }
        let stills = self.visible_progress_stills();
        let groups = group_stills_by_caption(&stills);
        if groups.is_empty() {
            self.progress.root.set_visible_child_name("empty");
            return;
        }

        // A selected camera that still exists opens large; otherwise the grid.
        let active_idx = {
            let mut st = self.state.borrow_mut();
            let idx = st
                .progress_selected_camera
                .as_deref()
                .and_then(|k| groups.iter().position(|g| g.key == k));
            if idx.is_none() {
                st.progress_selected_camera = None;
                st.progress_selected_version = None;
            }
            idx
        };
        self.progress.root.set_visible_child_name("content");
        self.render_progress_sidebar(&groups, active_idx.map(|i| groups[i].key.as_str()));
        match active_idx {
            Some(idx) => {
                self.progress.view_stack.set_visible_child_name("detail");
                self.render_progress_detail(&groups[idx]);
            }
            None => {
                self.progress.view_stack.set_visible_child_name("grid");
                self.render_progress_grid(&groups);
            }
        }
    }

    /// Rebuilds the camera sidebar when its rows or selection changed.
    fn render_progress_sidebar(self: &Rc<Self>, groups: &[CaptionGroup], selected: Option<&str>) {
        let entries = sidebar_entries(groups, selected);
        let list = &self.progress.camera_list_box;
        let same_rows = match self.last_rendered_progress_sidebar.borrow().as_ref() {
            Some(last) if *last == entries => return,
            Some(last) => last.same_rows(&entries),
            None => false,
        };
        *self.last_rendered_progress_sidebar.borrow_mut() = Some(entries.clone());
        if same_rows {
            // Only the selection moved: restyle the rows in place so the
            // list keeps its scroll position.
            let mut child = list.first_child();
            for on in entries.selection() {
                let Some(row) = child else { break };
                if on {
                    row.add_css_class("research-item-selected");
                } else {
                    row.remove_css_class("research-item-selected");
                }
                child = row.next_sibling();
            }
            return;
        }
        while let Some(child) = list.first_child() {
            list.remove(&child);
        }

        // "All cameras" gets a glyph in a thumbnail-sized box, so every
        // row's tile and text line up.
        let all_tile = still_box(SIDEBAR_THUMB_W, SIDEBAR_THUMB_H);
        all_tile.root.set_hexpand(false);
        all_tile.root.set_valign(gtk4::Align::Center);
        all_tile.picture.set_visible(false);
        all_tile.overlay.remove_css_class("still-frame");
        all_tile.overlay.add_css_class("still-thumb-frame");
        all_tile.overlay.add_css_class("progress-side-all-tile");
        all_tile.overlay.add_overlay(
            &gtk4::Label::builder()
                .label("▦")
                .halign(gtk4::Align::Center)
                .valign(gtk4::Align::Center)
                .build(),
        );
        let all_btn = sidebar_row(
            &all_tile.root,
            "All cameras",
            &plural(entries.cameras.len(), "camera", "cameras"),
            entries.all_selected,
        );
        all_btn.set_tooltip_text(Some("Every camera's first version | latest"));
        let weak = Rc::downgrade(self);
        all_btn.connect_clicked(move |_| {
            if let Some(s) = weak.upgrade() {
                s.open_progress_camera(None);
            }
        });
        list.append(&all_btn);

        for cam in &entries.cameras {
            let thumb = still_box(SIDEBAR_THUMB_W, SIDEBAR_THUMB_H);
            thumb.root.set_hexpand(false);
            thumb.root.set_valign(gtk4::Align::Center);
            thumb.overlay.remove_css_class("still-frame");
            thumb.overlay.add_css_class("still-thumb-frame");
            let btn = sidebar_row(
                &thumb.root,
                &cam.label,
                &plural(cam.versions, "version", "versions"),
                cam.selected,
            );
            btn.set_tooltip_text(Some(&format!(
                "{} — latest {}",
                cam.label, cam.latest.version
            )));
            let weak = Rc::downgrade(self);
            let key = cam.key.clone();
            btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.open_progress_camera(Some(key.clone()));
                }
            });
            let path = attachment_path(cam.latest.board_id, &cam.latest.slug, cam.latest.index);
            self.load_image_into_picture(&path, &thumb.picture, None);
            list.append(&btn);
        }
    }

    fn render_progress_grid(self: &Rc<Self>, groups: &[CaptionGroup]) {
        let pairs = camera_pairs(groups);
        self.progress
            .grid_count_label
            .set_text(&plural(pairs.len(), "camera", "cameras"));

        // Rebuild only when the pairs changed; images come from the cache.
        if self.last_rendered_progress_pairs.borrow().as_ref() == Some(&pairs) {
            return;
        }
        *self.last_rendered_progress_pairs.borrow_mut() = Some(pairs.clone());
        while let Some(child) = self.progress.pairs_box.first_child() {
            self.progress.pairs_box.remove(&child);
        }

        for pair in &pairs {
            let card = gtk4::Box::builder()
                .orientation(gtk4::Orientation::Vertical)
                .spacing(10)
                .build();

            let head = gtk4::Box::builder()
                .orientation(gtk4::Orientation::Horizontal)
                .spacing(10)
                .build();
            let title = gtk4::Label::builder()
                .label(&pair.label)
                .css_classes(["progress-pair-title"])
                .halign(gtk4::Align::Start)
                .xalign(0.0)
                .hexpand(true)
                .ellipsize(gtk4::pango::EllipsizeMode::End)
                .build();
            let versions = plural(pair.versions, "version", "versions");
            let count = gtk4::Label::builder()
                .label(&versions)
                .css_classes(["mono", "text-dim"])
                .build();
            head.append(&title);
            head.append(&count);

            let sides = gtk4::Box::builder()
                .orientation(gtk4::Orientation::Horizontal)
                .spacing(10)
                .homogeneous(true)
                .build();
            let (before_box, before_pic) = pair_side("BEFORE", pair.before.as_ref());
            let (after_box, after_pic) = pair_side("AFTER", Some(&pair.after));
            sides.append(&before_box);
            sides.append(&after_box);

            card.append(&head);
            card.append(&sides);

            let btn = gtk4::Button::builder()
                .child(&card)
                .css_classes(["progress-pair"])
                .tooltip_text(format!("Open {} with every version", pair.label))
                .build();
            let weak = Rc::downgrade(self);
            let key = pair.key.clone();
            btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.open_progress_camera(Some(key.clone()));
                }
            });

            for (item, pic) in [
                (pair.before.as_ref(), before_pic),
                (Some(&pair.after), after_pic),
            ] {
                if let (Some(item), Some(pic)) = (item, pic) {
                    let path = attachment_path(item.board_id, &item.slug, item.index);
                    self.load_image_into_picture(&path, &pic, None);
                }
            }

            self.progress.pairs_box.append(&btn);
        }
    }

    fn render_progress_detail(self: &Rc<Self>, active_group: &CaptionGroup) {
        let items = &active_group.items;
        let version_idx = {
            let mut st = self.state.borrow_mut();
            let idx = st
                .progress_selected_version
                .filter(|&i| i < items.len())
                .unwrap_or_else(|| items.len().saturating_sub(1));
            st.progress_selected_version = Some(idx);
            idx
        };
        let p = &self.progress;
        let mode = p.compare_mode.get();
        let comparing = mode != CompareMode::Single && items.len() > 1;
        let a_idx = p.compare_a.get().filter(|&i| i < items.len()).unwrap_or(0);
        p.compare_a.set(Some(a_idx));

        let chosen = &items[version_idx];
        let v_name = version_label(&chosen.still, version_idx);
        let a_item = &items[a_idx];
        let a_name = version_label(&a_item.still, a_idx);

        p.title_label.set_text(&active_group.label);
        p.stage_badge.set_text(&v_name);
        p.meta_version_label.set_text(&if comparing {
            format!("{a_name} → {v_name}")
        } else {
            v_name.clone()
        });
        p.meta_title_label.set_text(&chosen.still.title);

        let formatted_date = format_short_date(&chosen.still.added);
        p.meta_date_label.set_text(&formatted_date);
        p.meta_date_label.set_visible(!formatted_date.is_empty());

        p.meta_slug_label.set_text(&chosen.still.slug);
        p.meta_slug_label.set_visible(!chosen.still.slug.is_empty());

        p.prev_btn.set_sensitive(version_idx > 0);
        p.next_btn.set_sensitive(version_idx + 1 < items.len());
        p.prev_btn.set_visible(items.len() > 1);
        p.next_btn.set_visible(items.len() > 1);
        p.prev_btn
            .set_label(if comparing { "← B" } else { "← Prev" });
        p.next_btn
            .set_label(if comparing { "B →" } else { "Next →" });
        p.delete_btn.set_label(&if comparing {
            format!("Delete B ({v_name})")
        } else {
            "Delete still".to_string()
        });
        p.hint_label.set_visible(items.len() > 1);
        p.hint_label.set_text(if comparing {
            "← → change B · Shift+← → change A · click a frame for B, Shift+click for A"
        } else {
            "← → step through versions"
        });

        // Compare toolbar.
        p.updating_compare.set(true);
        p.mode_row.set_visible(items.len() > 1);
        for (m, btn) in &p.mode_btns {
            if btn.is_active() != (*m == mode) {
                btn.set_active(*m == mode);
            }
        }
        p.compare_controls.set_visible(comparing);
        p.diff_controls
            .set_visible(comparing && mode == CompareMode::Difference);
        p.wipe_controls
            .set_visible(comparing && mode == CompareMode::Wipe);
        let labels: Vec<String> = items
            .iter()
            .enumerate()
            .map(|(i, it)| version_label(&it.still, i))
            .collect();
        if *p.compare_labels.borrow() != labels {
            let strs: Vec<&str> = labels.iter().map(String::as_str).collect();
            for model in [&p.a_model, &p.b_model] {
                model.splice(0, model.n_items(), &strs);
            }
            *p.compare_labels.borrow_mut() = labels;
        }
        for (dd, idx) in [(&p.a_dropdown, a_idx), (&p.b_dropdown, version_idx)] {
            if dd.selected() != idx as u32 {
                dd.set_selected(idx as u32);
            }
        }
        p.updating_compare.set(false);

        // Stage.
        let stage_path = attachment_path(chosen.board_id, &chosen.still.slug, chosen.still.index);
        let a_path = attachment_path(a_item.board_id, &a_item.still.slug, a_item.still.index);
        let page = match mode {
            _ if !comparing => "single",
            CompareMode::SideBySide => "side",
            _ => "overlay",
        };
        p.stage_stack.set_visible_child_name(page);
        if comparing {
            p.side_a_tag.set_text(&format!("A · {a_name}"));
            p.side_b_tag.set_text(&format!("B · {v_name}"));
            p.overlay_a_tag.set_text(&format!("A · {a_name}"));
            p.overlay_b_tag.set_text(&format!("B · {v_name}"));
            p.overlay_b_tag.set_visible(mode == CompareMode::Wipe);
            if mode == CompareMode::Difference {
                p.overlay_a_tag.set_text(&format!("|{a_name} − {v_name}|"));
            }
            // The side pictures also feed the overlay modes their textures.
            self.load_image_into_picture(&a_path, &p.side_a_picture, None);
            self.load_image_into_picture(&stage_path, &p.side_b_picture, None);
            self.ensure_compare_pair();
        } else {
            self.load_image_into_picture(&stage_path, &p.stage_picture, Some(&p.stage_empty_label));
        }

        // Sync scrubber (avoid redundant adjustment/value churn)
        *self.updating_progress_scrubber.borrow_mut() = true;
        if items.len() > 1 {
            p.scrubber_row.set_visible(true);
            let upper = (items.len() - 1) as f64;
            let adj = p.scrubber.adjustment();
            if (adj.upper() - upper).abs() > f64::EPSILON || adj.lower().abs() > f64::EPSILON {
                p.scrubber.set_range(0.0, upper);
            }
            let target_val = version_idx as f64;
            if (p.scrubber.value() - target_val).abs() > f64::EPSILON {
                p.scrubber.set_value(target_val);
            }
            p.scrubber_count_label
                .set_text(&format!("{} / {}", version_idx + 1, items.len()));
        } else {
            p.scrubber_row.set_visible(false);
        }
        *self.updating_progress_scrubber.borrow_mut() = false;

        // Rebuild the filmstrip only when items, B or A changed.
        let thumb_keys: Vec<ProgressThumbKey> = items
            .iter()
            .enumerate()
            .map(|(idx, item)| thumb_key(item, idx, idx == version_idx))
            .collect();
        let strip_key: ProgressStripKey = (thumb_keys, comparing.then_some(a_idx));
        if self.last_rendered_progress_thumbs.borrow().as_ref() == Some(&strip_key) {
            return;
        }
        *self.last_rendered_progress_thumbs.borrow_mut() = Some(strip_key.clone());
        while let Some(child) = p.thumbs_box.first_child() {
            p.thumbs_box.remove(&child);
        }

        let mut current_btn: Option<gtk4::Button> = None;
        for (idx, item) in strip_key.0.iter().enumerate() {
            let card_box = gtk4::Box::builder()
                .orientation(gtk4::Orientation::Vertical)
                .spacing(0)
                .build();

            let thumb = still_box(176, 99);
            thumb.root.set_hexpand(false);
            thumb.overlay.remove_css_class("still-frame");
            thumb.overlay.add_css_class("still-thumb-frame");
            if comparing {
                let badges = gtk4::Box::builder()
                    .orientation(gtk4::Orientation::Horizontal)
                    .spacing(4)
                    .halign(gtk4::Align::Start)
                    .valign(gtk4::Align::Start)
                    .margin_start(4)
                    .margin_top(4)
                    .build();
                for (on, text) in [(idx == a_idx, "A"), (item.is_current, "B")] {
                    if on {
                        badges.append(
                            &gtk4::Label::builder()
                                .label(text)
                                .css_classes(if text == "A" {
                                    vec![
                                        "progress-compare-badge",
                                        "progress-compare-badge-a",
                                        "mono",
                                    ]
                                } else {
                                    vec!["progress-compare-badge", "mono"]
                                })
                                .build(),
                        );
                    }
                }
                thumb.overlay.add_overlay(&badges);
            }

            let lbl = gtk4::Label::builder()
                .label(format!("{}  ·  {}", item.version, idx + 1))
                .css_classes(["mono", "progress-thumb-label"])
                .halign(gtk4::Align::Start)
                .xalign(0.0)
                .ellipsize(gtk4::pango::EllipsizeMode::End)
                .max_width_chars(18)
                .build();

            card_box.append(&thumb.root);
            card_box.append(&lbl);

            let mut classes = vec!["progress-thumb"];
            if item.is_current {
                classes.push("progress-thumb-active");
            } else if comparing && idx == a_idx {
                classes.push("progress-thumb-a");
            }
            let btn = gtk4::Button::builder()
                .child(&card_box)
                .css_classes(classes)
                .tooltip_text(format!("{} — {}", item.version, item.title))
                .build();

            let weak = Rc::downgrade(self);
            btn.connect_clicked(move |b| {
                let Some(s) = weak.upgrade() else { return };
                let shift = b
                    .display()
                    .default_seat()
                    .and_then(|seat| seat.keyboard())
                    .is_some_and(|k| k.modifier_state().contains(gdk::ModifierType::SHIFT_MASK));
                if shift && s.progress.compare_mode.get() != CompareMode::Single {
                    s.progress.compare_a.set(Some(idx));
                } else {
                    s.state.borrow_mut().progress_selected_version = Some(idx);
                }
                s.render_progress_page();
            });

            let thumb_path = attachment_path(item.board_id, &item.slug, item.index);
            self.load_image_into_picture(&thumb_path, &thumb.picture, None);

            let wrap = gtk4::Overlay::builder()
                .css_classes(["progress-thumb-wrap"])
                .build();
            wrap.set_child(Some(&btn));
            let trash = gtk4::Button::builder()
                .child(&gtk4::Image::from_icon_name("user-trash-symbolic"))
                .css_classes(["progress-thumb-delete"])
                .halign(gtk4::Align::End)
                .valign(gtk4::Align::Start)
                .margin_top(4)
                .margin_end(4)
                .tooltip_text(format!("Delete {}", item.version))
                .build();
            trash.update_property(&[gtk4::accessible::Property::Label(&format!(
                "Delete {}",
                item.version
            ))]);
            let weak = Rc::downgrade(self);
            trash.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.ask_delete_progress_still(Some(idx));
                }
            });
            wrap.add_overlay(&trash);

            if item.is_current {
                current_btn = Some(btn.clone());
            }
            p.thumbs_box.append(&wrap);
        }

        // Keep the current frame in view once the strip is laid out.
        if let Some(btn) = current_btn {
            let scroll = p.thumbs_scroll.clone();
            let strip = p.thumbs_box.clone();
            glib::idle_add_local_once(move || {
                let Some(bounds) = btn.compute_bounds(&strip) else {
                    return;
                };
                let adj = scroll.hadjustment();
                let (x, w) = (f64::from(bounds.x()), f64::from(bounds.width()));
                let page = adj.page_size();
                if x < adj.value() || x + w > adj.value() + page {
                    adj.set_value((x + w / 2.0 - page / 2.0).max(0.0));
                }
            });
        }
    }
}
