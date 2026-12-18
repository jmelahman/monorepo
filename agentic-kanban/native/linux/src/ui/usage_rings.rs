use crate::api::{harness_rings, HarnessRing, UsageResponse, HEADER_HARNESS_IDS};
use crate::theme::Accent;
use gtk4::cairo;
use gtk4::gdk;
use gtk4::prelude::*;
use std::cell::Cell;
use std::f64::consts::PI;
use std::rc::Rc;

const RING_SIZE: i32 = 16;
const LOGO_SIZE: i32 = 13;

const CLAUDE_SVG: &[u8] = include_bytes!("../../resources/icons/claude.svg");
const AGY_SVG: &[u8] = include_bytes!("../../resources/icons/agy.svg");
const OPENCODE_SVG: &[u8] = include_bytes!("../../resources/icons/opencode.svg");
const CODEX_SVG: &[u8] = include_bytes!("../../resources/icons/codex.svg");

const TRACK_RGB: (f64, f64, f64) = (0.25, 0.25, 0.29);
const DIM_TRACK_RGB: (f64, f64, f64) = (0.16, 0.16, 0.18);
/// Matches `theme::WARNING_HEX` (#fbbf24), used above 80% usage.
const WARNING_RGB: (f64, f64, f64) = (0.98, 0.75, 0.14);

#[derive(Clone, Copy, Default)]
struct RingVisual {
    fraction: f64,
    dimmed: bool,
    warning: bool,
    accent_rgb: (f64, f64, f64),
}

struct RingItem {
    container: gtk4::Box,
    drawing: gtk4::DrawingArea,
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

    pub(super) fn update(&self, usage: Option<&UsageResponse>, accent: Accent) {
        let rings = harness_rings(usage);
        let accent_rgb = accent.rgb();
        for (item, ring) in self.items.iter().zip(rings.iter()) {
            update_ring_item(item, ring, accent_rgb);
        }
    }
}

fn logo_bytes(id: &str) -> &'static [u8] {
    match id {
        "claude" => CLAUDE_SVG,
        "agy" => AGY_SVG,
        "opencode" => OPENCODE_SVG,
        "codex" => CODEX_SVG,
        _ => &[],
    }
}

fn build_logo(id: &str) -> gtk4::Image {
    let bytes = gtk4::glib::Bytes::from_static(logo_bytes(id));
    let logo = match gdk::Texture::from_bytes(&bytes) {
        Ok(texture) => gtk4::Image::from_paintable(Some(&texture)),
        Err(_) => gtk4::Image::new(),
    };
    logo.set_pixel_size(LOGO_SIZE);
    logo.set_valign(gtk4::Align::Center);
    logo
}

fn build_ring_item(id: &str) -> RingItem {
    let container = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(2)
        .valign(gtk4::Align::Center)
        .css_classes(["usage-ring"])
        .build();

    let logo = build_logo(id);

    let drawing = gtk4::DrawingArea::builder()
        .content_width(RING_SIZE)
        .content_height(RING_SIZE)
        .valign(gtk4::Align::Center)
        .build();
    drawing.set_size_request(RING_SIZE, RING_SIZE);

    let visual = Rc::new(Cell::new(RingVisual::default()));
    let draw_visual = Rc::clone(&visual);
    drawing.set_draw_func(move |_, ctx, width, height| {
        draw_ring(ctx, width, height, draw_visual.get());
    });

    container.append(&logo);
    container.append(&drawing);

    RingItem {
        container,
        drawing,
        visual,
    }
}

fn update_ring_item(item: &RingItem, ring: &HarnessRing, accent_rgb: (f64, f64, f64)) {
    let warning = ring.fraction > 0.8 && !ring.dimmed;
    item.visual.set(RingVisual {
        fraction: ring.fraction.clamp(0.0, 1.0),
        dimmed: ring.dimmed,
        warning,
        accent_rgb,
    });
    item.container.set_tooltip_text(Some(&ring.tooltip));
    item.drawing.queue_draw();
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
    } else {
        TRACK_RGB
    };
    ctx.set_source_rgb(track.0, track.1, track.2);
    ctx.arc(cx, cy, radius, 0.0, 2.0 * PI);
    let _ = ctx.stroke();

    let fraction = visual.fraction.clamp(0.0, 1.0);
    if !visual.dimmed && fraction > 0.0 {
        let color = if visual.warning {
            WARNING_RGB
        } else {
            visual.accent_rgb
        };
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
