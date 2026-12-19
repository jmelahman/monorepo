use crate::config::{SUGGESTED_LOCAL_URL, SUGGESTED_TAILNET_URL};
use crate::ui::widgets::{set_active, underline_tabs, CLOSE_ICON};
use gtk4::prelude::*;
use std::cell::Cell;

/// The tab shown in the Settings overlay. Kept on the overlay so the app
/// reopens on the last tab it was showing.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum SettingsTab {
    Server,
    Director,
    Terminal,
    Appearance,
    Shortcuts,
}

impl SettingsTab {
    pub const ALL: [SettingsTab; 5] = [
        SettingsTab::Server,
        SettingsTab::Director,
        SettingsTab::Terminal,
        SettingsTab::Appearance,
        SettingsTab::Shortcuts,
    ];

    pub fn label(self) -> &'static str {
        match self {
            SettingsTab::Server => "SERVER",
            SettingsTab::Director => "DIRECTOR",
            SettingsTab::Terminal => "TERMINAL",
            SettingsTab::Appearance => "APPEARANCE",
            SettingsTab::Shortcuts => "SHORTCUTS",
        }
    }
}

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

/// Maximum width of the Settings panel; it shrinks with the window below this.
pub const SETTINGS_PANEL_MAX_WIDTH: i32 = 600;
/// Maximum height of the Settings content area (header and tabs sit outside it).
pub const SETTINGS_PANEL_MAX_CONTENT_HEIGHT: i32 = 600;
/// Gap kept between the Settings panel and the window edges.
const SETTINGS_PANEL_MARGIN: i32 = 20;
/// Approximate height of the panel's header, tabs, padding and spacing.
const SETTINGS_PANEL_CHROME_HEIGHT: i32 = 150;

/// Width the Settings panel should request for a window of `window_width`.
pub fn settings_panel_width(window_width: i32) -> i32 {
    if window_width <= 0 {
        return SETTINGS_PANEL_MAX_WIDTH;
    }
    (window_width - 2 * SETTINGS_PANEL_MARGIN).clamp(0, SETTINGS_PANEL_MAX_WIDTH)
}

/// Height the Settings content area should request for a window of
/// `window_height`, capped at 600 and leaving room for the panel chrome.
pub fn settings_panel_content_height(window_height: i32) -> i32 {
    if window_height <= 0 {
        return SETTINGS_PANEL_MAX_CONTENT_HEIGHT;
    }
    (window_height - 2 * SETTINGS_PANEL_MARGIN - SETTINGS_PANEL_CHROME_HEIGHT)
        .clamp(0, SETTINGS_PANEL_MAX_CONTENT_HEIGHT)
}

pub struct SettingsOverlay {
    pub backdrop: gtk4::Box,
    panel: gtk4::Box,
    scroller: gtk4::ScrolledWindow,
    pub server_entry: gtk4::Entry,
    pub error_label: gtk4::Label,
    pub save_btn: gtk4::Button,
    pub close_btn: gtk4::Button,
    pub palette_binding: gtk4::Entry,
    pub palette_binding_error: gtk4::Label,
    /// Filled by `StudioWindow::build_terminal_section`.
    pub terminal_box: gtk4::Box,
    /// Filled by `StudioWindow::build_appearance_section`.
    pub appearance_box: gtk4::Box,
    /// Filled by `StudioWindow::build_director_settings`.
    pub director_box: gtk4::Box,
    pub tab_buttons: Vec<(SettingsTab, gtk4::Button)>,
    pages: Vec<(SettingsTab, gtk4::Box)>,
    active_tab: Cell<SettingsTab>,
}

/// Focuses the first focusable control in `widget`'s subtree.
fn focus_first_focusable(widget: &gtk4::Widget) -> bool {
    if widget.is_visible() && widget.is_sensitive() && widget.is_focusable() {
        widget.grab_focus();
        return true;
    }
    let mut child = widget.first_child();
    while let Some(c) = child {
        if focus_first_focusable(&c) {
            return true;
        }
        child = c.next_sibling();
    }
    false
}

