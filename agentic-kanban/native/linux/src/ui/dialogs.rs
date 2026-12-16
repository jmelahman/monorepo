use crate::config::{SUGGESTED_LOCAL_URL, SUGGESTED_TAILNET_URL};
use gtk4::prelude::*;

pub struct SetupWidgets {
    pub root: gtk4::Box,
    pub entry: gtk4::Entry,
    pub error_label: gtk4::Label,
    pub connect_btn: gtk4::Button,
}

pub fn build_setup_page() -> SetupWidgets {
    let outer = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .halign(gtk4::Align::Center)
        .valign(gtk4::Align::Center)
        .hexpand(true)
        .vexpand(true)
        .spacing(16)
        .width_request(460)
        .build();

    let title = gtk4::Label::builder()
        .label("Connect to Agentic Kanban")
        .css_classes(["placeholder-heading"])
        .halign(gtk4::Align::Start)
        .build();

    let desc = gtk4::Label::builder()
        .label("Enter your kanban server URL to get started.")
        .css_classes(["text-secondary"])
        .halign(gtk4::Align::Start)
        .build();

    let entry = gtk4::Entry::builder()
        .placeholder_text(SUGGESTED_LOCAL_URL)
        .text(SUGGESTED_LOCAL_URL)
        .css_classes(["studio-entry"])
        .hexpand(true)
        .build();

    let error_label = gtk4::Label::builder()
        .css_classes(["text-error", "mono"])
        .visible(false)
        .halign(gtk4::Align::Start)
        .build();

    let suggestions_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(8)
        .build();
    let local_chip = gtk4::Button::builder()
        .label("Local (127.0.0.1:7474)")
        .css_classes(["studio-btn"])
        .build();
    let tailnet_chip = gtk4::Button::builder()
        .label("Tailnet (amber…:8443)")
        .css_classes(["studio-btn"])
        .build();
    {
        let e = entry.clone();
        local_chip.connect_clicked(move |_| e.set_text(SUGGESTED_LOCAL_URL));
    }
    {
        let e = entry.clone();
        tailnet_chip.connect_clicked(move |_| e.set_text(SUGGESTED_TAILNET_URL));
    }
    suggestions_box.append(&local_chip);
    suggestions_box.append(&tailnet_chip);

    let connect_btn = gtk4::Button::builder()
        .label("Connect")
        .css_classes(["studio-btn-primary"])
        .halign(gtk4::Align::Start)
        .build();

    outer.append(&title);
    outer.append(&desc);
    outer.append(&entry);
    outer.append(&suggestions_box);
    outer.append(&error_label);
    outer.append(&connect_btn);

    SetupWidgets {
        root: outer,
        entry,
        error_label,
        connect_btn,
    }
}

/// A strip under the top bar warning that the server speaks another API
/// version than this app was built for.
pub struct ApiVersionBanner {
    pub root: gtk4::Box,
    pub label: gtk4::Label,
}

impl ApiVersionBanner {
    /// Shows `text`, or hides the banner for `None`.
    pub fn show(&self, text: Option<String>) {
        match text {
            Some(text) => {
                self.label.set_text(&text);
                self.root.set_visible(true);
            }
            None => self.root.set_visible(false),
        }
    }
}

pub fn build_api_version_banner() -> ApiVersionBanner {
    let root = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(12)
        .css_classes(["api-version-banner"])
        .visible(false)
        .build();
    let label = gtk4::Label::builder()
        .css_classes(["mono"])
        .wrap(true)
        .xalign(0.0)
        .hexpand(true)
        .build();
    let dismiss = gtk4::Button::builder()
        .label("Dismiss")
        .css_classes(["studio-btn"])
        .valign(gtk4::Align::Center)
        .build();
    let weak_root = root.downgrade();
    dismiss.connect_clicked(move |_| {
        if let Some(root) = weak_root.upgrade() {
            root.set_visible(false);
        }
    });
    root.append(&label);
    root.append(&dismiss);
    ApiVersionBanner { root, label }
}

pub struct OfflineWidgets {
    pub root: gtk4::Box,
    pub desc_label: gtk4::Label,
}

