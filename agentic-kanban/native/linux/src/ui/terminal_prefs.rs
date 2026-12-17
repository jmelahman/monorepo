//! The Terminal section of the Settings overlay: where the VTE panes take
//! their colors and font from, plus per-user overrides. Changes apply live
//! and are saved under `[terminal]` in `native.toml`.

use super::StudioWindow;
use crate::term_theme::{self, ConfigLocations, Rgb, TerminalSettings, TerminalSource};
use crate::theme::Accent;
use gtk4::gdk;
use gtk4::prelude::*;
use std::cell::Cell;
use std::rc::Rc;

fn rgba(c: Rgb) -> gdk::RGBA {
    gdk::RGBA::new(
        f32::from(c.0) / 255.0,
        f32::from(c.1) / 255.0,
        f32::from(c.2) / 255.0,
        1.0,
    )
}

/// Where the chosen source's colors come from, with `$HOME` shortened to `~`.
fn source_subtitle(locations: &ConfigLocations, src: TerminalSource) -> String {
    match locations.path_for(src) {
        Some(p) => {
            let shown = dirs::home_dir()
                .and_then(|home| p.strip_prefix(home).ok().map(|rest| rest.to_path_buf()))
                .map(|rest| format!("~/{}", rest.display()))
                .unwrap_or_else(|| p.display().to_string());
            format!("Reading {shown}")
        }
        None if src == TerminalSource::BuiltIn => "Studio palette".to_string(),
        None => "Config not found; using the Studio palette".to_string(),
    }
}

fn fg_subtitle(settings: &TerminalSettings) -> &'static str {
    if settings.foreground.is_some() {
        "Custom"
    } else {
        "From the terminal config"
    }
}

/// A settings row: a label column on the left, the control on the right.
fn row(title: &str, control: &impl IsA<gtk4::Widget>) -> gtk4::Box {
    let row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(12)
        .css_classes(["settings-row"])
        .build();
    let label = gtk4::Label::builder()
        .label(title)
        .css_classes(["settings-row-title"])
        .halign(gtk4::Align::Start)
        .hexpand(true)
        .build();
    row.append(&label);
    row.append(control);
    row
}

impl StudioWindow {
    /// Resolves the terminal style from settings and the user's terminal
    /// config, and applies it to the UI chrome and every VTE pane live.
    pub(super) fn apply_terminal_settings(&self) {
        let (settings, accent) = {
            let st = self.state.borrow();
            (st.config.terminal.clone(), st.config.accent)
        };
        let style = term_theme::resolve(&settings, &ConfigLocations::from_env());
        crate::theme::apply_accent(accent);
        crate::theme::apply_ui_font(&style.font_family);
        self.director.terminal.apply_style(&style);
        self.director.shell.apply_style(&style);
        self.style_ticket_terminals(&style);
    }

    /// Persists the chosen accent preset and applies it to the UI live.
    fn set_accent(&self, accent: Accent) {
        {
            let mut st = self.state.borrow_mut();
            st.config.accent = accent;
            if let Err(e) = st.config.save() {
                eprintln!("agentic-kanban: {e}");
            }
        }
        crate::theme::apply_accent(accent);
        self.render_queue_chip();
    }

    /// Changes the terminal settings, saves them, and applies them live.
    fn update_terminal_settings(&self, change: impl FnOnce(&mut TerminalSettings)) {
        {
            let mut st = self.state.borrow_mut();
            change(&mut st.config.terminal);
            if let Err(e) = st.config.save() {
                eprintln!("agentic-kanban: {e}");
            }
        }
        self.apply_terminal_settings();
    }