impl SettingsOverlay {
    pub fn active_tab(&self) -> SettingsTab {
        self.active_tab.get()
    }

    /// Shows `tab`'s page, marks its tab active, and (for user navigation)
    /// moves focus to the first field of that page.
    pub fn show_tab(&self, tab: SettingsTab, focus: bool) {
        self.active_tab.set(tab);
        let active = self.tab_buttons.iter().position(|(t, _)| *t == tab);
        let buttons: Vec<gtk4::Button> = self
            .tab_buttons
            .iter()
            .map(|(_, btn)| btn.clone())
            .collect();
        set_active(&buttons, active);
        for (t, page) in &self.pages {
            page.set_visible(*t == tab);
        }
        if focus {
            if let Some((_, page)) = self.pages.iter().find(|(t, _)| *t == tab) {
                focus_first_focusable(page.upcast_ref());
            }
        }
    }

    /// Keeps the panel within the window: at most 600 wide/tall, shrinking to
    /// fit with the panel's content scrolling when there isn't room.
    pub fn fit_to_window(&self, window_width: i32, window_height: i32) {
        let width = settings_panel_width(window_width);
        if self.panel.width_request() != width {
            self.panel.set_width_request(width);
        }
        let content_height = settings_panel_content_height(window_height);
        if self.scroller.min_content_height() != content_height {
            self.scroller.set_min_content_height(content_height);
        }
        if self.scroller.max_content_height() != content_height {
            self.scroller.set_max_content_height(content_height);
        }
    }
}

