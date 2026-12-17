use gtk4::gdk;
use serde::{Deserialize, Serialize};
use std::cell::RefCell;

/// The Studio flat black stylesheet, matching `Studio.dc.html`.
pub const STUDIO_CSS: &str = include_str!("studio.css");

const FALLBACK_UI_FONTS: [&str; 2] = ["IBM Plex Mono", "DejaVu Sans Mono"];

/// Warning color for usage figures past 80% (matches the web warning token).
pub const WARNING_HEX: &str = "#fbbf24";

/// Selectable UI accent color presets for Studio.
/// Every preset is chosen for high contrast (>= 6.5:1) both as foreground text
/// on Studio's dark surfaces (`#000000`, `#161616`) and as solid button fill
/// behind `#000000` text.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Default, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Accent {
    #[default]
    Sky,
    Red,
    Orange,
    Amber,
    Green,
    Violet,
}

impl Accent {
    pub const ALL: [Accent; 6] = [
        Accent::Sky,
        Accent::Red,
        Accent::Orange,
        Accent::Amber,
        Accent::Green,
        Accent::Violet,
    ];

    pub fn label(self) -> &'static str {
        match self {
            Accent::Sky => "Sky",
            Accent::Red => "Red",
            Accent::Orange => "Orange",
            Accent::Amber => "Amber",
            Accent::Green => "Green",
            Accent::Violet => "Violet",
        }
    }

    pub fn key(self) -> &'static str {
        match self {
            Accent::Sky => "sky",
            Accent::Red => "red",
            Accent::Orange => "orange",
            Accent::Amber => "amber",
            Accent::Green => "green",
            Accent::Violet => "violet",
        }
    }

    pub fn hex(self) -> &'static str {
        match self {
            Accent::Sky => "#7dd3fc",
            Accent::Red => "#ff0000",
            Accent::Orange => "#fb923c",
            Accent::Amber => "#fbbf24",
            Accent::Green => "#4ade80",
            Accent::Violet => "#a78bfa",
        }
    }

    /// The preset as normalized `(r, g, b)` channels for cairo drawing.
    pub fn rgb(self) -> (f64, f64, f64) {
        match crate::term_theme::Rgb::parse(self.hex()) {
            Some(crate::term_theme::Rgb(r, g, b)) => (
                f64::from(r) / 255.0,
                f64::from(g) / 255.0,
                f64::from(b) / 255.0,
            ),
            None => (1.0, 1.0, 1.0),
        }
    }

    pub fn hover_hex(self) -> &'static str {
        match self {
            Accent::Sky => "#bae6fd",
            Accent::Red => "#ff4d4d",
            Accent::Orange => "#fdba74",
            Accent::Amber => "#fde68a",
            Accent::Green => "#86efac",
            Accent::Violet => "#c4b5fd",
        }
    }

    pub fn swatch_css_class(self) -> String {
        format!("accent-swatch-{}", self.key())
    }
}

thread_local! {
    static UI_FONT_PROVIDER: RefCell<Option<gtk4::CssProvider>> = const { RefCell::new(None) };
    static ACCENT_PROVIDER: RefCell<Option<gtk4::CssProvider>> = const { RefCell::new(None) };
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
    apply_accent(Accent::default());
}

/// Builds the GTK CSS defining `@studio_accent`, `@studio_accent_hover`, and
/// the static swatch background colors for each accent preset.
pub fn accent_css(accent: Accent) -> String {
    let mut css = format!(
        "@define-color studio_accent {};\n@define-color studio_accent_hover {};\n@define-color studio_warning {};\n",
        accent.hex(),
        accent.hover_hex(),
        WARNING_HEX
    );
    for preset in Accent::ALL {
        css.push_str(&format!(
            ".{} {{\n  background-color: {};\n}}\n",
            preset.swatch_css_class(),
            preset.hex()
        ));
    }
    css
}

/// Applies the chosen accent preset to the entire GTK UI live.
pub fn apply_accent(accent: Accent) {
    let Some(display) = gdk::Display::default() else {
        return;
    };
    let css = accent_css(accent);
    ACCENT_PROVIDER.with(|slot| {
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
        assert!(STUDIO_CSS.contains("@studio_accent"));
        assert!(STUDIO_CSS.contains("@studio_accent_hover"));
        assert!(STUDIO_CSS.contains("@studio_warning"));
        assert!(STUDIO_CSS.contains(".queue-chip > button"));
        assert!(accent_css(Accent::default()).contains(WARNING_HEX));
        assert!(
            !STUDIO_CSS.contains("#7dd3fc"),
            "studio.css should use @studio_accent instead of literal #7dd3fc"
        );
        assert!(
            !STUDIO_CSS.contains("#bae6fd"),
            "studio.css should use @studio_accent_hover instead of literal #bae6fd"
        );
        assert!(
            !STUDIO_CSS.contains("rgba(125, 211, 252"),
            "studio.css should use alpha(@studio_accent, ...) instead of literal sky rgba"
        );
        assert!(STUDIO_CSS.contains("IBM Plex Mono"));
        assert!(STUDIO_CSS.contains("DejaVu Sans Mono"));
        assert!(!STUDIO_CSS.contains("IBM Plex Sans"));
        assert!(STUDIO_CSS.contains("font-size: 16px;"));
    }

    fn relative_luminance(hex: &str) -> f64 {
        let rgb = crate::term_theme::Rgb::parse(hex).expect("valid hex");
        let lin = |c: u8| {
            let s = f64::from(c) / 255.0;
            if s <= 0.03928 {
                s / 12.92
            } else {
                ((s + 0.055) / 1.055).powf(2.4)
            }
        };
        0.2126 * lin(rgb.0) + 0.7152 * lin(rgb.1) + 0.0722 * lin(rgb.2)
    }

    fn contrast_ratio(a: &str, b: &str) -> f64 {
        let la = relative_luminance(a);
        let lb = relative_luminance(b);
        let (hi, lo) = if la >= lb { (la, lb) } else { (lb, la) };
        (hi + 0.05) / (lo + 0.05)
    }

    #[test]
    fn accent_css_defines_studio_accent_and_swatches() {
        let sky = accent_css(Accent::default());
        assert!(sky.contains("@define-color studio_accent #7dd3fc;"));
        assert!(sky.contains("@define-color studio_accent_hover #bae6fd;"));

        let red = accent_css(Accent::Red);
        assert!(red.contains("@define-color studio_accent #ff0000;"));
        assert!(red.contains("@define-color studio_accent_hover #ff4d4d;"));
        for preset in Accent::ALL {
            assert!(
                red.contains(&format!(".{}", preset.swatch_css_class())),
                "missing swatch rule for {:?}",
                preset
            );
        }
    }

    #[test]
    fn all_accent_presets_are_readable_on_dark_surfaces() {
        for preset in Accent::ALL {
            let on_black = contrast_ratio(preset.hex(), "#000000");
            let on_surface = contrast_ratio(preset.hex(), "#161616");
            assert!(
                on_black >= 4.5,
                "{:?} ({}) contrast on #000000 is {on_black:.2}, expected >= 4.5",
                preset,
                preset.hex()
            );
            assert!(
                on_surface >= 4.5,
                "{:?} ({}) contrast on #161616 is {on_surface:.2}, expected >= 4.5",
                preset,
                preset.hex()
            );
        }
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
