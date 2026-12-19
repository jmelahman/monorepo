use crate::term_theme::{ResolvedTerminal, Rgb};
use gtk4::gdk;
use gtk4::pango;
use std::cell::RefCell;
use vte4::prelude::*;

fn rgba(c: Rgb) -> gdk::RGBA {
    gdk::RGBA::new(
        f32::from(c.0) / 255.0,
        f32::from(c.1) / 255.0,
        f32::from(c.2) / 255.0,
        1.0,
    )
}

thread_local! {
    static BACKGROUND_CSS: RefCell<Option<(gtk4::CssProvider, String)>> = const { RefCell::new(None) };
}

/// Keeps the padded container around the VTE grid the same color as the
/// terminal background, overriding the Studio stylesheet's black.
pub(super) fn set_container_background(bg: Rgb) {
    let Some(display) = gdk::Display::default() else {
        return;
    };
    let hex = bg.to_hex();
    BACKGROUND_CSS.with(|cell| {
        let mut slot = cell.borrow_mut();
        let (provider, last_hex) = slot.get_or_insert_with(|| {
            let p = gtk4::CssProvider::new();
            gtk4::style_context_add_provider_for_display(
                &display,
                &p,
                gtk4::STYLE_PROVIDER_PRIORITY_APPLICATION + 1,
            );
            (p, String::new())
        });
        if *last_hex != hex {
            provider.load_from_string(&format!(
                ".pty-terminal, .pty-terminal-director, .pty-terminal-ticket {{ background-color: {hex}; }}"
            ));
            *last_hex = hex;
        }
    });
}

/// Applies resolved colors and font to a VTE terminal. Unset cursor and
/// selection colors reset to VTE's defaults.
pub(super) fn apply_style(terminal: &vte4::Terminal, style: &ResolvedTerminal) {
    let fg = rgba(style.foreground);
    let bg = rgba(style.background);
    let palette: Vec<gdk::RGBA> = style.palette.iter().map(|c| rgba(*c)).collect();
    let refs: Vec<&gdk::RGBA> = palette.iter().collect();
    terminal.set_colors(Some(&fg), Some(&bg), &refs);
    terminal.set_color_cursor(style.cursor.map(rgba).as_ref());
    terminal.set_color_cursor_foreground(style.cursor_text.map(rgba).as_ref());
    terminal.set_color_highlight(style.selection_background.map(rgba).as_ref());
    terminal.set_color_highlight_foreground(style.selection_foreground.map(rgba).as_ref());

    let mut font = pango::FontDescription::new();
    font.set_family(&style.font_family);
    font.set_size((style.font_size * f64::from(pango::SCALE)).round() as i32);
    terminal.set_font(Some(&font));
}
