use crate::api::{harness_rings, HarnessRing, UsageResponse, Window, HEADER_HARNESS_IDS};
use crate::harness::{harness_css_class, harness_icon, tint_harness_icon};
use gtk4::cairo;
use gtk4::gdk;
use gtk4::prelude::*;
use std::cell::Cell;
use std::f64::consts::PI;
use std::rc::Rc;

const RING_SIZE: i32 = 16;
const LOGO_SIZE: i32 = 13;

const TRACK_RGB: (f64, f64, f64) = (0.25, 0.25, 0.29);
const DIM_TRACK_RGB: (f64, f64, f64) = (0.16, 0.16, 0.18);
/// Session/hourly window fill (#facc15): Claude/Codex 5h and OpenCode 1h.
const SESSION_RGB: (f64, f64, f64) = (250.0 / 255.0, 204.0 / 255.0, 21.0 / 255.0);
/// Weekly window fill (#f97316).
const WEEKLY_RGB: (f64, f64, f64) = (249.0 / 255.0, 115.0 / 255.0, 22.0 / 255.0);
/// Monthly window fill (#ef4444).
const MONTHLY_RGB: (f64, f64, f64) = (239.0 / 255.0, 68.0 / 255.0, 68.0 / 255.0);
/// Near-full (>80%) track tint (#5a1d1d), a dim red behind the fill.
const WARNING_TRACK_RGB: (f64, f64, f64) = (90.0 / 255.0, 29.0 / 255.0, 29.0 / 255.0);

#[derive(Clone, Copy, Default, PartialEq)]
struct RingVisual {
    fraction: f64,
    dimmed: bool,
    warning: bool,
    /// Plan window behind the fraction; `None` uses the harness fill color.
    window: Option<Window>,
    /// Harness color resolved from its shared `.harness-*` CSS class.
    fill_rgb: (f64, f64, f64),
}

struct RingItem {
    id: &'static str,
    container: gtk4::Box,
    drawing: gtk4::DrawingArea,
    logo: gtk4::Image,
    logo_rgb: Cell<Option<[u8; 3]>>,
    visual: Rc<Cell<RingVisual>>,
}

/// The harness logo + usage ring pairs shown inside the header status
/// widget. Updated in place on every poll so the rings animate/repaint without
/// rebuilding the header.
pub(super) struct UsageRingsWidget {
    root: gtk4::Box,
    items: Vec<RingItem>,
}

impl UsageRingsWidget {
    pub(super) fn new() -> Self {
        let root = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .spacing(7)
            .valign(gtk4::Align::Center)
            .css_classes(["usage-rings"])
            .build();
        let mut items = Vec::with_capacity(HEADER_HARNESS_IDS.len());
        for id in HEADER_HARNESS_IDS {
            let item = build_ring_item(id);
            root.append(&item.container);
            items.push(item);
        }
        Self { root, items }
    }

    pub(super) fn root(&self) -> &gtk4::Box {
        &self.root
    }

    pub(super) fn update(&self, usage: Option<&UsageResponse>) {
        let rings = harness_rings(usage);
        for (item, ring) in self.items.iter().zip(rings.iter()) {
            update_ring_item(item, ring);
        }
    }
}

fn build_ring_item(id: &'static str) -> RingItem {
    let container = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(2)
        .valign(gtk4::Align::Center)
        .css_classes(["usage-ring"])
        .build();
    if let Some(class) = harness_css_class(id) {
        container.add_css_class(class);
    }

    let logo = harness_icon(id, LOGO_SIZE);

    let drawing = gtk4::DrawingArea::builder()
        .content_width(RING_SIZE)
        .content_height(RING_SIZE)
        .valign(gtk4::Align::Center)
        .build();
    drawing.set_size_request(RING_SIZE, RING_SIZE);
    if let Some(class) = harness_css_class(id) {
        drawing.add_css_class(class);
    }

    let visual = Rc::new(Cell::new(RingVisual::default()));
    let draw_visual = Rc::clone(&visual);
    drawing.set_draw_func(move |_, ctx, width, height| {
        draw_ring(ctx, width, height, draw_visual.get());
    });

    container.append(&logo);
    container.append(&drawing);

    RingItem {
        id,
        container,
        drawing,
        logo,
        logo_rgb: Cell::new(None),
        visual,
    }
}