    /// Fills the Settings overlay's Terminal section and wires it up.
    pub(super) fn build_terminal_section(self: &Rc<Self>) {
        let container = &self.settings.terminal_box;
        let locations = ConfigLocations::from_env();
        let settings = self.state.borrow().config.terminal.clone();
        let resolved = term_theme::resolve(&settings, &locations);

        let heading = gtk4::Label::builder()
            .label("TERMINAL")
            .css_classes(["section-label"])
            .halign(gtk4::Align::Start)
            .build();
        container.append(&heading);

        // Source: Ghostty / kitty / Built-in, defaulting to whichever is found.
        let sources: Vec<TerminalSource> = TerminalSource::ALL.to_vec();
        let labels: Vec<String> = sources
            .iter()
            .map(|src| {
                if locations.available(*src) {
                    src.label().to_string()
                } else {
                    format!("{} (not found)", src.label())
                }
            })
            .collect();
        let label_refs: Vec<&str> = labels.iter().map(String::as_str).collect();
        let source_dd = gtk4::DropDown::builder()
            .model(&gtk4::StringList::new(&label_refs))
            .css_classes(["overview-filter-dropdown"])
            .valign(gtk4::Align::Center)
            .build();
        let selected = settings.source.unwrap_or(resolved.source);
        source_dd.set_selected(sources.iter().position(|s| *s == selected).unwrap_or(0) as u32);
        container.append(&row("Colors and font from", &source_dd));

        let source_note = gtk4::Label::builder()
            .label(source_subtitle(&locations, selected))
            .css_classes(["text-dim", "mono", "settings-row-note"])
            .halign(gtk4::Align::Start)
            .ellipsize(gtk4::pango::EllipsizeMode::Middle)
            .max_width_chars(60)
            .build();
        container.append(&source_note);

        // Text color override, with a reset back to the config's color.
        let color_btn = gtk4::ColorDialogButton::builder()
            .dialog(&gtk4::ColorDialog::builder().with_alpha(false).build())
            .rgba(&rgba(resolved.foreground))
            .valign(gtk4::Align::Center)
            .build();
        let fg_note = gtk4::Label::builder()
            .label(fg_subtitle(&settings))
            .css_classes(["text-dim", "mono", "settings-row-note"])
            .build();
        let fg_reset = gtk4::Button::builder()
            .label("Reset")
            .tooltip_text("Use the terminal config's text color")
            .css_classes(["studio-btn-quiet"])
            .valign(gtk4::Align::Center)
            .sensitive(settings.foreground.is_some())
            .build();
        let fg_controls = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .spacing(10)
            .build();
        fg_controls.append(&fg_note);
        fg_controls.append(&color_btn);
        fg_controls.append(&fg_reset);
        container.append(&row("Text color", &fg_controls));

        // Font family: empty means the config's font; Enter applies live to terminals and UI.
        let font_entry = gtk4::Entry::builder()
            .text(settings.font_family.clone().unwrap_or_default())
            .placeholder_text(&resolved.font_family)
            .tooltip_text("Applies live to terminals and UI chrome (press Enter)")
            .css_classes(["studio-entry"])
            .width_chars(24)
            .build();
        container.append(&row("Font family", &font_entry));

        let size_spin = gtk4::SpinButton::with_range(6.0, 48.0, 0.5);
        size_spin.set_digits(1);
        size_spin.set_value(resolved.font_size);
        size_spin.add_css_class("studio-spin");
        size_spin.set_valign(gtk4::Align::Center);
        container.append(&row("Font size", &size_spin));

        let bg_switch = gtk4::Switch::builder()
            .active(settings.use_terminal_background)
            .valign(gtk4::Align::Center)
            .tooltip_text("Off keeps the Studio black background")
            .build();
        container.append(&row("Use the terminal's background", &bg_switch));

        // Programmatic widget updates must not be read back as user edits.
        let syncing = Rc::new(Cell::new(false));

        // After a change, show what the terminals now use.
        let refresh = {
            let weak = Rc::downgrade(self);
            let syncing = syncing.clone();
            let color_btn = color_btn.clone();
            let font_entry = font_entry.clone();
            let size_spin = size_spin.clone();
            let fg_note = fg_note.clone();
            let fg_reset = fg_reset.clone();
            move |skip_color: bool| {
                let Some(s) = weak.upgrade() else { return };
                let settings = s.state.borrow().config.terminal.clone();
                let r = term_theme::resolve(&settings, &ConfigLocations::from_env());
                syncing.set(true);
                if !skip_color {
                    color_btn.set_rgba(&rgba(r.foreground));
                }
                font_entry.set_placeholder_text(Some(&r.font_family));
                if settings.font_size.is_none() {
                    size_spin.set_value(r.font_size);
                }
                fg_note.set_label(fg_subtitle(&settings));
                fg_reset.set_sensitive(settings.foreground.is_some());
                syncing.set(false);
            }
        };

        {
            let weak = Rc::downgrade(self);
            let refresh = refresh.clone();
            source_dd.connect_selected_notify(move |dd| {
                let Some(s) = weak.upgrade() else { return };
                let Some(src) = sources.get(dd.selected() as usize).copied() else {
                    return;
                };
                source_note.set_label(&source_subtitle(&locations, src));
                s.update_terminal_settings(|t| t.source = Some(src));
                refresh(false);
            });
        }
        {
            let weak = Rc::downgrade(self);
            let refresh = refresh.clone();
            let syncing = syncing.clone();
            color_btn.connect_rgba_notify(move |btn| {
                if syncing.get() {
                    return;
                }
                let Some(s) = weak.upgrade() else { return };
                let c = btn.rgba();
                let to_u8 = |v: f32| (v.clamp(0.0, 1.0) * 255.0).round() as u8;
                let hex = Rgb(to_u8(c.red()), to_u8(c.green()), to_u8(c.blue())).to_hex();
                s.update_terminal_settings(|t| t.foreground = Some(hex));
                refresh(true);
            });
        }
        {
            let weak = Rc::downgrade(self);
            let refresh = refresh.clone();
            fg_reset.connect_clicked(move |_| {
                let Some(s) = weak.upgrade() else { return };
                s.update_terminal_settings(|t| t.foreground = None);
                refresh(false);
            });
        }
        {
            let weak = Rc::downgrade(self);
            let refresh = refresh.clone();
            font_entry.connect_activate(move |entry| {
                let Some(s) = weak.upgrade() else { return };
                let fam = entry.text().trim().to_string();
                s.update_terminal_settings(|t| t.font_family = (!fam.is_empty()).then_some(fam));
                refresh(true);
            });
        }
        {
            let weak = Rc::downgrade(self);
            let syncing = syncing.clone();
            size_spin.connect_value_changed(move |spin| {
                if syncing.get() {
                    return;
                }
                let Some(s) = weak.upgrade() else { return };
                let size = spin.value();
                s.update_terminal_settings(|t| t.font_size = Some(size));
            });
        }
        {
            let weak = Rc::downgrade(self);
            bg_switch.connect_active_notify(move |sw| {
                let Some(s) = weak.upgrade() else { return };
                let on = sw.is_active();
                s.update_terminal_settings(|t| t.use_terminal_background = on);
            });
        }
    }

