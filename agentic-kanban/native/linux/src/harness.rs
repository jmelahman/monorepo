//! Shared harness identity: one mapping from harness id to its color class and
//! icon, used by the header usage rings and ticket assignee tags. The colors
//! themselves live once in `studio.css` as `.harness-*` classes.

use gtk4::gdk;
use gtk4::glib;
use gtk4::prelude::*;

const CLAUDE_SVG: &str = include_str!("../resources/icons/claude.svg");
const AGY_SVG: &str = include_str!("../resources/icons/agy.svg");
const OPENCODE_SVG: &str = include_str!("../resources/icons/opencode.svg");
const CODEX_SVG: &str = include_str!("../resources/icons/codex.svg");

/// Every icon is authored with this neutral stroke/fill; tinting replaces it
/// with the harness's resolved CSS color.
const ICON_STROKE: &str = "#d4d4d8";

fn normalized(id: &str) -> String {
    id.trim().to_ascii_lowercase()
}

/// The shared CSS class carrying a harness's color (`.harness-claude` etc.),
/// or `None` for an unknown harness.
pub fn harness_css_class(id: &str) -> Option<&'static str> {
    match normalized(id).as_str() {
        "claude" | "claude-code" => Some("harness-claude"),
        "agy" | "antigravity" => Some("harness-agy"),
        "codex" | "openai" => Some("harness-codex"),
        "opencode" => Some("harness-opencode"),
        _ => None,
    }
}

fn harness_svg(id: &str) -> Option<&'static str> {
    match normalized(id).as_str() {
        "claude" | "claude-code" => Some(CLAUDE_SVG),
        "agy" | "antigravity" => Some(AGY_SVG),
        "codex" | "openai" => Some(CODEX_SVG),
        "opencode" => Some(OPENCODE_SVG),
        _ => None,
    }
}

fn rgba_hex(color: gdk::RGBA) -> String {
    let channel = |v: f32| -> u8 { (v.clamp(0.0, 1.0) * 255.0).round() as u8 };
    format!(
        "#{:02x}{:02x}{:02x}",
        channel(color.red()),
        channel(color.green()),
        channel(color.blue())
    )
}

/// Builds a harness icon at `size` px with its shared harness class applied,
/// so it inherits the harness color from CSS.
pub fn harness_icon(id: &str, size: i32) -> gtk4::Image {
    let icon = gtk4::Image::new();
    icon.set_pixel_size(size);
    icon.set_valign(gtk4::Align::Center);
    if let Some(class) = harness_css_class(id) {
        icon.add_css_class(class);
    }
    if let Some(svg) = harness_svg(id) {
        let bytes = glib::Bytes::from(svg.as_bytes());
        if let Ok(texture) = gdk::Texture::from_bytes(&bytes) {
            icon.set_paintable(Some(&texture));
        }
    }
    icon
}

/// Recolors the icon's SVG with the widget's resolved CSS foreground color,
/// so the logo uses the same harness color token as its label or ring.
pub fn tint_harness_icon(icon: &gtk4::Image, id: &str) {
    let Some(svg) = harness_svg(id) else { return };
    let tinted = svg.replace(ICON_STROKE, &rgba_hex(icon.color()));
    let bytes = glib::Bytes::from(tinted.as_bytes());
    if let Ok(texture) = gdk::Texture::from_bytes(&bytes) {
        icon.set_paintable(Some(&texture));
    }
}

/// Builds a harness icon + label pair for a ticket assignee badge. The icon
/// and label both carry the shared harness class; `base_classes` are applied
/// to the label for its existing typography/status styling.
pub fn harness_badge(id: &str, text: &str, icon_size: i32, base_classes: &[&str]) -> gtk4::Box {
    let row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(4)
        .valign(gtk4::Align::Center)
        .build();
    let icon = harness_icon(id, icon_size);
    let label = gtk4::Label::builder().label(text).build();
    for class in base_classes {
        label.add_css_class(class);
    }
    if let Some(class) = harness_css_class(id) {
        label.add_css_class(class);
        icon.add_css_class(class);
    }
    tint_harness_icon(&icon, id);
    row.append(&icon);
    row.append(&label);
    row
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn every_harness_has_one_class_and_icon() {
        for (id, class) in [
            ("claude", "harness-claude"),
            ("agy", "harness-agy"),
            ("codex", "harness-codex"),
            ("opencode", "harness-opencode"),
        ] {
            assert_eq!(harness_css_class(id), Some(class));
            assert!(harness_svg(id).is_some());
        }
        assert_eq!(harness_css_class("unknown"), None);
        assert!(harness_svg("unknown").is_none());
    }
}