fn rgb_key(color: gdk::RGBA) -> [u8; 3] {
    let channel = |v: f32| -> u8 { (v.clamp(0.0, 1.0) * 255.0).round() as u8 };
    [
        channel(color.red()),
        channel(color.green()),
        channel(color.blue()),
    ]
}

fn sync_ring_logo(item: &RingItem) {
    let key = rgb_key(item.logo.color());
    if item.logo_rgb.get() != Some(key) {
        tint_harness_icon(&item.logo, item.id);
        item.logo_rgb.set(Some(key));
    }
}

fn update_ring_item(item: &RingItem, ring: &HarnessRing) {
    let warning = ring.fraction > 0.8 && !ring.dimmed && !ring.stale;
    let opacity = if ring.stale { 0.5 } else { 1.0 };
    if (item.container.opacity() - opacity).abs() > f64::EPSILON {
        item.container.set_opacity(opacity);
    }
    sync_ring_logo(item);
    let fill = item.drawing.color();
    let next = RingVisual {
        fraction: ring.fraction.clamp(0.0, 1.0),
        dimmed: ring.dimmed,
        warning,
        window: ring.window,
        fill_rgb: (
            f64::from(fill.red()),
            f64::from(fill.green()),
            f64::from(fill.blue()),
        ),
    };
    if item.container.tooltip_text().as_deref() != Some(ring.tooltip.as_str()) {
        item.container.set_tooltip_text(Some(&ring.tooltip));
    }
    if item.visual.get() != next {
        item.visual.set(next);
        item.drawing.queue_draw();
    }
}

fn draw_ring(ctx: &cairo::Context, width: i32, height: i32, visual: RingVisual) {
    let size = width.min(height).max(1) as f64;
    let radius = (size / 2.0 - 1.5).max(1.0);
    let cx = width as f64 / 2.0;
    let cy = height as f64 / 2.0;
    let line_width = 2.0;

    ctx.set_line_width(line_width);
    ctx.set_line_cap(cairo::LineCap::Round);

    let track = if visual.dimmed {
        DIM_TRACK_RGB
    } else if visual.warning {
        WARNING_TRACK_RGB
    } else {
        TRACK_RGB
    };
    ctx.set_source_rgb(track.0, track.1, track.2);
    ctx.arc(cx, cy, radius, 0.0, 2.0 * PI);
    let _ = ctx.stroke();

    let fraction = visual.fraction.clamp(0.0, 1.0);
    if !visual.dimmed && fraction > 0.0 {
        let color = ring_color(visual.window, visual.fill_rgb);
        ctx.set_source_rgb(color.0, color.1, color.2);
        let start = -PI / 2.0;
        let end = start + 2.0 * PI * fraction;
        if fraction >= 1.0 {
            ctx.arc(cx, cy, radius, 0.0, 2.0 * PI);
        } else {
            ctx.arc(cx, cy, radius, start, end);
        }
        let _ = ctx.stroke();
    }
}

fn ring_color(window: Option<Window>, harness_rgb: (f64, f64, f64)) -> (f64, f64, f64) {
    match window {
        Some(Window::Session) => SESSION_RGB,
        Some(Window::Weekly) => WEEKLY_RGB,
        Some(Window::Monthly) => MONTHLY_RGB,
        None => harness_rgb,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn window_selects_plan_color_and_slots_keep_harness_color() {
        let harness = (0.5, 0.25, 0.75);
        assert_eq!(ring_color(Some(Window::Session), harness), SESSION_RGB);
        assert_eq!(ring_color(Some(Window::Weekly), harness), WEEKLY_RGB);
        assert_eq!(ring_color(Some(Window::Monthly), harness), MONTHLY_RGB);
        assert_eq!(ring_color(None, harness), harness);
    }
}