    /// Fills the Settings overlay's Appearance section and wires it up.
    pub(super) fn build_appearance_section(self: &Rc<Self>) {
        let container = &self.settings.appearance_box;
        let heading = gtk4::Label::builder()
            .label("APPEARANCE")
            .css_classes(["section-label"])
            .halign(gtk4::Align::Start)
            .build();
        container.append(&heading);

        // Accent color presets: sky default, plus red, orange, amber, green, violet.
        let initial_accent = self.state.borrow().config.accent;
        let accent_note = gtk4::Label::builder()
            .label(initial_accent.label())
            .css_classes(["text-dim", "mono", "settings-row-note"])
            .valign(gtk4::Align::Center)
            .build();
        let accent_swatches = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .spacing(8)
            .valign(gtk4::Align::Center)
            .build();
        let mut swatch_buttons: Vec<(Accent, gtk4::Button)> = Vec::with_capacity(Accent::ALL.len());
        for preset in Accent::ALL {
            let btn = gtk4::Button::builder()
                .tooltip_text(preset.label())
                .valign(gtk4::Align::Center)
                .build();
            btn.add_css_class("accent-swatch");
            btn.add_css_class(&preset.swatch_css_class());
            if preset == initial_accent {
                btn.add_css_class("accent-swatch-active");
            }
            accent_swatches.append(&btn);
            swatch_buttons.push((preset, btn));
        }
        let accent_controls = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Horizontal)
            .spacing(10)
            .valign(gtk4::Align::Center)
            .build();
        accent_controls.append(&accent_note);
        accent_controls.append(&accent_swatches);
        container.append(&row("Accent", &accent_controls));

        let swatch_buttons = Rc::new(swatch_buttons);
        for (preset, btn) in swatch_buttons.iter() {
            let preset = *preset;
            let weak = Rc::downgrade(self);
            let all_btns = swatch_buttons.clone();
            let accent_note = accent_note.clone();
            btn.connect_clicked(move |_| {
                let Some(s) = weak.upgrade() else { return };
                s.set_accent(preset);
                accent_note.set_label(preset.label());
                for (p, b) in all_btns.iter() {
                    if *p == preset {
                        b.add_css_class("accent-swatch-active");
                    } else {
                        b.remove_css_class("accent-swatch-active");
                    }
                }
            });
        }
    }
}
