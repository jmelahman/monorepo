use gtk4::prelude::*;
use gtk4::subclass::prelude::*;
use gtk4::{gdk, glib};
use std::cell::Cell;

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

/// Preview zoom is a percentage of the available column, independent of
/// the image's intrinsic width and of the sidebar and filmstrip.
pub(crate) const THUMB_ZOOM_STEPS: u8 = 5;
pub(crate) const DEFAULT_THUMB_ZOOM: u8 = 1;
pub(super) const SIDEBAR_THUMB_SIZE: (i32, i32) = (64, 36);
pub(super) const FILM_THUMB_SIZE: (i32, i32) = (176, 99);
const VIDEO_RATIO: f64 = 16.0 / 9.0;

pub(crate) fn clamp_thumb_zoom(step: i32) -> u8 {
    step.clamp(0, i32::from(THUMB_ZOOM_STEPS) - 1) as u8
}

// See REGRESSIONS.md: "Progress scale changes only the preview images".
pub(crate) fn preview_width(available: i32, zoom: u8, half_slot: bool) -> i32 {
    let percent = 40 + 15 * i64::from(clamp_thumb_zoom(i32::from(zoom)));
    // Two-column pairs measure in half-width slots. Keep the frames near
    // 40% of the full preview area, rather than 40% of each slot.
    let percent = if half_slot {
        (percent * 2).min(100)
    } else {
        percent
    };
    (i64::from(available.max(0)) * percent / 100) as i32
}

mod imp {
    use super::*;

    #[derive(Default)]
    pub struct PreviewFrameInner {
        pub(super) zoom: Cell<u8>,
        pub(super) ratio: Cell<f64>,
        pub(super) half_slot: Cell<bool>,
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
                gtk4::Orientation::Vertical => self.preview_size(width).1,
                _ => 0,
            };
            (0, size, -1, -1)
        }

        fn size_allocate(&self, width: i32, height: i32, _: i32) {
            if let Some(child) = self.obj().first_child() {
                let (w, h) = self.preview_size(width);
                child.measure(gtk4::Orientation::Horizontal, -1);
                child.measure(gtk4::Orientation::Vertical, w);
                child.allocate(w, h.min(height), -1, None);
            }
        }
    }

    impl PreviewFrameInner {
        fn preview_size(&self, available: i32) -> (i32, i32) {
            let width = preview_width(available, self.zoom.get(), self.half_slot.get());
            let height = (f64::from(width) / self.ratio.get()).ceil() as i32;
            (width, height)
        }
    }
}

glib::wrapper! {
    /// A full-width layout slot with a left-aligned, proportionally sized still.
    /// Height-for-width lets tall stacks scroll vertically rather than forcing
    /// the viewport (and sidebar) wider via image minimum-size requests.
    pub struct PreviewFrame(ObjectSubclass<imp::PreviewFrameInner>)
        @extends gtk4::Widget,
        @implements gtk4::Accessible, gtk4::Buildable, gtk4::ConstraintTarget;
}

impl PreviewFrame {
    pub(super) fn new(zoom: u8) -> (Self, gtk4::Overlay, gtk4::Picture) {
        let frame: Self = glib::Object::new();
        frame.imp().zoom.set(zoom);
        frame.imp().ratio.set(VIDEO_RATIO);
        frame.set_hexpand(true);
        let (overlay, picture) = still_contents(0, 0);
        overlay.remove_css_class("still-frame");
        overlay.add_css_class("still-thumb-frame");
        overlay.set_parent(&frame);
        (frame, overlay, picture)
    }

    pub(crate) fn set_zoom(&self, zoom: u8) {
        self.set_slot_zoom(zoom, false);
    }

    fn set_slot_zoom(&self, zoom: u8, half_slot: bool) {
        let previous_zoom = self.imp().zoom.replace(zoom);
        let previous_slot = self.imp().half_slot.replace(half_slot);
        if previous_zoom != zoom || previous_slot != half_slot {
            self.queue_resize();
        }
    }

    pub(crate) fn set_ratio(&self, ratio: f64) {
        if self.imp().ratio.replace(ratio) != ratio {
            self.queue_resize();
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
        for frame in &self.frames {
            frame.set_slot_zoom(zoom, columns);
        }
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
