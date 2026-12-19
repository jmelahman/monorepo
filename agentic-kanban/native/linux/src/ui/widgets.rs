//! Small shared widget builders so native chrome doesn't drift between panes.

use gtk4::prelude::*;

/// Window-style icons shared by the Director and ticket pane headers.
pub const EXPAND_ICON: &str = "window-maximize-symbolic";
pub const CLOSE_ICON: &str = "window-close-symbolic";

/// Each slider of the Settings glyph, on a 24-unit grid: its row and knob.
/// Matches the web `SlidersIcon`.
const SLIDERS: [(f64, f64); 3] = [(6.0, 15.0), (12.0, 8.0), (18.0, 17.0)];

/// The header Settings glyph: three tuning sliders, a settings-panel icon.
/// Adwaita has no such symbolic icon, so it is drawn in the widget's CSS
/// color and follows hover and the theme like a symbolic icon.
pub fn sliders_icon(size: i32) -> gtk4::DrawingArea {
    let area = gtk4::DrawingArea::builder()
        .content_width(size)
        .content_height(size)
        .halign(gtk4::Align::Center)
        .valign(gtk4::Align::Center)
        .build();
    area.set_draw_func(|area, cr, w, h| {
        let scale = f64::from(w.min(h)) / 24.0;
        let color = area.color();
        cr.scale(scale, scale);
        cr.set_source_rgba(
            f64::from(color.red()),
            f64::from(color.green()),
            f64::from(color.blue()),
            f64::from(color.alpha()),
        );
        cr.set_line_width(2.0);
        cr.set_line_cap(gtk4::cairo::LineCap::Round);
        let r = 2.5;
        for (y, knob) in SLIDERS {
            cr.move_to(3.0, y);
            cr.line_to(knob - r - 0.5, y);
            cr.move_to(knob + r + 0.5, y);
            cr.line_to(21.0, y);
            cr.new_sub_path();
            cr.arc(knob, y, r, 0.0, std::f64::consts::TAU);
        }
        let _ = cr.stroke();
    });
    area
}

/// Counts how many of the top bar's project, label and reporter filters are set.
pub fn active_filter_count(project: bool, label: bool, reporter: bool) -> usize {
    [project, label, reporter]
        .into_iter()
        .filter(|on| *on)
        .count()
}

/// Label for the composite filter button: "Filters", or "Filters · N".
pub fn filter_summary_label(active: usize) -> String {
    if active == 0 {
        "Filters".to_string()
    } else {
        format!("Filters · {active}")
    }
}

/// Builds a horizontal strip of underline tabs sharing the `.tab` style.
pub fn underline_tabs<const N: usize>(labels: [&str; N]) -> (gtk4::Box, [gtk4::Button; N]) {
    let strip = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(0)
        .valign(gtk4::Align::Fill)
        .css_classes(["tab-strip"])
        .build();
    let buttons = std::array::from_fn(|i| {
        let button = gtk4::Button::builder()
            .label(labels[i])
            .valign(gtk4::Align::Fill)
            .css_classes(["tab"])
            .build();
        strip.append(&button);
        button
    });
    (strip, buttons)
}

/// Marks the tab at `active` active and clears the rest.
pub fn set_active(buttons: &[gtk4::Button], active: Option<usize>) {
    for (i, button) in buttons.iter().enumerate() {
        if active == Some(i) {
            button.add_css_class("active");
        } else {
            button.remove_css_class("active");
        }
    }
}

/// Creates a flat, underline dropdown in the shared Studio style.
pub fn studio_dropdown(labels: &[&str]) -> gtk4::DropDown {
    let dropdown = gtk4::DropDown::from_strings(labels);
    style_dropdown(&dropdown);
    dropdown
}

/// Creates a dropdown from an explicit model in the shared Studio style.
pub fn studio_dropdown_with_model(model: &gtk4::StringList) -> gtk4::DropDown {
    let dropdown = gtk4::DropDown::builder().model(model).build();
    style_dropdown(&dropdown);
    dropdown
}

/// Applies the shared Studio dropdown style to a picker widget (a `DropDown`
/// or a `MenuButton`-based picker such as the director harness chip).
pub fn style_dropdown(widget: &impl IsA<gtk4::Widget>) {
    widget.add_css_class("studio-dropdown");
    if let Some(dropdown) = widget.dynamic_cast_ref::<gtk4::DropDown>() {
        dropdown.set_valign(gtk4::Align::Center);
    }
}

/// Makes a header dropdown fill its bar, mirroring `.tab`/`.tab-strip` so its
/// underline sits on the bar's bottom border. The popover is left untouched.
pub fn flush_dropdown(widget: &impl IsA<gtk4::Widget>) {
    widget.add_css_class("studio-dropdown-flush");
    widget.set_valign(gtk4::Align::Fill);
    if let Some(button) = widget
        .upcast_ref::<gtk4::Widget>()
        .first_child()
        .and_then(|child| child.downcast::<gtk4::Button>().ok())
    {
        button.set_valign(gtk4::Align::Fill);
    }
}

#[cfg(test)]
mod filter_summary_tests {
    use super::*;

    #[test]
    fn filter_summary_counts_active_filters() {
        assert_eq!(
            filter_summary_label(active_filter_count(false, false, false)),
            "Filters"
        );
        assert_eq!(
            filter_summary_label(active_filter_count(true, false, false)),
            "Filters · 1"
        );
        assert_eq!(
            filter_summary_label(active_filter_count(true, true, true)),
            "Filters · 3"
        );
    }
}
