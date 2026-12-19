//! A modal that asks before a destructive action, such as deleting a
//! Progress still. It shows what will go, why it can't be undone, and an
//! optional preview picture.

use crate::ui::widgets::CLOSE_ICON;
use gtk4::prelude::*;

/// Content width of the dialog; with the panel's 24px padding it is about
/// 520px across, like the web's form-width modal.
const CONFIRM_PANEL_WIDTH: i32 = 472;
/// Height of the preview area; the still scales down inside it.
const CONFIRM_PREVIEW_HEIGHT: i32 = 300;

pub struct ConfirmModal {
    pub backdrop: gtk4::Box,
    title: gtk4::Label,
    description: gtk4::Label,
    pub preview: gtk4::Picture,
    consequence: gtk4::Label,
    error_label: gtk4::Label,
    pub confirm_btn: gtk4::Button,
    pub cancel_btn: gtk4::Button,
    close_btn: gtk4::Button,
    confirm_label: std::cell::RefCell<String>,
}

pub fn build_confirm_modal() -> ConfirmModal {
    let backdrop = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .hexpand(true)
        .vexpand(true)
        .css_classes(["modal-backdrop"])
        .visible(false)
        .build();
    let center = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .halign(gtk4::Align::Center)
        .valign(gtk4::Align::Center)
        .hexpand(true)
        .vexpand(true)
        .build();
    let panel = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .width_request(CONFIRM_PANEL_WIDTH)
        .spacing(14)
        .css_classes(["modal-panel", "modal-panel-danger"])
        .build();

    // Header: the title and the same window-close icon as Settings and the
    // ticket pane. It closes like Cancel.
    let hdr = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(8)
        .build();
    let title = gtk4::Label::builder()
        .css_classes(["modal-title"])
        .halign(gtk4::Align::Start)
        .hexpand(true)
        .xalign(0.0)
        .build();
    let close_btn = gtk4::Button::builder()
        .child(&gtk4::Image::from_icon_name(CLOSE_ICON))
        .css_classes(["studio-btn-quiet", "studio-btn-icon"])
        .valign(gtk4::Align::Center)
        .tooltip_text("Close (Esc)")
        .build();
    close_btn.update_property(&[gtk4::accessible::Property::Label("Close")]);
    hdr.append(&title);
    hdr.append(&close_btn);
    let description = gtk4::Label::builder()
        .css_classes(["text-secondary"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .max_width_chars(48)
        .build();
    let preview = gtk4::Picture::builder()
        .content_fit(gtk4::ContentFit::ScaleDown)
        .can_shrink(true)
        .build();
    // A Picture asks for its image's full size, which made the dialog fill
    // the window. This frame neither scrolls nor passes that size up, so the
    // still scales down to the panel's width and the preview's height.
    let preview_frame = gtk4::ScrolledWindow::builder()
        .hscrollbar_policy(gtk4::PolicyType::Never)
        .vscrollbar_policy(gtk4::PolicyType::Never)
        .propagate_natural_width(false)
        .propagate_natural_height(false)
        .height_request(CONFIRM_PREVIEW_HEIGHT)
        .css_classes(["confirm-preview"])
        .child(&preview)
        .build();
    let consequence = gtk4::Label::builder()
        .css_classes(["mono", "text-dim"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .max_width_chars(48)
        .build();
    let error_label = gtk4::Label::builder()
        .css_classes(["text-error", "mono"])
        .visible(false)
        .halign(gtk4::Align::Start)
        .wrap(true)
        .max_width_chars(48)
        .xalign(0.0)
        .build();

    let footer = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .halign(gtk4::Align::End)
        .spacing(12)
        .build();
    let cancel_btn = gtk4::Button::builder()
        .label("Cancel")
        .css_classes(["studio-btn-quiet"])
        .build();
    let confirm_btn = gtk4::Button::builder()
        .css_classes(["studio-btn-danger"])
        .build();
    footer.append(&cancel_btn);
    footer.append(&confirm_btn);
    {
        let cancel_btn = cancel_btn.clone();
        close_btn.connect_clicked(move |_| cancel_btn.emit_clicked());
    }

    panel.append(&hdr);
    panel.append(&description);
    panel.append(&preview_frame);
    panel.append(&consequence);
    panel.append(&error_label);
    panel.append(&footer);
    center.append(&panel);
    backdrop.append(&center);

    ConfirmModal {
        backdrop,
        title,
        description,
        preview,
        consequence,
        error_label,
        confirm_btn,
        cancel_btn,
        close_btn,
        confirm_label: std::cell::RefCell::new(String::new()),
    }
}

impl ConfirmModal {
    pub fn open(&self, title: &str, description: &str, consequence: &str, confirm_label: &str) {
        self.title.set_text(title);
        self.description.set_text(description);
        self.consequence.set_text(consequence);
        *self.confirm_label.borrow_mut() = confirm_label.to_string();
        self.error_label.set_visible(false);
        self.set_busy(false);
        self.backdrop.set_visible(true);
        // Focus Cancel, so a stray Enter doesn't delete.
        self.cancel_btn.grab_focus();
    }

    pub fn is_open(&self) -> bool {
        self.backdrop.is_visible()
    }

    pub fn close(&self) {
        self.backdrop.set_visible(false);
        self.error_label.set_visible(false);
        self.preview.set_paintable(None::<&gtk4::gdk::Paintable>);
        self.set_busy(false);
    }

    pub fn show_error(&self, message: &str) {
        self.error_label.set_text(message);
        self.error_label.set_visible(true);
        self.set_busy(false);
    }

    pub fn set_busy(&self, busy: bool) {
        self.confirm_btn.set_sensitive(!busy);
        self.cancel_btn.set_sensitive(!busy);
        self.close_btn.set_sensitive(!busy);
        if busy {
            self.confirm_btn.set_label("deleting…");
        } else {
            self.confirm_btn.set_label(&self.confirm_label.borrow());
        }
    }
}
