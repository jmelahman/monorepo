//! A small modal form used by the new-ticket and new-board shortcuts.

use gtk4::prelude::*;
use std::cell::RefCell;

pub struct FieldSpec {
    pub label: &'static str,
    pub placeholder: &'static str,
    pub value: &'static str,
    pub mono: bool,
    pub multiline: bool,
}

enum FieldInput {
    Entry(gtk4::Entry),
    TextView(gtk4::TextView),
}

impl FieldInput {
    fn text(&self) -> String {
        match self {
            FieldInput::Entry(entry) => entry.text().to_string(),
            FieldInput::TextView(view) => {
                let buf = view.buffer();
                buf.text(&buf.start_iter(), &buf.end_iter(), false)
                    .to_string()
            }
        }
    }

    fn set_sensitive(&self, sensitive: bool) {
        match self {
            FieldInput::Entry(entry) => entry.set_sensitive(sensitive),
            FieldInput::TextView(view) => view.set_sensitive(sensitive),
        }
    }

    fn grab_focus(&self) {
        match self {
            FieldInput::Entry(entry) => {
                entry.grab_focus();
            }
            FieldInput::TextView(view) => {
                view.grab_focus();
            }
        }
    }
}

pub struct FormModal {
    pub backdrop: gtk4::Box,
    title: gtk4::Label,
    fields_box: gtk4::Box,
    error_label: gtk4::Label,
    pub submit_btn: gtk4::Button,
    pub cancel_btn: gtk4::Button,
    inputs: RefCell<Vec<FieldInput>>,
}

pub fn build_form_modal() -> FormModal {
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
        .width_request(480)
        .spacing(14)
        .css_classes(["modal-panel"])
        .build();

    let title = gtk4::Label::builder()
        .label("")
        .css_classes(["modal-title"])
        .halign(gtk4::Align::Start)
        .build();

    let fields_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(10)
        .build();

    let error_label = gtk4::Label::builder()
        .css_classes(["text-error", "mono"])
        .visible(false)
        .halign(gtk4::Align::Start)
        .wrap(true)
        .xalign(0.0)
        .build();

    let footer = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .halign(gtk4::Align::End)
        .spacing(8)
        .build();
    let cancel_btn = gtk4::Button::builder()
        .label("Cancel")
        .css_classes(["studio-btn-quiet"])
        .build();
    let submit_btn = gtk4::Button::builder()
        .label("Create")
        .css_classes(["studio-btn-primary"])
        .build();
    footer.append(&cancel_btn);
    footer.append(&submit_btn);

    panel.append(&title);
    panel.append(&fields_box);
    panel.append(&error_label);
    panel.append(&footer);
    center.append(&panel);
    backdrop.append(&center);

    FormModal {
        backdrop,
        title,
        fields_box,
        error_label,
        submit_btn,
        cancel_btn,
        inputs: RefCell::new(Vec::new()),
    }
}

impl FormModal {
    pub fn open(&self, title: &str, fields: &[FieldSpec], submit_label: &str) {
        self.title.set_text(title);
        self.submit_btn.set_label(submit_label);
        self.error_label.set_visible(false);
        self.set_busy(false);
        while let Some(child) = self.fields_box.first_child() {
            self.fields_box.remove(&child);
        }
        let mut inputs = Vec::with_capacity(fields.len());
        for field in fields {
            let label = gtk4::Label::builder()
                .label(field.label)
                .css_classes(["section-label"])
                .halign(gtk4::Align::Start)
                .build();
            self.fields_box.append(&label);
            if field.multiline {
                let view = gtk4::TextView::builder()
                    .wrap_mode(gtk4::WrapMode::WordChar)
                    .accepts_tab(false)
                    .top_margin(7)
                    .bottom_margin(7)
                    .left_margin(10)
                    .right_margin(10)
                    .css_classes(["studio-textview"])
                    .build();
                if field.mono {
                    view.set_monospace(true);
                }
                if !field.value.is_empty() {
                    view.buffer().set_text(field.value);
                }
                let scroller = gtk4::ScrolledWindow::builder()
                    .hscrollbar_policy(gtk4::PolicyType::Never)
                    .min_content_height(104)
                    .max_content_height(220)
                    .css_classes(["studio-entry-scroll"])
                    .child(&view)
                    .build();
                self.fields_box.append(&scroller);
                inputs.push(FieldInput::TextView(view));
            } else {
                let entry = gtk4::Entry::builder()
                    .placeholder_text(field.placeholder)
                    .text(field.value)
                    .hexpand(true)
                    .build();
                if field.mono {
                    entry.add_css_class("mono");
                }
                entry.add_css_class("studio-entry");
                let submit = self.submit_btn.clone();
                entry.connect_activate(move |_| {
                    submit.activate();
                });
                self.fields_box.append(&entry);
                inputs.push(FieldInput::Entry(entry));
            }
        }
        *self.inputs.borrow_mut() = inputs;
        self.backdrop.set_visible(true);
        if let Some(first) = self.inputs.borrow().first() {
            first.grab_focus();
        }
    }

    pub fn is_open(&self) -> bool {
        self.backdrop.is_visible()
    }

    pub fn close(&self) {
        self.backdrop.set_visible(false);
        self.error_label.set_visible(false);
        self.set_busy(false);
    }

    pub fn values(&self) -> Vec<String> {
        self.inputs.borrow().iter().map(FieldInput::text).collect()
    }

    pub fn show_error(&self, message: &str) {
        self.error_label.set_text(message);
        self.error_label.set_visible(true);
        self.set_busy(false);
    }

    pub fn set_busy(&self, busy: bool) {
        self.submit_btn.set_sensitive(!busy);
        self.cancel_btn.set_sensitive(!busy);
        for input in self.inputs.borrow().iter() {
            input.set_sensitive(!busy);
        }
    }
}
