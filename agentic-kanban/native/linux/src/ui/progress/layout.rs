use gtk4::prelude::*;
use gtk4::{gdk, glib};
use std::cell::RefCell;
use std::rc::Rc;

use super::STILL_FIT;

/// A 16:9 box that letterboxes a still inside it.
pub(crate) struct StillBox {
    pub(super) root: gtk4::AspectFrame,
    pub(super) overlay: gtk4::Overlay,
    pub(super) picture: gtk4::Picture,
    /// Sets the box's size: resize it to resize the still in place.
    pub(super) sizer: gtk4::Box,
}

/// Builds a 16:9 still box whose size comes from `width`×`height` alone. The
/// picture is an overlay child, which `Overlay` leaves out of its measurement:
/// as the main child, a `Picture`'s natural size follows its image, so two
/// stills of different shapes would get boxes of different sizes.
pub(crate) fn still_box(width: i32, height: i32) -> StillBox {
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
        sizer,
    }
}

/// Thumbnail zoom, like a file browser's: a handful of steps from compact
/// to large, for the All cameras grid, sidebar and filmstrip.
pub(crate) const THUMB_ZOOM_STEPS: u8 = 5;
pub(crate) const DEFAULT_THUMB_ZOOM: u8 = 1;
const SIDEBAR_THUMB_WIDTHS: [i32; THUMB_ZOOM_STEPS as usize] = [48, 64, 96, 140, 196];
const FILM_THUMB_WIDTHS: [i32; THUMB_ZOOM_STEPS as usize] = [128, 176, 224, 288, 352];
const GRID_STILL_WIDTHS: [i32; THUMB_ZOOM_STEPS as usize] = [112, 168, 228, 284, 344];
/// From this step the sidebar puts each thumbnail above its text.
const SIDEBAR_STACK_ZOOM: u8 = 3;

/// Keeps a zoom step, stored or stepped past either end, on the slider.
pub(crate) fn clamp_thumb_zoom(step: i32) -> u8 {
    step.clamp(0, i32::from(THUMB_ZOOM_STEPS) - 1) as u8
}

fn sixteen_nine(width: i32) -> (i32, i32) {
    (width, width * 9 / 16)
}

/// Size of a camera sidebar thumbnail at `zoom`.
pub(crate) fn sidebar_thumb_size(zoom: u8) -> (i32, i32) {
    sixteen_nine(SIDEBAR_THUMB_WIDTHS[usize::from(clamp_thumb_zoom(i32::from(zoom)))])
}

/// Size of a filmstrip frame at `zoom`.
pub(crate) fn film_thumb_size(zoom: u8) -> (i32, i32) {
    sixteen_nine(FILM_THUMB_WIDTHS[usize::from(clamp_thumb_zoom(i32::from(zoom)))])
}

/// Size of one still in an All cameras tile at `zoom`.
pub(crate) fn grid_still_size(zoom: u8) -> (i32, i32) {
    sixteen_nine(GRID_STILL_WIDTHS[usize::from(clamp_thumb_zoom(i32::from(zoom)))])
}

fn sidebar_stacked(zoom: u8) -> bool {
    zoom >= SIDEBAR_STACK_ZOOM
}

/// Once `adj`'s length next changes, scrolls it to `ratio` of the new
/// length, so the same rows stay in view as they grow or shrink. Gives up
/// after half a second if the length never changes.
pub(super) fn keep_scroll_ratio(adj: &gtk4::Adjustment, ratio: f64) {
    let old_upper = adj.upper();
    let handler: Rc<RefCell<Option<glib::SignalHandlerId>>> = Rc::default();
    let slot = handler.clone();
    let id = adj.connect_changed(move |a| {
        if (a.upper() - old_upper).abs() < 0.5 {
            return;
        }
        // The viewport is mid-layout here and would put its old value
        // back: scroll once it's done.
        let adj = a.clone();
        glib::idle_add_local_once(move || {
            adj.set_value(ratio * (adj.upper() - adj.page_size()).max(0.0));
        });
        if let Some(id) = slot.borrow_mut().take() {
            a.disconnect(id);
        }
    });
    *handler.borrow_mut() = Some(id);
    let adj = adj.clone();
    glib::timeout_add_local_once(std::time::Duration::from_millis(500), move || {
        if let Some(id) = handler.borrow_mut().take() {
            adj.disconnect(id);
        }
    });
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

/// Which way a sidebar row lays out its tile and text: beside each other,
/// or the tile above once thumbnails are large.
pub(super) fn sidebar_row_orientation(zoom: u8) -> gtk4::Orientation {
    if sidebar_stacked(zoom) {
        gtk4::Orientation::Vertical
    } else {
        gtk4::Orientation::Horizontal
    }
}