/// Fills the Shortcuts page from the shared action table.
fn build_shortcuts_section(container: &gtk4::Box) -> (gtk4::Entry, gtk4::Label) {
    let intro = gtk4::Label::builder()
        .label("Change the Command palette binding and press Enter to save. Clear it to restore the default.")
        .css_classes(["text-dim", "settings-row-title"])
        .halign(gtk4::Align::Start)
        .wrap(true)
        .build();
    container.append(&intro);

    let palette_binding = gtk4::Entry::builder()
        .width_chars(14)
        .css_classes(["shortcut-binding", "mono"])
        .build();
    palette_binding
        .update_property(&[gtk4::accessible::Property::Label("Command palette binding")]);
    let error = gtk4::Label::builder()
        .css_classes(["text-error"])
        .wrap(true)
        .visible(false)
        .build();
    for (group, actions) in crate::shortcuts::grouped_actions() {
        let section = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .spacing(4)
            .build();
        let heading = gtk4::Label::builder()
            .label(group.to_uppercase())
            .css_classes(["section-label"])
            .halign(gtk4::Align::Start)
            .build();
        section.append(&heading);
        for action in actions {
            let row = gtk4::Box::builder()
                .orientation(gtk4::Orientation::Horizontal)
                .spacing(12)
                .css_classes(["settings-row"])
                .build();
            let label = gtk4::Label::builder()
                .label(action.label)
                .css_classes(["settings-row-title"])
                .halign(gtk4::Align::Start)
                .hexpand(true)
                .wrap(true)
                .xalign(0.0)
                .build();
            let binding = gtk4::Label::builder()
                .label(action.binding.label())
                .css_classes(["shortcut-binding", "mono"])
                .halign(gtk4::Align::End)
                .valign(gtk4::Align::Center)
                .build();
            row.append(&label);
            if action.id == "board.search" {
                row.append(&palette_binding);
                section.append(&row);
                section.append(&error);
                continue;
            }
            row.append(&binding);
            section.append(&row);
        }
        container.append(&section);
    }
    (palette_binding, error)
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
        .width_request(600)
        .spacing(12)
        .css_classes(["modal-panel"])
        .build();

    // The header's close control is the ticket pane's window-style icon.
    let hdr = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(8)
        .build();
    let title = gtk4::Label::builder()
        .label("Settings")
        .css_classes(["modal-title"])
        .halign(gtk4::Align::Start)
        .hexpand(true)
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

    let (tabs_bar, tab_btns) = underline_tabs(SettingsTab::ALL.map(SettingsTab::label));
    let mut tab_buttons = Vec::with_capacity(SettingsTab::ALL.len());
    for (tab, btn) in SettingsTab::ALL.into_iter().zip(tab_btns) {
        btn.set_tooltip_text(Some(&format!("Settings: {}", tab.label().to_lowercase())));
        tab_buttons.push((tab, btn));
    }
    let active = tab_buttons
        .iter()
        .position(|(t, _)| *t == SettingsTab::Server);
    let buttons: Vec<gtk4::Button> = tab_buttons.iter().map(|(_, b)| b.clone()).collect();
    set_active(&buttons, active);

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
        .wrap(true)
        .xalign(0.0)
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

    let server_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(10)
        .build();
    server_box.append(&url_label);
    server_box.append(&server_entry);
    server_box.append(&quick_box);
    server_box.append(&error_label);
    server_box.append(&footer);

    let director_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(16)
        .build();

    let terminal_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(10)
        .build();

    let appearance_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(10)
        .build();

    let shortcuts_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(10)
        .build();
    let (palette_binding, palette_binding_error) = build_shortcuts_section(&shortcuts_box);

    let make_page = |child: &gtk4::Box, visible: bool| {
        let page = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .spacing(16)
            .css_classes(["settings-page"])
            .visible(visible)
            .build();
        page.append(child);
        page
    };
    let server_page = make_page(&server_box, true);
    let director_page = make_page(&director_box, false);
    let terminal_page = make_page(&terminal_box, false);
    let appearance_page = make_page(&appearance_box, false);
    let shortcuts_page = make_page(&shortcuts_box, false);
    let pages = vec![
        (SettingsTab::Server, server_page),
        (SettingsTab::Director, director_page),
        (SettingsTab::Terminal, terminal_page),
        (SettingsTab::Appearance, appearance_page),
        (SettingsTab::Shortcuts, shortcuts_page),
    ];

    let body = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .margin_end(16)
        .build();
    for (_, page) in &pages {
        body.append(page);
    }

    // A capped content area keeps the panel the same size across tabs when
    // there is room; taller content scrolls inside it and the cap follows the
    // window height via `fit_to_window`.
    let scroller = gtk4::ScrolledWindow::builder()
        .hscrollbar_policy(gtk4::PolicyType::Never)
        .vscrollbar_policy(gtk4::PolicyType::Automatic)
        .propagate_natural_height(true)
        .min_content_height(SETTINGS_PANEL_MAX_CONTENT_HEIGHT)
        .max_content_height(SETTINGS_PANEL_MAX_CONTENT_HEIGHT)
        .child(&body)
        .build();

    panel.append(&hdr);
    panel.append(&tabs_bar);
    panel.append(&scroller);

    center.append(&panel);
    backdrop.append(&center);

    SettingsOverlay {
        backdrop,
        panel,
        scroller,
        server_entry,
        error_label,
        save_btn,
        close_btn,
        palette_binding,
        palette_binding_error,
        terminal_box,
        appearance_box,
        director_box,
        tab_buttons,
        pages,
        active_tab: Cell::new(SettingsTab::Server),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn settings_panel_width_caps_at_600_and_shrinks_with_window() {
        assert_eq!(settings_panel_width(1440), 600);
        assert_eq!(settings_panel_width(900), 600);
        assert_eq!(settings_panel_width(800), 600);
        assert_eq!(settings_panel_width(620), 580);
        assert_eq!(settings_panel_width(360), 320);
        assert_eq!(settings_panel_width(0), 600);
    }

    #[test]
    fn settings_content_height_caps_at_600_and_fits_window() {
        assert_eq!(settings_panel_content_height(900), 600);
        assert_eq!(settings_panel_content_height(700), 510);
        assert_eq!(settings_panel_content_height(600), 410);
        assert_eq!(settings_panel_content_height(300), 110);
        assert_eq!(settings_panel_content_height(100), 0);
        assert_eq!(settings_panel_content_height(0), 600);
    }
}
