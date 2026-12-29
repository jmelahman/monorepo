use gtk4::prelude::*;
use gtk4::subclass::prelude::*;
use gtk4::{gdk, glib, graphene, gsk};
use std::cell::{Cell, RefCell};

use super::STILL_FIT;

/// A 16:9 box that letterboxes a still inside it.
pub(crate) struct StillBox {
    pub(super) root: gtk4::AspectFrame,
    pub(super) overlay: gtk4::Overlay,
    pub(super) picture: gtk4::Picture,
}

/// Builds a 16:9 still box whose size comes from `width`×`height` alone. The
/// picture is an overlay child, which `Overlay` leaves out of its measurement:
/// as the main child, a `Picture`'s natural size follows its image, so two
/// stills of different shapes would get boxes of different sizes.
pub(crate) fn still_box(width: i32, height: i32) -> StillBox {
    let (overlay, picture) = still_contents(width, height);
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

fn still_contents(width: i32, height: i32) -> (gtk4::Overlay, gtk4::Picture) {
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
    (overlay, picture)
}

/// Preview scale is a column count: each step adds or removes one column,
/// from five at the smallest scale to one at the largest. Each card takes
/// (row width - gaps) / columns, so the cards fill a row. A minimum width
/// keeps cards usable in a very narrow window, which then fits fewer columns
/// than the step asks for.
pub(crate) const THUMB_ZOOM_STEPS: u8 = 5;
pub(crate) const DEFAULT_THUMB_ZOOM: u8 = 1;
pub(super) const SIDEBAR_THUMB_SIZE: (i32, i32) = (64, 36);
pub(super) const FILM_THUMB_SIZE: (i32, i32) = (176, 99);
pub(crate) const GRID_COLUMNS: [i32; 5] = [5, 4, 3, 2, 1];
pub(crate) const GRID_CARD_MIN_WIDTH: i32 = 120;
pub(crate) const GRID_GAP: i32 = 16;
const DEFAULT_RATIO: f64 = 16.0 / 9.0;

pub(crate) fn clamp_thumb_zoom(step: i32) -> u8 {
    step.clamp(0, i32::from(THUMB_ZOOM_STEPS) - 1) as u8
}

pub(crate) fn grid_card_columns(zoom: u8) -> i32 {
    GRID_COLUMNS[usize::from(clamp_thumb_zoom(i32::from(zoom))).min(GRID_COLUMNS.len() - 1)]
}

pub(crate) fn grid_card_width(available: i32, zoom: u8) -> i32 {
    let available = available.max(0);
    if available == 0 {
        return 0;
    }
    let cols = i64::from(grid_card_columns(zoom));
    let gaps = i64::from(GRID_GAP) * (cols - 1);
    let natural = ((i64::from(available) - gaps).max(0) / cols) as i32;
    natural.max(GRID_CARD_MIN_WIDTH).min(available)
}

pub(crate) fn grid_columns(zoom: u8, available: i32) -> usize {
    let available = available.max(0);
    let card = grid_card_width(available, zoom);
    if card <= 0 {
        return 1;
    }
    (((available + GRID_GAP) / (card + GRID_GAP)).max(1)) as usize
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum ThumbVisibility {
    /// Inside the viewport or prefetch margin: load from cache or fetch queue.
    Load,
    /// Inside the retention margin: keep if already loaded, do not eagerly fetch.
    Keep,
    /// Beyond the retention margin: release texture and cancel queued fetch.
    Unload,
}

/// Classifies a thumbnail span `[start, start + size]` in viewport coordinates
/// against `[0, viewport_size]`. Unsized viewports return `Unload` so nothing is
/// fetched before GTK completes layout.
pub(crate) fn classify_thumb_visibility(
    start: f64,
    size: f64,
    viewport_size: f64,
) -> ThumbVisibility {
    if !viewport_size.is_finite() || viewport_size <= 0.0 || !start.is_finite() || !size.is_finite()
    {
        return ThumbVisibility::Unload;
    }
    let end = start + size.max(0.0);
    let prefetch = (viewport_size * 0.25).clamp(120.0, 320.0);
    let keep = (viewport_size * 0.75).clamp(400.0, 960.0);
    if end >= -prefetch && start <= viewport_size + prefetch {
        ThumbVisibility::Load
    } else if end >= -keep && start <= viewport_size + keep {
        ThumbVisibility::Keep
    } else {
        ThumbVisibility::Unload
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub(crate) struct GridSlot {
    pub x: i32,
    pub y: i32,
    pub width: i32,
    pub height: i32,
}

/// Places cards top-aligned in equal-width columns for the scale. Cards keep
/// that width even when a row has fewer cards than columns, and each card's
/// height is its own measured height rather than its row's.
pub(crate) fn flow_layout(available: i32, zoom: u8, heights: &[i32]) -> (Vec<GridSlot>, i32) {
    if heights.is_empty() {
        return (Vec::new(), 0);
    }
    let available = available.max(0);
    let card = grid_card_width(available, zoom);
    let cols = grid_columns(zoom, available).max(1);
    let mut slots = Vec::with_capacity(heights.len());
    let mut y = 0i32;
    for row in heights.chunks(cols) {
        let row_h = row.iter().copied().max().unwrap_or(0).max(0);
        for (col, height) in row.iter().enumerate() {
            slots.push(GridSlot {
                x: col as i32 * (card + GRID_GAP),
                y,
                width: card,
                height: (*height).max(0),
            });
        }
        y += row_h + GRID_GAP;
    }
    (slots, (y - GRID_GAP).max(0))
}

/// Fits a still of `ratio` (width / height) inside an available box, capping
/// width by both the box width and the height's room (which keeps the detail
/// image from forcing the page to scroll), and lets the height follow.
pub(crate) fn fit_size(available_w: i32, available_h: i32, ratio: f64) -> (i32, i32) {
    let aw = available_w.max(0);
    let ah = available_h.max(0);
    let r = if ratio.is_finite() && ratio > 0.0 {
        ratio
    } else {
        DEFAULT_RATIO
    };
    if aw == 0 || ah == 0 {
        return (0, 0);
    }
    let width = ((f64::from(ah) * r).floor() as i32).min(aw);
    let height = ((f64::from(width) / r).ceil() as i32).min(ah).max(0);
    (width, height)
}

mod imp {
    use super::*;

    #[derive(Default)]
    pub struct PreviewFrameInner {
        pub(super) ratio: Cell<f64>,
        /// Detail single mode: fit inside the allocated width *and* height
        /// instead of deriving width from the zoom step.
        pub(super) fit: Cell<bool>,
    }

    #[glib::object_subclass]
    impl ObjectSubclass for PreviewFrameInner {
        const NAME: &'static str = "KanbanProgressPreviewFrame";
        type Type = PreviewFrame;
        type ParentType = gtk4::Widget;
    }

    impl ObjectImpl for PreviewFrameInner {
        fn dispose(&self) {
            if let Some(child) = self.obj().first_child() {
                child.unparent();
            }
        }
    }

    impl WidgetImpl for PreviewFrameInner {
        fn request_mode(&self) -> gtk4::SizeRequestMode {
            gtk4::SizeRequestMode::HeightForWidth
        }

        fn measure(&self, orientation: gtk4::Orientation, width: i32) -> (i32, i32, i32, i32) {
            let size = match orientation {
                gtk4::Orientation::Vertical if !self.fit.get() => self.preview_size(width).1,
                _ => 0,
            };
            (0, size, -1, -1)
        }

        fn size_allocate(&self, width: i32, height: i32, _: i32) {
            if let Some(child) = self.obj().first_child() {
                let (w, h) = if self.fit.get() {
                    fit_size(width, height, self.ratio.get())
                } else {
                    self.preview_size(width)
                };
                child.measure(gtk4::Orientation::Horizontal, -1);
                child.measure(gtk4::Orientation::Vertical, w);
                child.allocate(w, h.max(0), -1, None);
            }
        }
    }

    impl PreviewFrameInner {
        fn preview_size(&self, available: i32) -> (i32, i32) {
            let width = available.max(0);
            let height = (f64::from(width) / self.ratio.get()).ceil() as i32;
            (width, height)
        }
    }
}

glib::wrapper! {
    /// A card-width preview slot whose height follows the loaded still's
    /// aspect ratio, or (in detail fit mode) whose width fits the allocated
    /// height and ratio. Height-for-width lets the overview cards size to
    /// their content and lets tall stacks scroll vertically rather than
    /// forcing the viewport wider via image minimum-size requests.
    pub struct PreviewFrame(ObjectSubclass<imp::PreviewFrameInner>)
        @extends gtk4::Widget,
        @implements gtk4::Accessible, gtk4::Buildable, gtk4::ConstraintTarget;
}

impl PreviewFrame {
    pub(super) fn new(_zoom: u8) -> (Self, gtk4::Overlay, gtk4::Picture) {
        let frame: Self = glib::Object::new();
        frame.imp().ratio.set(DEFAULT_RATIO);
        frame.set_hexpand(true);
        let (overlay, picture) = still_contents(0, 0);
        overlay.remove_css_class("still-frame");
        overlay.add_css_class("still-thumb-frame");
        overlay.set_parent(&frame);
        (frame, overlay, picture)
    }

    pub(crate) fn set_fit(&self, fit: bool) {
        if self.imp().fit.replace(fit) != fit {
            self.queue_resize();
        }
    }

    pub(crate) fn set_ratio(&self, ratio: f64) {
        let ratio = if ratio.is_finite() && ratio > 0.0 {
            ratio
        } else {
            DEFAULT_RATIO
        };
        let previous = self.imp().ratio.replace(ratio);
        if (previous - ratio).abs() > f64::EPSILON {
            self.queue_resize();
        }
    }

    /// Keeps the box's aspect ratio in step with the still loaded into
    /// `picture`, so the card grows to the image instead of letterboxing it.
    pub(crate) fn follow_picture_ratio(&self, picture: &gtk4::Picture) {
        self.sync_ratio(picture);
        let weak = self.downgrade();
        picture.connect_paintable_notify(move |pic| {
            if let Some(frame) = weak.upgrade() {
                frame.sync_ratio(pic);
            }
        });
    }

    fn sync_ratio(&self, picture: &gtk4::Picture) {
        if let Some(tex) = picture.paintable().and_downcast::<gdk::Texture>() {
            if tex.width() > 0 && tex.height() > 0 {
                self.set_ratio(f64::from(tex.width()) / f64::from(tex.height()));
            }
        }
    }
}

/// Where a directional key moves focus among overview cards laid out in
/// `cols` columns. `None` means the key is not a card navigation key or the
/// target is past an edge.
pub(crate) fn grid_focus_target(
    idx: usize,
    count: usize,
    cols: usize,
    key: gdk::Key,
) -> Option<usize> {
    if count == 0 {
        return None;
    }
    let cols = cols.max(1);
    let target = match key {
        gdk::Key::Left => idx.checked_sub(1),
        gdk::Key::Right => (idx + 1 < count).then_some(idx + 1),
        gdk::Key::Up => idx.checked_sub(cols),
        gdk::Key::Down => {
            let down = idx + cols;
            (down < count).then_some(down)
        }
        gdk::Key::Home => Some(0),
        gdk::Key::End => Some(count - 1),
        _ => None,
    };
    target.filter(|&t| t < count)
}

pub(super) struct ProgressGridCard {
    root: gtk4::Widget,
    focus: gtk4::Button,
}

mod grid_imp {
    use super::*;

    #[derive(Default)]
    pub struct ProgressGridInner {
        pub(super) cards: RefCell<Vec<ProgressGridCard>>,
        pub(super) zoom: Cell<u8>,
    }

    #[glib::object_subclass]
    impl ObjectSubclass for ProgressGridInner {
        const NAME: &'static str = "KanbanProgressGrid";
        type Type = ProgressGrid;
        type ParentType = gtk4::Widget;
    }

    impl ObjectImpl for ProgressGridInner {
        fn dispose(&self) {
            for card in self.cards.borrow_mut().drain(..) {
                card.root.unparent();
            }
        }
    }

    impl WidgetImpl for ProgressGridInner {
        fn request_mode(&self) -> gtk4::SizeRequestMode {
            gtk4::SizeRequestMode::HeightForWidth
        }

        fn measure(&self, orientation: gtk4::Orientation, for_size: i32) -> (i32, i32, i32, i32) {
            if orientation != gtk4::Orientation::Vertical {
                return (0, 0, -1, -1);
            }
            let available = for_size.max(0);
            let zoom = self.zoom.get();
            let card_width = grid_card_width(available, zoom);
            let cards = self.cards.borrow();
            let heights: Vec<i32> = cards
                .iter()
                .map(|card| measure_card(&card.root, card_width))
                .collect();
            let (_, total) = flow_layout(available, zoom, &heights);
            (0, total, -1, -1)
        }

        fn size_allocate(&self, width: i32, _height: i32, _: i32) {
            let available = width.max(0);
            let zoom = self.zoom.get();
            let card_width = grid_card_width(available, zoom);
            let cards = self.cards.borrow();
            let heights: Vec<i32> = cards
                .iter()
                .map(|card| measure_card(&card.root, card_width))
                .collect();
            let (slots, _) = flow_layout(available, zoom, &heights);
            for (card, slot) in cards.iter().zip(slots) {
                let transform = gsk::Transform::new()
                    .translate(&graphene::Point::new(slot.x as f32, slot.y as f32));
                card.root
                    .allocate(slot.width, slot.height, -1, Some(transform));
            }
        }
    }

    fn measure_card(card: &gtk4::Widget, width: i32) -> i32 {
        let (min_height, natural_height, _, _) = card.measure(gtk4::Orientation::Vertical, width);
        natural_height.max(min_height).max(0)
    }
}

glib::wrapper! {
    /// The overview grid lays cards out from its allocated width during each
    /// size allocation, so resizing reflows without a notify callback, and
    /// each card keeps its own width and height instead of stretching to
    /// fill its row.
    pub struct ProgressGrid(ObjectSubclass<grid_imp::ProgressGridInner>)
        @extends gtk4::Widget,
        @implements gtk4::Accessible, gtk4::Buildable, gtk4::ConstraintTarget;
}

impl ProgressGrid {
    pub(crate) fn new() -> Self {
        let grid: Self = glib::Object::new();
        grid.set_hexpand(true);
        grid.set_valign(gtk4::Align::Start);
        let keys = gtk4::EventControllerKey::new();
        let weak = grid.downgrade();
        keys.connect_key_pressed(move |_, key, _, state| {
            let Some(grid) = weak.upgrade() else {
                return glib::Propagation::Proceed;
            };
            grid.handle_key(key, state)
        });
        grid.add_controller(keys);
        grid
    }

    pub(crate) fn set_zoom(&self, zoom: u8) {
        let zoom = clamp_thumb_zoom(i32::from(zoom));
        if self.imp().zoom.replace(zoom) != zoom {
            self.queue_resize();
        }
    }

    pub(super) fn set_cards(&self, cards: Vec<(gtk4::Widget, gtk4::Button)>) {
        self.clear_cards();
        let mut stored = Vec::with_capacity(cards.len());
        for (root, focus) in cards {
            root.set_parent(self);
            stored.push(ProgressGridCard { root, focus });
        }
        *self.imp().cards.borrow_mut() = stored;
        self.queue_resize();
    }

    fn clear_cards(&self) {
        for card in self.imp().cards.borrow_mut().drain(..) {
            card.root.unparent();
        }
        self.queue_resize();
    }

    /// Focuses a card's header button, the keyboard path that opens it.
    pub(crate) fn focus_card(&self, idx: usize) -> bool {
        let cards = self.imp().cards.borrow();
        if let Some(card) = cards.get(idx) {
            card.focus.grab_focus();
            true
        } else {
            false
        }
    }

    fn handle_key(&self, key: gdk::Key, state: gdk::ModifierType) -> glib::Propagation {
        let blocked = gdk::ModifierType::CONTROL_MASK
            | gdk::ModifierType::ALT_MASK
            | gdk::ModifierType::SUPER_MASK
            | gdk::ModifierType::META_MASK;
        if state.intersects(blocked) {
            return glib::Propagation::Proceed;
        }
        if !matches!(
            key,
            gdk::Key::Left
                | gdk::Key::Right
                | gdk::Key::Up
                | gdk::Key::Down
                | gdk::Key::Home
                | gdk::Key::End
        ) {
            return glib::Propagation::Proceed;
        }
        let cards = self.imp().cards.borrow();
        let Some(idx) = self.focused_card_index(&cards) else {
            return glib::Propagation::Proceed;
        };
        let cols = grid_columns(self.imp().zoom.get(), self.width());
        let Some(target) = grid_focus_target(idx, cards.len(), cols, key) else {
            return glib::Propagation::Stop;
        };
        if target != idx {
            cards[target].focus.grab_focus();
        }
        glib::Propagation::Stop
    }

    fn focused_card_index(&self, cards: &[ProgressGridCard]) -> Option<usize> {
        let window = self.root()?.downcast::<gtk4::Window>().ok()?;
        let mut current = gtk4::prelude::GtkWindowExt::focus(&window)?;
        loop {
            if let Some(idx) = cards.iter().position(|card| card.root == current) {
                return Some(idx);
            }
            current = current.parent()?;
        }
    }
}

/// Holds existing preview widgets while their layout reflows in place.
pub(super) struct PreviewPair {
    pub(super) row: gtk4::Box,
    pub(super) frames: Vec<PreviewFrame>,
}

impl PreviewPair {
    pub(super) fn set_zoom(&self, zoom: u8) {
        let columns = zoom == 0 && self.frames.len() == 2;
        self.row.set_orientation(if columns {
            gtk4::Orientation::Horizontal
        } else {
            gtk4::Orientation::Vertical
        });
        self.row.set_homogeneous(columns);
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub(crate) enum ZoomKey {
    By(i32),
    Reset,
}

/// Plus (or =) zooms in, minus out, and Ctrl+0 resets. Ctrl and Shift
/// are also allowed with plus/minus, but not Alt or Super.
pub(crate) fn zoom_key_step(key: gdk::Key, state: gdk::ModifierType) -> Option<ZoomKey> {
    let blocked =
        gdk::ModifierType::ALT_MASK | gdk::ModifierType::SUPER_MASK | gdk::ModifierType::META_MASK;
    if state.intersects(blocked) {
        return None;
    }
    match key {
        gdk::Key::plus | gdk::Key::equal | gdk::Key::KP_Add => Some(ZoomKey::By(1)),
        gdk::Key::minus | gdk::Key::underscore | gdk::Key::KP_Subtract => Some(ZoomKey::By(-1)),
        gdk::Key::_0 | gdk::Key::KP_0 if state.contains(gdk::ModifierType::CONTROL_MASK) => {
            Some(ZoomKey::Reset)
        }
        _ => None,
    }
}