pub fn build_offline_page() -> OfflineWidgets {
    let root = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .halign(gtk4::Align::Center)
        .valign(gtk4::Align::Center)
        .hexpand(true)
        .vexpand(true)
        .spacing(12)
        .build();

    let title = gtk4::Label::builder()
        .label("Server Unreachable")
        .css_classes(["placeholder-heading"])
        .build();

    let desc_label = gtk4::Label::builder()
        .label("Could not connect to the kanban server.")
        .css_classes(["text-secondary", "mono"])
        .wrap(true)
        .justify(gtk4::Justification::Center)
        .build();

    let actions = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(10)
        .halign(gtk4::Align::Center)
        .margin_top(6)
        .build();

    let retry_btn = gtk4::Button::builder()
        .label("Retry")
        .css_classes(["studio-btn-primary"])
        .action_name("win.refresh")
        .build();
    let change_server_btn = gtk4::Button::builder()
        .label("Settings")
        .css_classes(["studio-btn"])
        .action_name("win.preferences")
        .build();

    actions.append(&retry_btn);
    actions.append(&change_server_btn);

    root.append(&title);
    root.append(&desc_label);
    root.append(&actions);

    OfflineWidgets { root, desc_label }
}

pub struct SettingsOverlay {
    pub backdrop: gtk4::Box,
    pub server_entry: gtk4::Entry,
    pub error_label: gtk4::Label,
    pub save_btn: gtk4::Button,
    pub close_btn: gtk4::Button,
    /// Filled by `StudioWindow::build_terminal_section`.
    pub terminal_box: gtk4::Box,
    /// Filled by `StudioWindow::build_director_settings`.
    pub director_box: gtk4::Box,
}

pub fn build_settings_overlay() -> SettingsOverlay {
    let backdrop = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .halign(gtk4::Align::Fill)
        .valign(gtk4::Align::Fill)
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
        .width_request(520)
        .spacing(16)
        .css_classes(["modal-panel"])
        .build();

    let hdr = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(12)
        .build();
    let title = gtk4::Label::builder()
        .label("Settings")
        .css_classes(["modal-title"])
        .halign(gtk4::Align::Start)
        .hexpand(true)
        .build();
    let close_btn = gtk4::Button::builder()
        .label("Close")
        .css_classes(["studio-btn-quiet"])
        .build();
    hdr.append(&title);
    hdr.append(&close_btn);

    let url_label = gtk4::Label::builder()
        .label("SERVER URL")
        .css_classes(["section-label"])
        .halign(gtk4::Align::Start)
        .build();

    let server_entry = gtk4::Entry::builder()
        .text(SUGGESTED_LOCAL_URL)
        .css_classes(["studio-entry"])
        .hexpand(true)
        .build();

    let quick_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(8)
        .build();
    let local_btn = gtk4::Button::builder()
        .label("Local :7474")
        .css_classes(["studio-btn"])
        .build();
    let tailnet_btn = gtk4::Button::builder()
        .label("Tailnet :8443")
        .css_classes(["studio-btn"])
        .build();
    let browser_btn = gtk4::Button::builder()
        .label("Open in Browser")
        .css_classes(["studio-btn"])
        .action_name("win.open-browser")
        .build();
    {
        let e = server_entry.clone();
        local_btn.connect_clicked(move |_| e.set_text(SUGGESTED_LOCAL_URL));
    }
    {
        let e = server_entry.clone();
        tailnet_btn.connect_clicked(move |_| e.set_text(SUGGESTED_TAILNET_URL));
    }
    quick_box.append(&local_btn);
    quick_box.append(&tailnet_btn);
    quick_box.append(&gtk4::Box::builder().hexpand(true).build());
    quick_box.append(&browser_btn);

    let error_label = gtk4::Label::builder()
        .css_classes(["text-error", "mono"])
        .visible(false)
        .halign(gtk4::Align::Start)
        .build();

    let footer = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .halign(gtk4::Align::End)
        .spacing(8)
        .margin_top(4)
        .build();
    let save_btn = gtk4::Button::builder()
        .label("Save & Connect")
        .css_classes(["studio-btn-primary"])
        .build();
    footer.append(&save_btn);

    // Director first, as in the mockup; then the connection and terminal.
    let body = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(16)
        .margin_end(16)
        .build();
    let director_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(16)
        .build();
    body.append(&director_box);

    let server_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(10)
        .css_classes(["settings-section"])
        .build();
    server_box.append(&url_label);
    server_box.append(&server_entry);
    server_box.append(&quick_box);
    server_box.append(&error_label);
    server_box.append(&footer);
    body.append(&server_box);

    let terminal_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(10)
        .css_classes(["settings-section"])
        .build();
    body.append(&terminal_box);

    let scroller = gtk4::ScrolledWindow::builder()
        .hscrollbar_policy(gtk4::PolicyType::Never)
        .propagate_natural_height(true)
        .max_content_height(720)
        .child(&body)
        .build();

    panel.append(&hdr);
    panel.append(&scroller);

    center.append(&panel);
    backdrop.append(&center);

    SettingsOverlay {
        backdrop,
        server_entry,
        error_label,
        save_btn,
        close_btn,
        terminal_box,
        director_box,
    }
}
