//! Small shared widget builders so native chrome doesn't drift between panes.

use gtk4::prelude::*;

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
