use gtk4::gdk;
use std::cell::RefCell;

/// The Studio flat black stylesheet, matching `Studio.dc.html`.
pub const STUDIO_CSS: &str = include_str!("studio.css");

const FALLBACK_UI_FONTS: [&str; 2] = ["IBM Plex Mono", "DejaVu Sans Mono"];

thread_local! {
    static UI_FONT_PROVIDER: RefCell<Option<gtk4::CssProvider>> = const { RefCell::new(None) };
}

/// Installs the Studio CSS provider on the default display and forces dark mode.
pub fn install_theme() {
    if let Some(settings) = gtk4::Settings::default() {
        settings.set_gtk_application_prefer_dark_theme(true);
    }
    if let Some(display) = gdk::Display::default() {
        let provider = gtk4::CssProvider::new();
        provider.load_from_string(STUDIO_CSS);
        gtk4::style_context_add_provider_for_display(
            &display,
            &provider,
            gtk4::STYLE_PROVIDER_PRIORITY_APPLICATION,
        );
    }
}

/// Builds a GTK CSS rule that applies the user's chosen terminal font family
/// across the Studio window and popovers, with the built-in monospace fallbacks.
pub fn ui_font_css(font_family: &str) -> String {
    let mut families: Vec<String> = Vec::new();
    for raw in font_family.split(',') {
        let cleaned = raw.trim().trim_matches('"').trim_matches('\'').trim();
        if cleaned.is_empty() || cleaned.eq_ignore_ascii_case("monospace") {
            continue;
        }
        if !families.iter().any(|f| f.eq_ignore_ascii_case(cleaned)) {
            families.push(cleaned.to_string());
        }
    }
    for fallback in FALLBACK_UI_FONTS {
        if !families.iter().any(|f| f.eq_ignore_ascii_case(fallback)) {
            families.push(fallback.to_string());
        }
    }
    let mut list: Vec<String> = families
        .into_iter()
        .map(|f| {
            let escaped = f.replace('\\', "\\\\").replace('"', "\\\"");
            format!("\"{escaped}\"")
        })
        .collect();
    list.push("monospace".to_string());
    format!(
        "window,\nwindow.background,\n.studio-root,\npopover > contents {{\n  font-family: {};\n}}\n",
        list.join(", ")
    )
}

/// Applies the resolved terminal font family to the entire GTK UI live.
pub fn apply_ui_font(font_family: &str) {
    let Some(display) = gdk::Display::default() else {
        return;
    };
    let css = ui_font_css(font_family);
    UI_FONT_PROVIDER.with(|slot| {
        let mut guard = slot.borrow_mut();
        let provider = guard.get_or_insert_with(|| {
            let p = gtk4::CssProvider::new();
            gtk4::style_context_add_provider_for_display(
                &display,
                &p,
                gtk4::STYLE_PROVIDER_PRIORITY_APPLICATION + 1,
            );
            p
        });
        provider.load_from_string(&css);
    });
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn stylesheet_contains_studio_design_tokens() {
        assert!(STUDIO_CSS.contains("#000000"));
        assert!(STUDIO_CSS.contains("#262626"));
        assert!(STUDIO_CSS.contains("#4a4a4a"));
        assert!(STUDIO_CSS.contains("#161616"));
        assert!(STUDIO_CSS.contains("#d4d4d8"));
        assert!(STUDIO_CSS.contains("#a1a1aa"));
        assert!(STUDIO_CSS.contains("#8a8a93"));
        assert!(STUDIO_CSS.contains("#7dd3fc"));
        assert!(STUDIO_CSS.contains("IBM Plex Mono"));
        assert!(STUDIO_CSS.contains("DejaVu Sans Mono"));
        assert!(!STUDIO_CSS.contains("IBM Plex Sans"));
        assert!(STUDIO_CSS.contains("font-size: 16px;"));
    }

    #[test]
    fn ticket_terminal_is_flush_like_director() {
        let ticket_block = STUDIO_CSS
            .split(".pty-terminal-ticket")
            .nth(1)
            .and_then(|s| s.split('}').next())
            .expect(".pty-terminal-ticket rule");
        assert!(
            ticket_block.contains("padding: 0;"),
            "expected flush padding: 0, got: {ticket_block}"
        );
    }

    #[test]
    fn ui_font_css_uses_chosen_font_with_fallbacks() {
        let css = ui_font_css("JetBrains Mono");
        assert!(css.contains(
            "font-family: \"JetBrains Mono\", \"IBM Plex Mono\", \"DejaVu Sans Mono\", monospace;"
        ));
        assert!(css.contains(".studio-root"));
        assert!(css.contains("popover > contents"));
    }

    #[test]
    fn ui_font_css_deduplicates_fallbacks_and_handles_empty() {
        let css = ui_font_css("IBM Plex Mono, DejaVu Sans Mono");
        assert!(css.contains("font-family: \"IBM Plex Mono\", \"DejaVu Sans Mono\", monospace;"));

        let empty = ui_font_css("   ");
        assert!(empty.contains("font-family: \"IBM Plex Mono\", \"DejaVu Sans Mono\", monospace;"));
    }

    #[test]
    fn ui_font_css_escapes_quotes() {
        let css = ui_font_css("My \"Weird\" Font");
        assert!(css.contains("\"My \\\"Weird\\\" Font\""));
    }
}
