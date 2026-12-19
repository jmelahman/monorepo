use crate::api::{attachment_path, ProgressStill};
use crate::protocol::project_boards_for;
use crate::ui::research::RESEARCH_SIDEBAR_WIDTH;
use crate::ui::{ImageCacheEntry, ProgressThumbKey, StudioWindow, TopView, IMAGE_MISSING};
use gtk4::prelude::*;
use std::collections::HashMap;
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
    pub thumbs_box: gtk4::FlowBox,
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

    stage_row.append(&stage.root);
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

    // Thumbnail timeline strip
    let thumbs_box = gtk4::FlowBox::builder()
        .selection_mode(gtk4::SelectionMode::None)
        .homogeneous(true)
        .min_children_per_line(5)
        .max_children_per_line(5)
        .column_spacing(10)
        .row_spacing(10)
        .halign(gtk4::Align::Start)
        .valign(gtk4::Align::Start)
        .build();

    content.append(&header_row);
    content.append(&stage_row);
    content.append(&scrubber_row);
    content.append(&thumbs_box);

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
        thumbs_box,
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

        let chosen = &items[version_idx];
        let v_name = version_label(&chosen.still, version_idx);

        self.progress.title_label.set_text(&active_group.label);
        self.progress.stage_badge.set_text(&v_name);
        self.progress.meta_version_label.set_text(&v_name);
        self.progress.meta_title_label.set_text(&chosen.still.title);

        let formatted_date = format_short_date(&chosen.still.added);
        self.progress.meta_date_label.set_text(&formatted_date);
        self.progress
            .meta_date_label
            .set_visible(!formatted_date.is_empty());

        self.progress.meta_slug_label.set_text(&chosen.still.slug);
        self.progress
            .meta_slug_label
            .set_visible(!chosen.still.slug.is_empty());

        self.progress.prev_btn.set_sensitive(version_idx > 0);
        self.progress
            .next_btn
            .set_sensitive(version_idx + 1 < items.len());
        self.progress.prev_btn.set_visible(items.len() > 1);
        self.progress.next_btn.set_visible(items.len() > 1);

        // Load main stage image
        let stage_path = attachment_path(chosen.board_id, &chosen.still.slug, chosen.still.index);
        self.load_image_into_picture(
            &stage_path,
            &self.progress.stage_picture,
            Some(&self.progress.stage_empty_label),
        );

        // Sync scrubber (avoid redundant adjustment/value churn)
        *self.updating_progress_scrubber.borrow_mut() = true;
        if items.len() > 1 {
            self.progress.scrubber_row.set_visible(true);
            let upper = (items.len() - 1) as f64;
            let adj = self.progress.scrubber.adjustment();
            if (adj.upper() - upper).abs() > f64::EPSILON || adj.lower().abs() > f64::EPSILON {
                self.progress.scrubber.set_range(0.0, upper);
            }
            let target_val = version_idx as f64;
            if (self.progress.scrubber.value() - target_val).abs() > f64::EPSILON {
                self.progress.scrubber.set_value(target_val);
            }
            self.progress.scrubber_count_label.set_text(&format!(
                "{} / {}",
                version_idx + 1,
                items.len()
            ));
        } else {
            self.progress.scrubber_row.set_visible(false);
        }
        *self.updating_progress_scrubber.borrow_mut() = false;

        // Rebuild thumbnail strip only when items or active selection changed
        let thumb_keys: Vec<ProgressThumbKey> = items
            .iter()
            .enumerate()
            .map(|(idx, item)| thumb_key(item, idx, idx == version_idx))
            .collect();

        if self.last_rendered_progress_thumbs.borrow().as_ref() == Some(&thumb_keys) {
            return;
        }
        *self.last_rendered_progress_thumbs.borrow_mut() = Some(thumb_keys.clone());
        while let Some(child) = self.progress.thumbs_box.first_child() {
            self.progress.thumbs_box.remove(&child);
        }

        for (idx, item) in thumb_keys.iter().enumerate() {
            let card_box = gtk4::Box::builder()
                .orientation(gtk4::Orientation::Vertical)
                .spacing(0)
                .build();

            let thumb = still_box(192, 108);
            thumb.overlay.remove_css_class("still-frame");
            thumb.overlay.add_css_class("still-thumb-frame");

            let lbl = gtk4::Label::builder()
                .label(&item.version)
                .css_classes(["mono", "progress-thumb-label"])
                .halign(gtk4::Align::Start)
                .xalign(0.0)
                .ellipsize(gtk4::pango::EllipsizeMode::End)
                .build();

            card_box.append(&thumb.root);
            card_box.append(&lbl);

            let btn = gtk4::Button::builder()
                .child(&card_box)
                .css_classes(if item.is_current {
                    vec!["progress-thumb", "progress-thumb-active"]
                } else {
                    vec!["progress-thumb"]
                })
                .tooltip_text(format!("{} — {}", item.version, item.title))
                .build();

            let weak = Rc::downgrade(self);
            btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.state.borrow_mut().progress_selected_version = Some(idx);
                    s.render_progress_page();
                }
            });

            let thumb_path = attachment_path(item.board_id, &item.slug, item.index);
            self.load_image_into_picture(&thumb_path, &thumb.picture, None);

            self.progress.thumbs_box.append(&btn);
        }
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
