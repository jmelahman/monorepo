use crate::api::{attachment_path, ProgressStill};
use crate::protocol::project_boards_for;
use crate::ui::progress_compare::{self, CompareDraw, CompareMode, ComparePair, DiffStyle};
use crate::ui::research::RESEARCH_SIDEBAR_WIDTH;
use crate::ui::{ImageCacheEntry, ProgressThumbKey, StudioWindow, TopView, IMAGE_MISSING};
use gtk4::prelude::*;
use gtk4::{gdk, gio, glib};
use std::cell::{Cell, RefCell};
use std::collections::{HashMap, HashSet};
use std::rc::Rc;

/// A progress still paired with the board it belongs to.
#[derive(Debug, Clone, PartialEq, Eq)]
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
/// skipping empty captions and preserving first-seen order.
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

/// The thumbnail strip as last rendered: its thumbs, and A's index while
/// comparing (A gets a badge).
pub(super) type ProgressStripKey = (Vec<ProgressThumbKey>, Option<usize>);

/// Which two attachment paths a compare pair is for: (A, B).
type PairKey = (String, String);

/// Computed compare pairs, most recently used last, so stepping back and
/// forth between versions reuses them.
#[derive(Default)]
pub struct PairCache {
    entries: Vec<(PairKey, Rc<ComparePair>)>,
    in_flight: HashSet<PairKey>,
    failed: HashSet<PairKey>,
}

const PAIR_CACHE_SIZE: usize = 6;

impl PairCache {
    fn get(&mut self, key: &PairKey) -> Option<Rc<ComparePair>> {
        let pos = self.entries.iter().position(|(k, _)| k == key)?;
        let entry = self.entries.remove(pos);
        let pair = entry.1.clone();
        self.entries.push(entry);
        Some(pair)
    }

    fn insert(&mut self, key: PairKey, pair: Rc<ComparePair>) {
        self.entries.retain(|(k, _)| k != &key);
        self.entries.push((key, pair));
        if self.entries.len() > PAIR_CACHE_SIZE {
            self.entries.remove(0);
        }
    }

    pub fn clear(&mut self) {
        self.entries.clear();
        self.in_flight.clear();
        self.failed.clear();
    }
}

