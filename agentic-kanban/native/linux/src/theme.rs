use gtk4::gdk;

/// The Studio flat black stylesheet, matching `Studio.dc.html`.
pub const STUDIO_CSS: &str = include_str!("studio.css");

/// VTE terminal font string (IBM Plex Mono 13px, falling back to DejaVu Sans Mono).
pub const TERMINAL_FONT: &str = "IBM Plex Mono, DejaVu Sans Mono 13px";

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
        assert!(STUDIO_CSS.contains("#f4f4f5"));
        assert!(STUDIO_CSS.contains("IBM Plex Sans"));
        assert!(STUDIO_CSS.contains("IBM Plex Mono"));
        assert!(STUDIO_CSS.contains("DejaVu Sans Mono"));
    }
}