/// The step a Left/Right key makes in the detail view: B (the shown version)
/// by default, A with Shift while comparing. `None` leaves the key alone.
pub(super) fn arrow_step(
    right: bool,
    shift: bool,
    comparing: bool,
) -> Option<(CompareTarget, isize)> {
    let delta = if right { 1 } else { -1 };
    match (shift, comparing) {
        (false, _) => Some((CompareTarget::B, delta)),
        (true, true) => Some((CompareTarget::A, delta)),
        (true, false) => None,
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(super) enum CompareTarget {
    A,
    B,
}

/// A small mono tag over a still (`A · v1`).
fn compare_tag(halign: gtk4::Align) -> gtk4::Label {
    gtk4::Label::builder()
        .css_classes(["progress-compare-tag", "mono"])
        .halign(halign)
        .valign(gtk4::Align::Start)
        .margin_start(8)
        .margin_end(8)
        .margin_top(8)
        .build()
}

fn segmented(labels: &[&str]) -> (gtk4::Box, Vec<gtk4::ToggleButton>) {
    let row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .css_classes(["linked", "progress-segmented"])
        .build();
    let mut btns: Vec<gtk4::ToggleButton> = Vec::new();
    for label in labels {
        let btn = gtk4::ToggleButton::builder()
            .label(*label)
            .css_classes(["studio-btn", "progress-mode-btn"])
            .build();
        if let Some(first) = btns.first() {
            btn.set_group(Some(first));
        }
        row.append(&btn);
        btns.push(btn);
    }
    (row, btns)
}

fn labeled_scale(
    label: &str,
    lo: f64,
    hi: f64,
    value: f64,
    width: i32,
) -> (gtk4::Box, gtk4::Scale) {
    let row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(8)
        .valign(gtk4::Align::Center)
        .build();
    let scale = gtk4::Scale::with_range(gtk4::Orientation::Horizontal, lo, hi, 1.0);
    scale.set_draw_value(false);
    scale.set_round_digits(0);
    scale.set_value(value);
    scale.set_width_request(width);
    scale.add_css_class("studio-scale");
    row.append(
        &gtk4::Label::builder()
            .label(label)
            .css_classes(["mono", "text-dim"])
            .build(),
    );
    row.append(&scale);
    (row, scale)
}

fn version_dropdown() -> (gtk4::DropDown, gtk4::StringList) {
    let model = gtk4::StringList::new(&[]);
    let dd = gtk4::DropDown::builder()
        .model(&model)
        .css_classes(["progress-version-dropdown"])
        .build();
    (dd, model)
}

pub struct ProgressWidgets {
    pub root: gtk4::Stack,
    /// "grid" (every camera) or "detail" (one camera's timeline), right of
    /// the sidebar.
    pub view_stack: gtk4::Stack,
    pub camera_list_box: gtk4::Box,
    pub grid_count_label: gtk4::Label,
    pub pairs_box: gtk4::FlowBox,
    pub title_label: gtk4::Label,
    pub stage_picture: gtk4::Picture,
    pub stage_badge: gtk4::Label,
    pub stage_empty_label: gtk4::Label,
    pub meta_version_label: gtk4::Label,
    pub meta_title_label: gtk4::Label,
    pub meta_date_label: gtk4::Label,
    pub meta_slug_label: gtk4::Label,
    pub prev_btn: gtk4::Button,
    pub next_btn: gtk4::Button,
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

fn build_empty_state() -> gtk4::Box {
    let empty_outer = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .halign(gtk4::Align::Center)
        .valign(gtk4::Align::Center)
        .hexpand(true)
        .vexpand(true)
        .spacing(12)
        .width_request(560)
        .css_classes(["studio-empty-state"])
        .build();

    let empty_heading = gtk4::Label::builder()
        .label("No progress yet")
        .css_classes(["placeholder-heading"])
        .halign(gtk4::Align::Start)
        .build();

    let empty_desc = gtk4::Label::builder()
        .label("When a ticket attaches stills of the same view (for example the coast descent) across versions, they line up here as a timeline.")
        .css_classes(["text-dim", "mono"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .max_width_chars(68)
        .build();

    let empty_hint = gtk4::Label::builder()
        .label("Attach images to a ticket with the same caption and a group per version:")
        .css_classes(["text-dim", "mono"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .max_width_chars(68)
        .build();

    let empty_cmd = gtk4::Label::builder()
        .label("kanban files attach SLUG PATH --caption \"coast descent\" --group v12")
        .css_classes(["studio-code-block", "mono"])
        .halign(gtk4::Align::Fill)
        .xalign(0.0)
        .selectable(true)
        .wrap(true)
        .build();

    empty_outer.append(&empty_heading);
    empty_outer.append(&empty_desc);
    empty_outer.append(&empty_hint);
    empty_outer.append(&empty_cmd);
    empty_outer
}

fn screen_header(title: &gtk4::Label, subtitle: &str) -> gtk4::Box {
    let header_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(14)
        .valign(gtk4::Align::Center)
        .build();
    let subtitle_label = gtk4::Label::builder()
        .label(subtitle)
        .css_classes(["screen-subtitle"])
        .halign(gtk4::Align::Start)
        .build();
    header_row.append(title);
    header_row.append(&subtitle_label);
    header_row
}

fn scroll_page(child: &impl IsA<gtk4::Widget>) -> gtk4::ScrolledWindow {
    gtk4::ScrolledWindow::builder()
        .hexpand(true)
        .vexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::Never)
        .child(child)
        .build()
}

pub fn build_progress_page() -> ProgressWidgets {
    let root = gtk4::Stack::builder()
        .transition_type(gtk4::StackTransitionType::None)
        .hhomogeneous(false)
        .vhomogeneous(false)
        .hexpand(true)
        .vexpand(true)
        .css_classes(["pane-progress"])
        .build();

    // Overview: every camera's before|after pair at once.
    let grid_content = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(16)
        .hexpand(true)
        .vexpand(true)
        .css_classes(["progress-content"])
        .build();
    let grid_title = gtk4::Label::builder()
        .label("Progress")
        .css_classes(["screen-title"])
        .halign(gtk4::Align::Start)
        .build();
    let grid_header = screen_header(&grid_title, "first version | latest, every camera");
    let grid_spacer = gtk4::Box::builder().hexpand(true).build();
    let grid_count_label = gtk4::Label::builder()
        .label("")
        .css_classes(["mono", "text-dim"])
        .build();
    grid_header.append(&grid_spacer);
    grid_header.append(&grid_count_label);

    let pairs_box = gtk4::FlowBox::builder()
        .selection_mode(gtk4::SelectionMode::None)
        .homogeneous(true)
        .min_children_per_line(1)
        .max_children_per_line(4)
        .column_spacing(16)
        .row_spacing(16)
        .valign(gtk4::Align::Start)
        .build();

    grid_content.append(&grid_header);
    grid_content.append(&pairs_box);

    // Detail: one camera large, with its whole timeline.
    let content = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(16)
        .hexpand(true)
        .vexpand(true)
        .css_classes(["progress-content"])
        .build();

    let title_label = gtk4::Label::builder()
        .label("Progress")
        .css_classes(["screen-title"])
        .halign(gtk4::Align::Start)
        .build();
    let header_row = screen_header(&title_label, "the same camera, every version");

    // Stage row: 16:9 main still on left, metadata + prev/next on right
    let stage_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(20)
        .hexpand(true)
        .build();

    let stage = still_box(720, 405);
    stage.root.set_xalign(0.0);
    let stage_picture = stage.picture.clone();

    let stage_empty_label = gtk4::Label::builder()
        .label("Loading still…")
        .css_classes(["mono", "text-dim"])
        .halign(gtk4::Align::Center)
        .valign(gtk4::Align::Center)
        .build();

    let stage_badge = gtk4::Label::builder()
        .label("")
        .css_classes(["image-caption-overlay", "mono"])
        .halign(gtk4::Align::Fill)
        .valign(gtk4::Align::End)
        .xalign(0.0)
        .build();

    stage.overlay.add_overlay(&stage_empty_label);
    stage.overlay.add_overlay(&stage_badge);
    stage.overlay.set_tooltip_text(Some(
        "Click the left or right side for the previous or next version (or ← →)",
    ));
    let stage_overlay = stage.overlay.clone();

    // Side by side: A and B each letterboxed in their own box.
    let side_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(10)
        .homogeneous(true)
        .hexpand(true)
        .build();
    let side_a = still_box(440, 248);
    let side_b = still_box(440, 248);
    let side_a_tag = compare_tag(gtk4::Align::Start);
    let side_b_tag = compare_tag(gtk4::Align::Start);
    side_a.overlay.add_overlay(&side_a_tag);
    side_b.overlay.add_overlay(&side_b_tag);
    side_row.append(&side_a.root);
    side_row.append(&side_b.root);

    // Wipe and Difference: one box, drawn with cairo from the computed pair.
    let overlay_box = still_box(720, 405);
    overlay_box.root.set_xalign(0.0);
    overlay_box.picture.set_visible(false);
    let overlay_area = gtk4::DrawingArea::builder()
        .hexpand(true)
        .vexpand(true)
        .build();
    let compare_draw = Rc::new(RefCell::new(CompareDraw::default()));
    {
        let state = compare_draw.clone();
        overlay_area.set_draw_func(move |_, cr, w, h| progress_compare::draw(&state, cr, w, h));
    }
    let overlay_status = gtk4::Label::builder()
        .label("Computing difference…")
        .css_classes(["mono", "text-dim"])
        .halign(gtk4::Align::Center)
        .valign(gtk4::Align::Center)
        .build();
    let overlay_a_tag = compare_tag(gtk4::Align::Start);
    let overlay_b_tag = compare_tag(gtk4::Align::End);
    let overlay_info = gtk4::Label::builder()
        .css_classes(["progress-compare-tag", "mono"])
        .halign(gtk4::Align::End)
        .valign(gtk4::Align::End)
        .margin_end(8)
        .margin_bottom(8)
        .build();
    overlay_box.overlay.add_overlay(&overlay_area);
    overlay_box.overlay.add_overlay(&overlay_status);
    overlay_box.overlay.add_overlay(&overlay_a_tag);
    overlay_box.overlay.add_overlay(&overlay_b_tag);
    overlay_box.overlay.add_overlay(&overlay_info);
    for tag in [&overlay_a_tag, &overlay_b_tag, &overlay_info] {
        tag.set_can_target(false);
    }
    overlay_status.set_can_target(false);

    let stage_stack = gtk4::Stack::builder()
        .transition_type(gtk4::StackTransitionType::None)
        .hhomogeneous(false)
        .vhomogeneous(false)
        .hexpand(true)
        .build();
    stage_stack.add_named(&stage.root, Some("single"));
    stage_stack.add_named(&side_row, Some("side"));
    stage_stack.add_named(&overlay_box.root, Some("overlay"));

    let meta_col = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(8)
        .valign(gtk4::Align::Start)
        .width_request(280)
        .css_classes(["progress-meta-col"])
        .build();

    let meta_version_label = gtk4::Label::builder()
        .label("")
        .css_classes(["mono", "text-secondary"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .build();

    let meta_title_label = gtk4::Label::builder()
        .label("")
        .css_classes(["progress-meta-title"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .build();

    let meta_date_label = gtk4::Label::builder()
        .label("")
        .css_classes(["mono", "text-dim"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .build();

    let meta_slug_label = gtk4::Label::builder()
        .label("")
        .css_classes(["mono-tag"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .build();

    let nav_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(8)
        .margin_top(12)
        .build();
    let prev_btn = gtk4::Button::builder()
        .label("← Prev")
        .css_classes(["studio-btn"])
        .build();
    let next_btn = gtk4::Button::builder()
        .label("Next →")
        .css_classes(["studio-btn"])
        .build();
    nav_row.append(&prev_btn);
    nav_row.append(&next_btn);

    meta_col.append(&meta_version_label);
    meta_col.append(&meta_title_label);
    meta_col.append(&meta_date_label);
    meta_col.append(&meta_slug_label);
    meta_col.append(&nav_row);
    let hint_label = gtk4::Label::builder()
        .label("")
        .css_classes(["mono", "text-dim", "progress-hint"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .max_width_chars(36)
        .build();
    meta_col.append(&hint_label);

    stage_row.append(&stage_stack);
    stage_row.append(&meta_col);

    // Version scrubber row
    let scrubber_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(12)
        .valign(gtk4::Align::Center)
        .css_classes(["progress-scrubber-row"])
        .build();

    let scrubber_label = gtk4::Label::builder()
        .label("TIMELINE")
        .css_classes(["mono-tag"])
        .build();

    let scrubber = gtk4::Scale::with_range(gtk4::Orientation::Horizontal, 0.0, 1.0, 1.0);
    scrubber.set_draw_value(false);
    scrubber.set_hexpand(true);
    scrubber.set_round_digits(0);
    scrubber.add_css_class("studio-scale");

    let scrubber_count_label = gtk4::Label::builder()
        .label("1 / 1")
        .css_classes(["mono", "text-dim"])
        .build();

    scrubber_row.append(&scrubber_label);
    scrubber_row.append(&scrubber);
    scrubber_row.append(&scrubber_count_label);

    // Filmstrip: every version in one scrollable row.
    let thumbs_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(10)
        .halign(gtk4::Align::Start)
        .valign(gtk4::Align::Start)
        .build();
    let thumbs_scroll = gtk4::ScrolledWindow::builder()
        .hexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::Automatic)
        .vscrollbar_policy(gtk4::PolicyType::Never)
        .propagate_natural_height(true)
        .child(&thumbs_box)
        .css_classes(["progress-filmstrip"])
        .build();

    // Compare toolbar: mode, then A/B pickers and the mode's own controls.
    let mode_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(12)
        .valign(gtk4::Align::Center)
        .build();
    let (mode_seg, mode_toggle_btns) = segmented(&CompareMode::ALL.map(CompareMode::label));
    let mode_btns: Vec<(CompareMode, gtk4::ToggleButton)> =
        CompareMode::ALL.into_iter().zip(mode_toggle_btns).collect();
    let compare_controls = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(6)
        .valign(gtk4::Align::Center)
        .build();
    let (a_dropdown, a_model) = version_dropdown();
    let (b_dropdown, b_model) = version_dropdown();
    let swap_btn = gtk4::Button::builder()
        .label("⇄")
        .tooltip_text("Swap A and B")
        .css_classes(["studio-btn"])
        .build();
    let tag = |text: &str| {
        gtk4::Label::builder()
            .label(text)
            .css_classes(["mono", "text-dim"])
            .build()
    };
    compare_controls.append(&tag("A"));
    compare_controls.append(&a_dropdown);
    compare_controls.append(&swap_btn);
    compare_controls.append(&tag("B"));
    compare_controls.append(&b_dropdown);
    let diff_controls = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(12)
        .valign(gtk4::Align::Center)
        .build();
    let (style_seg, style_btns) = segmented(&["Delta", "Tint over B"]);
    let delta_btn = style_btns[0].clone();
    let tint_btn = style_btns[1].clone();
    delta_btn.set_active(true);
    let (gain_row, gain_scale) = labeled_scale("Amplify", 1.0, 16.0, 4.0, 120);
    diff_controls.append(&style_seg);
    diff_controls.append(&gain_row);
    let (wipe_controls, wipe_scale) = labeled_scale("Wipe", 0.0, 100.0, 50.0, 160);
    mode_row.append(&mode_seg);
    mode_row.append(&compare_controls);
    mode_row.append(&diff_controls);
    mode_row.append(&wipe_controls);

    content.append(&header_row);
    content.append(&mode_row);
    content.append(&stage_row);
    content.append(&scrubber_row);
    content.append(&thumbs_scroll);

    // Sidebar: "All cameras", then one row per camera, like Research's.
    let sidebar = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(0)
        .width_request(RESEARCH_SIDEBAR_WIDTH)
        .hexpand(false)
        .vexpand(true)
        .css_classes(["pane-overview", "research-sidebar"])
        .build();
    let sidebar_header = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .height_request(44)
        .css_classes(["pane-header", "research-sidebar-header"])
        .build();
    sidebar_header.append(
        &gtk4::Label::builder()
            .label("CAMERAS")
            .css_classes(["section-label"])
            .halign(gtk4::Align::Start)
            .valign(gtk4::Align::Center)
            .build(),
    );
    let camera_list_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(0)
        .margin_top(8)
        .margin_bottom(16)
        .css_classes(["research-list"])
        .build();
    let list_scroll = gtk4::ScrolledWindow::builder()
        .vexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::Never)
        .vscrollbar_policy(gtk4::PolicyType::Automatic)
        .min_content_height(0)
        .child(&camera_list_box)
        .build();
    sidebar.append(&sidebar_header);
    sidebar.append(&list_scroll);

    let view_stack = gtk4::Stack::builder()
        .transition_type(gtk4::StackTransitionType::None)
        .hhomogeneous(false)
        .vhomogeneous(false)
        .hexpand(true)
        .vexpand(true)
        .build();
    view_stack.add_named(&scroll_page(&grid_content), Some("grid"));
    view_stack.add_named(&scroll_page(&content), Some("detail"));

    let split = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(0)
        .hexpand(true)
        .vexpand(true)
        .build();
    split.append(&sidebar);
    split.append(&view_stack);

    root.add_named(&build_empty_state(), Some("empty"));
    root.add_named(&split, Some("content"));
    root.set_visible_child_name("empty");

    ProgressWidgets {
        root,
        view_stack,
        camera_list_box,
        grid_count_label,
        pairs_box,
        title_label,
        stage_picture,
        stage_badge,
        stage_empty_label,
        meta_version_label,
        meta_title_label,
        meta_date_label,
        meta_slug_label,
        prev_btn,
        next_btn,
        scrubber_row,
        scrubber,
        scrubber_count_label,
        thumbs_scroll,
        thumbs_box,
        mode_row,
        mode_btns,
        compare_controls,
        a_dropdown,
        a_model,
        b_dropdown,
        b_model,
        swap_btn,
        diff_controls,
        delta_btn,
        tint_btn,
        gain_scale,
        wipe_controls,
        wipe_scale,
        stage_stack,
        stage_overlay,
        side_a_picture: side_a.picture,
        side_b_picture: side_b.picture,
        side_a_tag,
        side_b_tag,
        overlay_area,
        overlay_status,
        overlay_a_tag,
        overlay_b_tag,
        overlay_info,
        hint_label,
        compare_draw,
        compare_cache: RefCell::new(PairCache::default()),
        compare_mode: Cell::new(CompareMode::Single),
        compare_a: Cell::new(None),
        compare_labels: RefCell::new(Vec::new()),
        updating_compare: Cell::new(false),
    }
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

/// Drops stills whose attachment the server answered is missing. The server
/// already leaves out stills whose file is gone; this covers one removed after
/// the list was fetched.
pub(super) fn drop_missing_stills(
    stills: Vec<BoardProgressStill>,
    is_missing: impl Fn(&str) -> bool,
) -> Vec<BoardProgressStill> {
    stills
        .into_iter()
        .filter(|s| !is_missing(&attachment_path(s.board_id, &s.still.slug, s.still.index)))
        .collect()
}

impl StudioWindow {
    /// Returns all progress stills visible under the current project filter,
    /// leaving out any whose file the server reported missing.
    pub(super) fn visible_progress_stills(&self) -> Vec<BoardProgressStill> {
        let st = self.state.borrow();
        let projects = project_boards_for(&st.boards, st.director_board.as_ref());
        let mut out = Vec::new();
        for b in projects {
            if let Some(fid) = st.selected_project_filter {
                if b.id != fid {
                    continue;
                }
            }
            if let Some(stills) = st.progress_by_board.get(&b.id) {
                for s in stills {
                    out.push(BoardProgressStill {
                        board_id: b.id,
                        still: s.clone(),
                    });
                }
            }
        }
        drop(st);
        let cache = self.image_cache.borrow();
        drop_missing_stills(out, |path| {
            matches!(
                cache.get(path),
                Some(ImageCacheEntry::Failed {
                    message: IMAGE_MISSING,
                    ..
                })
            )
        })
    }

    /// Opens one camera large, at its latest version.
    pub(super) fn open_progress_camera(self: &Rc<Self>, key: Option<String>) {
        {
            let mut st = self.state.borrow_mut();
            st.progress_selected_camera = key;
            st.progress_selected_version = None;
        }
        self.progress.compare_a.set(None);
        self.render_progress_page();
    }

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
        if self.last_rendered_progress_sidebar.borrow().as_ref() == Some(&entries) {
            return;
        }
        *self.last_rendered_progress_sidebar.borrow_mut() = Some(entries.clone());
        let list = &self.progress.camera_list_box;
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

            if item.is_current {
                current_btn = Some(btn.clone());
            }
            p.thumbs_box.append(&btn);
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

    /// Shows the computed pair for the current A and B in the overlay box,
    /// computing it on a worker thread the first time.
    pub(super) fn ensure_compare_pair(self: &Rc<Self>) {
        let p = &self.progress;
        if !p.compare_mode.get().is_overlay()
            || p.stage_stack.visible_child_name().as_deref() != Some("overlay")
        {
            return;
        }
        let texture = |pic: &gtk4::Picture| pic.paintable().and_downcast::<gdk::Texture>();
        let key: PairKey = (
            p.side_a_picture.widget_name().to_string(),
            p.side_b_picture.widget_name().to_string(),
        );
        let (Some(ta), Some(tb)) = (texture(&p.side_a_picture), texture(&p.side_b_picture)) else {
            p.compare_draw.borrow_mut().pair = None;
            p.overlay_status.set_text("Loading stills…");
            p.overlay_status.set_visible(true);
            p.overlay_info.set_visible(false);
            p.overlay_area.queue_draw();
            return;
        };
        let hit = p.compare_cache.borrow_mut().get(&key);
        {
            let mut draw = p.compare_draw.borrow_mut();
            draw.mode = p.compare_mode.get();
            draw.pair = hit.clone();
        }
        p.overlay_area.queue_draw();
        if let Some(pair) = hit {
            p.overlay_status.set_visible(false);
            p.overlay_info.set_text(&format!(
                "{:.1}% changed · {}×{}",
                pair.changed * 100.0,
                pair.width,
                pair.height
            ));
            p.overlay_info
                .set_visible(p.compare_mode.get() == CompareMode::Difference);
            return;
        }
        p.overlay_info.set_visible(false);
        p.overlay_status.set_visible(true);
        let mut cache = p.compare_cache.borrow_mut();
        if cache.failed.contains(&key) {
            p.overlay_status.set_text("Difference unavailable");
            return;
        }
        p.overlay_status.set_text("Computing difference…");
        if !cache.in_flight.insert(key.clone()) {
            return;
        }
        drop(cache);
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = gio::spawn_blocking(move || progress_compare::compute_pair(&ta, &tb)).await;
            let Some(s) = weak.upgrade() else { return };
            {
                let mut cache = s.progress.compare_cache.borrow_mut();
                cache.in_flight.remove(&key);
                match res.ok().and_then(ComparePair::from_pixels) {
                    Some(pair) => cache.insert(key, Rc::new(pair)),
                    None => {
                        cache.failed.insert(key);
                    }
                }
            }
            s.ensure_compare_pair();
        });
    }

    fn step_progress_compare_a(self: &Rc<Self>, delta: isize) {
        let stills = self.visible_progress_stills();
        let groups = group_stills_by_caption(&stills);
        let active_key = self.state.borrow().progress_selected_camera.clone();
        let Some(len) = active_key
            .as_deref()
            .and_then(|k| groups.iter().find(|g| g.key == k))
            .map(|g| g.items.len())
            .filter(|&n| n > 0)
        else {
            return;
        };
        let cur = self.progress.compare_a.get().unwrap_or(0).min(len - 1);
        let next = (cur as isize + delta).clamp(0, (len - 1) as isize) as usize;
        if next != cur {
            self.progress.compare_a.set(Some(next));
            self.render_progress_page();
        }
    }

    /// Whether Left/Right should go to the focused widget instead (a slider
    /// or dropdown handles arrows itself).
    fn focus_takes_arrows(&self) -> bool {
        let mut cur = gtk4::prelude::GtkWindowExt::focus(&self.window);
        while let Some(w) = cur {
            if w.is::<gtk4::Scale>() || w.is::<gtk4::DropDown>() || w.is::<gtk4::Popover>() {
                return true;
            }
            cur = w.parent();
        }
        false
    }

    /// Wires the compare toolbar, the overlay's wipe drag, the stage's click
    /// targets and Left/Right keys.
    pub(super) fn wire_progress_compare(self: &Rc<Self>) {
        let p = &self.progress;
        for (mode, btn) in &p.mode_btns {
            let weak = Rc::downgrade(self);
            let mode = *mode;
            btn.connect_toggled(move |b| {
                let Some(s) = weak.upgrade() else { return };
                if s.progress.updating_compare.get() || !b.is_active() {
                    return;
                }
                s.progress.compare_mode.set(mode);
                s.progress.compare_draw.borrow_mut().mode = mode;
                s.render_progress_page();
            });
        }
        {
            let weak = Rc::downgrade(self);
            p.a_dropdown.connect_selected_notify(move |dd| {
                let Some(s) = weak.upgrade() else { return };
                if s.progress.updating_compare.get() || dd.selected() == gtk4::INVALID_LIST_POSITION
                {
                    return;
                }
                s.progress.compare_a.set(Some(dd.selected() as usize));
                s.render_progress_page();
            });
        }
        {
            let weak = Rc::downgrade(self);
            p.b_dropdown.connect_selected_notify(move |dd| {
                let Some(s) = weak.upgrade() else { return };
                if s.progress.updating_compare.get() || dd.selected() == gtk4::INVALID_LIST_POSITION
                {
                    return;
                }
                s.state.borrow_mut().progress_selected_version = Some(dd.selected() as usize);
                s.render_progress_page();
            });
        }
        {
            let weak = Rc::downgrade(self);
            p.swap_btn.connect_clicked(move |_| {
                let Some(s) = weak.upgrade() else { return };
                let b = s.state.borrow().progress_selected_version;
                let a = s.progress.compare_a.get();
                s.progress.compare_a.set(b);
                s.state.borrow_mut().progress_selected_version = a;
                s.render_progress_page();
            });
        }
        for (btn, style) in [
            (&p.delta_btn, DiffStyle::Delta),
            (&p.tint_btn, DiffStyle::Tint),
        ] {
            let weak = Rc::downgrade(self);
            btn.connect_toggled(move |b| {
                let Some(s) = weak.upgrade() else { return };
                if b.is_active() {
                    s.progress.compare_draw.borrow_mut().style = style;
                    s.progress.overlay_area.queue_draw();
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            p.gain_scale.connect_value_changed(move |sc| {
                let Some(s) = weak.upgrade() else { return };
                s.progress.compare_draw.borrow_mut().gain = sc.value().round().max(1.0) as u32;
                s.progress.overlay_area.queue_draw();
            });
        }
        {
            let weak = Rc::downgrade(self);
            p.wipe_scale.connect_value_changed(move |sc| {
                let Some(s) = weak.upgrade() else { return };
                s.progress.compare_draw.borrow_mut().wipe = sc.value() / 100.0;
                s.progress.overlay_area.queue_draw();
            });
        }

        // Dragging over the wipe moves the split.
        {
            let drag = gtk4::GestureDrag::new();
            let set_wipe = {
                let weak = Rc::downgrade(self);
                move |x: f64| {
                    let Some(s) = weak.upgrade() else { return };
                    let p = &s.progress;
                    if p.compare_mode.get() != CompareMode::Wipe {
                        return;
                    }
                    let area = &p.overlay_area;
                    let rect = progress_compare::pair_rect(
                        &p.compare_draw.borrow(),
                        f64::from(area.width()),
                        f64::from(area.height()),
                    );
                    if let Some((rx, _, rw, _)) = rect.filter(|r| r.2 > 0.0) {
                        p.wipe_scale
                            .set_value(((x - rx) / rw).clamp(0.0, 1.0) * 100.0);
                    }
                }
            };
            let begin = set_wipe.clone();
            drag.connect_drag_begin(move |_, x, _| begin(x));
            drag.connect_drag_update(move |g, dx, _| {
                if let Some((x, _)) = g.start_point() {
                    set_wipe(x + dx);
                }
            });
            p.overlay_area.add_controller(drag);
        }

        // Clicking the left or right third of the single stage steps.
        {
            let click = gtk4::GestureClick::new();
            let weak = Rc::downgrade(self);
            click.connect_released(move |g, _, x, _| {
                let Some(s) = weak.upgrade() else { return };
                let Some(w) = g.widget() else { return };
                let width = f64::from(w.width());
                if x < width / 3.0 {
                    s.step_progress_version(-1);
                } else if x > width * 2.0 / 3.0 {
                    s.step_progress_version(1);
                }
            });
            p.stage_overlay.add_controller(click);
        }

        // A picture getting its texture may complete a pending pair.
        for pic in [&p.side_a_picture, &p.side_b_picture] {
            let weak = Rc::downgrade(self);
            pic.connect_paintable_notify(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.ensure_compare_pair();
                }
            });
        }

        // Left/Right step versions anywhere on the detail view, before
        // GTK's focus navigation takes them.
        let keys = gtk4::EventControllerKey::new();
        keys.set_propagation_phase(gtk4::PropagationPhase::Capture);
        let weak = Rc::downgrade(self);
        keys.connect_key_pressed(move |_, key, _, state| {
            let Some(s) = weak.upgrade() else {
                return glib::Propagation::Proceed;
            };
            let right = match key {
                gdk::Key::Left => false,
                gdk::Key::Right => true,
                _ => return glib::Propagation::Proceed,
            };
            let in_detail = {
                let st = s.state.borrow();
                st.top_view == TopView::Progress && st.progress_selected_camera.is_some()
            };
            let blocked = gdk::ModifierType::CONTROL_MASK
                | gdk::ModifierType::ALT_MASK
                | gdk::ModifierType::SUPER_MASK
                | gdk::ModifierType::META_MASK;
            if !in_detail
                || state.intersects(blocked)
                || s.settings.backdrop.is_visible()
                || s.brief_editor.backdrop.is_visible()
                || s.form_modal.is_open()
                || s.focus_kind() != crate::shortcuts::FocusKind::Other
                || s.focus_takes_arrows()
            {
                return glib::Propagation::Proceed;
            }
            let comparing = s.progress.compare_mode.get() != CompareMode::Single;
            let shift = state.contains(gdk::ModifierType::SHIFT_MASK);
            match arrow_step(right, shift, comparing) {
                Some((CompareTarget::A, d)) => s.step_progress_compare_a(d),
                Some((CompareTarget::B, d)) => s.step_progress_version(d),
                None => return glib::Propagation::Proceed,
            }
            glib::Propagation::Stop
        });
        self.window.add_controller(keys);
    }

    pub(super) fn step_progress_version(self: &Rc<Self>, delta: isize) {
        let stills = self.visible_progress_stills();
        let groups = group_stills_by_caption(&stills);
        let active_key = self.state.borrow().progress_selected_camera.clone();
        let Some(group) = active_key
            .as_deref()
            .and_then(|k| groups.iter().find(|g| g.key == k))
        else {
            return;
        };
        if group.items.is_empty() {
            return;
        }
        let cur = self
            .state
            .borrow()
            .progress_selected_version
            .unwrap_or_else(|| group.items.len() - 1);
        let next = (cur as isize + delta).clamp(0, (group.items.len() - 1) as isize) as usize;
        if next != cur {
            self.state.borrow_mut().progress_selected_version = Some(next);
            self.render_progress_page();
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn sample_still(board_id: i64, slug: &str, caption: &str, group: &str) -> BoardProgressStill {
        BoardProgressStill {
            board_id,
            still: ProgressStill {
                slug: slug.to_string(),
                title: format!("Title {slug}"),
                index: 0,
                caption: caption.to_string(),
                group: group.to_string(),
                added: "2026-12-15T20:10:00Z".to_string(),
            },
        }
    }

    #[test]
    fn groups_stills_case_insensitively_and_skips_blank_captions() {
        let stills = vec![
            sample_still(1, "a", "Coast descent", "v1"),
            sample_still(1, "b", "   ", "v1"),
            sample_still(1, "c", "coast descent ", "v2"),
            sample_still(2, "d", "Harbour overlook", "v1"),
        ];
        let groups = group_stills_by_caption(&stills);
        assert_eq!(groups.len(), 2);
        assert_eq!(groups[0].key, "coast descent");
        assert_eq!(groups[0].label, "Coast descent");
        assert_eq!(groups[0].items.len(), 2);
        assert_eq!(groups[1].key, "harbour overlook");
        assert_eq!(groups[1].items.len(), 1);
    }

    #[test]
    fn drops_stills_whose_file_is_missing() {
        let a = sample_still(1, "a", "Coast", "v1");
        let b = sample_still(1, "b", "Coast", "v2");
        let gone = attachment_path(1, "a", 0);
        let kept = drop_missing_stills(vec![a, b.clone()], |p| p == gone);
        assert_eq!(kept, vec![b]);
    }

    #[test]
    fn version_label_falls_back_to_v_index() {
        let s1 = sample_still(1, "a", "cam", "v12").still;
        assert_eq!(version_label(&s1, 0), "v12");
        let s2 = sample_still(1, "a", "cam", "  ").still;
        assert_eq!(version_label(&s2, 2), "v3");
    }

    #[test]
    fn format_short_date_handles_rfc3339_and_invalid() {
        assert_eq!(format_short_date("2026-12-15T20:10:00Z"), "Dec 15, 2026");
        assert_eq!(format_short_date("2026-01-05"), "Jan 5, 2026");
        assert_eq!(format_short_date("not-a-date"), "");
    }

    #[test]
    fn camera_pairs_put_first_still_before_latest() {
        let stills = vec![
            sample_still(1, "a", "Coast descent", "v1"),
            sample_still(1, "b", "coast descent", "v2"),
            sample_still(1, "c", "Coast descent", "v4"),
            sample_still(2, "d", "Harbour overlook", ""),
        ];
        let pairs = camera_pairs(&group_stills_by_caption(&stills));
        assert_eq!(pairs.len(), 2, "one pair per camera");

        assert_eq!(pairs[0].label, "Coast descent");
        assert_eq!(pairs[0].versions, 3);
        let before = pairs[0].before.as_ref().expect("coast has a before");
        assert_eq!((before.slug.as_str(), before.version.as_str()), ("a", "v1"));
        assert_eq!(
            (
                pairs[0].after.slug.as_str(),
                pairs[0].after.version.as_str()
            ),
            ("c", "v4")
        );

        assert_eq!(pairs[1].versions, 1);
        assert!(pairs[1].before.is_none(), "a lone still has no before");
        assert_eq!(pairs[1].after.slug, "d");
        assert_eq!(pairs[1].after.version, "v1");
    }

    #[test]
    fn sidebar_selects_all_cameras_unless_a_camera_is_open() {
        let stills = vec![
            sample_still(1, "a", "Coast descent", "v1"),
            sample_still(1, "b", "coast descent", "v2"),
            sample_still(2, "d", "Harbour overlook", ""),
        ];
        let groups = group_stills_by_caption(&stills);

        let all = sidebar_entries(&groups, None);
        assert!(all.all_selected);
        assert_eq!(all.cameras.len(), 2);
        assert!(all.cameras.iter().all(|c| !c.selected));
        assert_eq!(all.cameras[0].label, "Coast descent");
        assert_eq!(all.cameras[0].versions, 2);
        assert_eq!(all.cameras[0].latest.slug, "b", "thumbnail is the latest");
        assert_eq!(all.cameras[1].latest.version, "v1");

        let one = sidebar_entries(&groups, Some("harbour overlook"));
        assert!(!one.all_selected);
        assert_eq!(
            one.cameras.iter().map(|c| c.selected).collect::<Vec<_>>(),
            [false, true]
        );

        let gone = sidebar_entries(&groups, Some("missing"));
        assert!(gone.all_selected, "an unknown camera falls back to All");
    }

    #[test]
    fn arrows_move_b_and_shift_arrows_move_a_while_comparing() {
        assert_eq!(
            arrow_step(false, false, false),
            Some((CompareTarget::B, -1))
        );
        assert_eq!(arrow_step(true, false, true), Some((CompareTarget::B, 1)));
        assert_eq!(arrow_step(true, true, true), Some((CompareTarget::A, 1)));
        assert_eq!(arrow_step(true, true, false), None);
    }

    #[test]
    fn pair_cache_keeps_the_most_recent_pairs() {
        let mut cache = PairCache::default();
        assert!(cache.get(&("a".into(), "b".into())).is_none());
        assert!(cache.in_flight.insert(("a".into(), "b".into())));
        assert!(!cache.in_flight.insert(("a".into(), "b".into())));
    }

    /// See REGRESSIONS.md: "Progress stills must not crop to fill their box".
    #[test]
    fn progress_stills_letterbox_instead_of_cropping() {
        assert_eq!(STILL_FIT, gtk4::ContentFit::Contain);
        let src = include_str!("progress.rs");
        let cover = ["ContentFit", "::Cover"].concat();
        assert!(
            !src.contains(&cover),
            "Progress stills must use STILL_FIT; Cover crops before and after differently"
        );
        let builder_fit = [".content_fit(", "gtk4::"].concat();
        assert!(
            !src.contains(&builder_fit),
            "set every Progress still's fit through STILL_FIT"
        );
    }
}
