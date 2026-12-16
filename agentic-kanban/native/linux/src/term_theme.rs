//! Terminal colors and font read from the user's Ghostty or kitty config.
//!
//! Parsing is pure (text in, [`TerminalTheme`] out) so it can be tested with
//! fixture files. A bad or missing config never fails: unknown keys and
//! unparsable values are skipped, and anything unset falls back to the
//! built-in Studio palette.

use serde::{Deserialize, Serialize};
use std::fs;
use std::path::{Path, PathBuf};

/// Studio's own terminal background, kept unless the user opts into the
/// terminal config's background.
pub const STUDIO_BACKGROUND: Rgb = Rgb(0x00, 0x00, 0x00);
pub const BUILTIN_FOREGROUND: Rgb = Rgb(0xd4, 0xd4, 0xd8);
/// Studio's terminal font: IBM Plex Mono 13px, falling back to DejaVu Sans Mono.
pub const BUILTIN_FONT_FAMILY: &str = "IBM Plex Mono, DejaVu Sans Mono";
/// 13px at 96 dpi, in points.
pub const BUILTIN_FONT_SIZE: f64 = 9.75;
pub const BUILTIN_PALETTE: [Rgb; 16] = [
    Rgb(0x00, 0x00, 0x00), // black
    Rgb(0xfc, 0xa5, 0xa5), // red (Studio diff -)
    Rgb(0x86, 0xef, 0xac), // green (Studio diff +)
    Rgb(0xfd, 0xe6, 0x8a), // yellow
    Rgb(0x7d, 0xd3, 0xfc), // blue (Studio tool accent)
    Rgb(0xd8, 0xb4, 0xfe), // magenta
    Rgb(0x67, 0xe8, 0xf9), // cyan
    Rgb(0xd4, 0xd4, 0xd8), // white (Studio terminal text)
    Rgb(0x8a, 0x8a, 0x93), // bright black (Studio dim)
    Rgb(0xfe, 0xca, 0xca), // bright red
    Rgb(0xbb, 0xf7, 0xd0), // bright green
    Rgb(0xfe, 0xf0, 0x8a), // bright yellow
    Rgb(0xba, 0xe6, 0xfd), // bright blue
    Rgb(0xe9, 0xd5, 0xff), // bright magenta
    Rgb(0xa5, 0xf3, 0xfc), // bright cyan
    Rgb(0xff, 0xff, 0xff), // bright white
];

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct Rgb(pub u8, pub u8, pub u8);

impl Rgb {
    /// Parses `#rgb`, `#rrggbb`, or the same without `#` (Ghostty accepts both).
    pub fn parse(raw: &str) -> Option<Self> {
        let s = raw.trim().trim_matches('"').trim_matches('\'');
        let hex = s.strip_prefix('#').unwrap_or(s);
        if !hex.chars().all(|c| c.is_ascii_hexdigit()) {
            return None;
        }
        let digit = |i: usize, len: usize| u8::from_str_radix(&hex[i..i + len], 16).ok();
        match hex.len() {
            3 => Some(Rgb(digit(0, 1)? * 17, digit(1, 1)? * 17, digit(2, 1)? * 17)),
            6 => Some(Rgb(digit(0, 2)?, digit(2, 2)?, digit(4, 2)?)),
            _ => None,
        }
    }

    pub fn to_hex(self) -> String {
        format!("#{:02x}{:02x}{:02x}", self.0, self.1, self.2)
    }
}

/// Values a terminal config sets. `None` means "not set here".
#[derive(Debug, Clone, Default, PartialEq)]
pub struct TerminalTheme {
    pub foreground: Option<Rgb>,
    pub background: Option<Rgb>,
    pub cursor: Option<Rgb>,
    pub cursor_text: Option<Rgb>,
    pub selection_foreground: Option<Rgb>,
    pub selection_background: Option<Rgb>,
    pub palette: [Option<Rgb>; 16],
    pub font_family: Option<String>,
    pub font_size: Option<f64>,
}

impl TerminalTheme {
    /// Returns `self` with every unset value taken from `base`.
    pub fn over(self, base: TerminalTheme) -> TerminalTheme {
        let mut palette = base.palette;
        for (slot, mine) in palette.iter_mut().zip(self.palette) {
            if mine.is_some() {
                *slot = mine;
            }
        }
        TerminalTheme {
            foreground: self.foreground.or(base.foreground),
            background: self.background.or(base.background),
            cursor: self.cursor.or(base.cursor),
            cursor_text: self.cursor_text.or(base.cursor_text),
            selection_foreground: self.selection_foreground.or(base.selection_foreground),
            selection_background: self.selection_background.or(base.selection_background),
            palette,
            font_family: self.font_family.or(base.font_family),
            font_size: self.font_size.or(base.font_size),
        }
    }
}

fn unquote(v: &str) -> &str {
    let v = v.trim();
    for q in ['"', '\''] {
        if let Some(inner) = v.strip_prefix(q).and_then(|s| s.strip_suffix(q)) {
            return inner;
        }
    }
    v
}

fn parse_size(v: &str) -> Option<f64> {
    unquote(v)
        .parse::<f64>()
        .ok()
        .filter(|s| s.is_finite() && *s > 0.0)
}

/// A Ghostty config (or theme file) before its `theme` is resolved.
#[derive(Debug, Clone, Default, PartialEq)]
pub struct GhosttyConfig {
    pub theme: TerminalTheme,
    pub theme_name: Option<String>,
}

/// Parses Ghostty's `key = value` format. Later lines win, as in Ghostty.
pub fn parse_ghostty(text: &str) -> GhosttyConfig {
    let mut cfg = GhosttyConfig::default();
    let t = &mut cfg.theme;
    for line in text.lines() {
        let line = line.trim();
        if line.is_empty() || line.starts_with('#') {
            continue;
        }
        let Some((key, value)) = line.split_once('=') else {
            continue;
        };
        let key = key.trim();
        let value = value.trim();
        match key {
            "foreground" => t.foreground = Rgb::parse(value).or(t.foreground),
            "background" => t.background = Rgb::parse(value).or(t.background),
            "cursor-color" => t.cursor = Rgb::parse(value).or(t.cursor),
            "cursor-text" => t.cursor_text = Rgb::parse(value).or(t.cursor_text),
            "selection-foreground" => {
                t.selection_foreground = Rgb::parse(value).or(t.selection_foreground)
            }
            "selection-background" => {
                t.selection_background = Rgb::parse(value).or(t.selection_background)
            }
            "palette" => {
                if let Some((idx, color)) = value.split_once('=') {
                    if let (Ok(i), Some(c)) = (idx.trim().parse::<usize>(), Rgb::parse(color)) {
                        if i < 16 {
                            t.palette[i] = Some(c);
                        }
                    }
                }
            }
            "font-family" => {
                // Ghostty repeats font-family for fallbacks; an empty value
                // resets the list. The first entry is the primary font.
                let fam = unquote(value);
                if fam.is_empty() {
                    t.font_family = None;
                } else if t.font_family.is_none() {
                    t.font_family = Some(fam.to_string());
                }
            }
            "font-size" => t.font_size = parse_size(value).or(t.font_size),
            "theme" => {
                let name = ghostty_theme_choice(unquote(value));
                cfg.theme_name = (!name.is_empty()).then(|| name.to_string());
            }
            _ => {}
        }
    }
    cfg
}

/// Picks the dark theme from Ghostty's `light:A,dark:B` form; Studio is dark.
fn ghostty_theme_choice(value: &str) -> &str {
    if value.contains(':') && value.contains(',') {
        let mut fallback = "";
        for part in value.split(',') {
            if let Some((mode, name)) = part.split_once(':') {
                if mode.trim() == "dark" {
                    return name.trim();
                }
                if fallback.is_empty() {
                    fallback = name.trim();
                }
            }
        }
        return fallback;
    }
    value.trim()
}

/// Finds a Ghostty theme file: an absolute path is used as is, otherwise the
/// first `<dir>/<name>` that exists.
pub fn find_ghostty_theme(name: &str, dirs: &[PathBuf]) -> Option<PathBuf> {
    let as_path = Path::new(name);
    if as_path.is_absolute() {
        return as_path.is_file().then(|| as_path.to_path_buf());
    }
    if name.contains('/') || name.contains("..") {
        return None;
    }
    dirs.iter().map(|d| d.join(name)).find(|p| p.is_file())
}

/// Loads a Ghostty config, applying its theme underneath its own keys (in
/// Ghostty, explicit keys override the theme wherever they appear).
pub fn load_ghostty(text: &str, theme_dirs: &[PathBuf]) -> TerminalTheme {
    let cfg = parse_ghostty(text);
    let theme = cfg
        .theme_name
        .as_deref()
        .and_then(|n| find_ghostty_theme(n, theme_dirs))
        .and_then(|p| fs::read_to_string(p).ok())
        .map(|t| parse_ghostty(&t).theme)
        .unwrap_or_default();
    cfg.theme.over(theme)
}

/// Parses kitty's `key value` format.
pub fn parse_kitty(text: &str) -> TerminalTheme {
    let mut t = TerminalTheme::default();
    for line in text.lines() {
        let line = line.trim();
        if line.is_empty() || line.starts_with('#') {
            continue;
        }
        let (key, value) = match line.split_once(char::is_whitespace) {
            Some((k, v)) => (k, v.trim()),
            None => continue,
        };
        match key {
            "foreground" => t.foreground = Rgb::parse(value).or(t.foreground),
            "background" => t.background = Rgb::parse(value).or(t.background),
            "cursor" => t.cursor = Rgb::parse(value).or(t.cursor),
            "cursor_text_color" => t.cursor_text = Rgb::parse(value).or(t.cursor_text),
            "selection_foreground" => {
                t.selection_foreground = Rgb::parse(value).or(t.selection_foreground)
            }
            "selection_background" => {
                t.selection_background = Rgb::parse(value).or(t.selection_background)
            }
            "font_family" => {
                if let Some(fam) = kitty_font_family(value) {
                    t.font_family = Some(fam);
                }
            }
            "font_size" => t.font_size = parse_size(value).or(t.font_size),
            _ => {
                if let Some(i) = key
                    .strip_prefix("color")
                    .and_then(|n| n.parse::<usize>().ok())
                {
                    if i < 16 {
                        if let Some(c) = Rgb::parse(value) {
                            t.palette[i] = Some(c);
                        }
                    }
                }
            }
        }
    }
    t
}

/// kitty accepts a plain name or `family='Name' postscript_name=...`.
fn kitty_font_family(value: &str) -> Option<String> {
    let value = value.trim();
    if let Some(rest) = value.strip_prefix("family=") {
        let fam = match rest.chars().next() {
            Some(q @ ('\'' | '"')) => rest[1..].split(q).next().unwrap_or(""),
            _ => rest.split_whitespace().next().unwrap_or(""),
        };
        return (!fam.is_empty()).then(|| fam.to_string());
    }
    let fam = unquote(value);
    (!fam.is_empty() && fam != "monospace" && fam != "auto").then(|| fam.to_string())
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum TerminalSource {
    Ghostty,
    Kitty,
    #[serde(rename = "builtin")]
    BuiltIn,
}

impl TerminalSource {
    pub const ALL: [TerminalSource; 3] = [
        TerminalSource::Ghostty,
        TerminalSource::Kitty,
        TerminalSource::BuiltIn,
    ];

    pub fn label(self) -> &'static str {
        match self {
            TerminalSource::Ghostty => "Ghostty",
            TerminalSource::Kitty => "kitty",
            TerminalSource::BuiltIn => "Built-in",
        }
    }
}

/// The user's choices from Settings, saved in the client's native.toml.
#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
pub struct TerminalSettings {
    /// `None` means "whichever config is found".
    #[serde(default)]
    pub source: Option<TerminalSource>,
    #[serde(default)]
    pub foreground: Option<String>,
    #[serde(default)]
    pub font_family: Option<String>,
    #[serde(default)]
    pub font_size: Option<f64>,
    /// Use the config's background instead of Studio's.
    #[serde(default)]
    pub use_terminal_background: bool,
}

/// Where to look for terminal configs. Env overrides exist so tests and
/// screenshots can point at fixtures instead of the real `~/.config`.
#[derive(Debug, Clone, Default)]
pub struct ConfigLocations {
    pub ghostty_config: Option<PathBuf>,
    pub ghostty_theme_dirs: Vec<PathBuf>,
    pub kitty_config: Option<PathBuf>,
}

fn env_path(key: &str) -> Option<PathBuf> {
    std::env::var_os(key)
        .filter(|v| !v.is_empty())
        .map(PathBuf::from)
}

impl ConfigLocations {
    /// Ghostty: `$KANBAN_NATIVE_GHOSTTY_CONFIG`, else
    /// `$XDG_CONFIG_HOME/ghostty/config` (or `config.ghostty`). Themes:
    /// `$KANBAN_NATIVE_GHOSTTY_THEMES`, the user's themes dir, then the
    /// install's `share/ghostty/themes`. kitty: `$KANBAN_NATIVE_KITTY_CONFIG`,
    /// `$KITTY_CONFIG_DIRECTORY/kitty.conf`, else `~/.config/kitty/kitty.conf`.
    pub fn from_env() -> Self {
        let config_dir = dirs::config_dir().unwrap_or_else(|| PathBuf::from("."));
        let ghostty_dir = config_dir.join("ghostty");
        let ghostty_config = env_path("KANBAN_NATIVE_GHOSTTY_CONFIG").or_else(|| {
            ["config", "config.ghostty"]
                .iter()
                .map(|n| ghostty_dir.join(n))
                .find(|p| p.is_file())
        });

        let mut theme_dirs = Vec::new();
        if let Some(d) = env_path("KANBAN_NATIVE_GHOSTTY_THEMES") {
            theme_dirs.push(d);
        }
        theme_dirs.push(ghostty_dir.join("themes"));
        if let Some(res) = env_path("GHOSTTY_RESOURCES_DIR") {
            theme_dirs.push(res.join("themes"));
        }
        if let Some(path) = std::env::var_os("PATH") {
            for dir in std::env::split_paths(&path) {
                let exe = dir.join("ghostty");
                if exe.is_file() {
                    let real = fs::canonicalize(&exe).unwrap_or(exe);
                    if let Some(prefix) = real.parent().and_then(Path::parent) {
                        theme_dirs.push(prefix.join("share/ghostty/themes"));
                    }
                }
            }
        }
        let data_dirs = std::env::var("XDG_DATA_DIRS")
            .unwrap_or_else(|_| "/usr/local/share:/usr/share".to_string());
        for d in data_dirs.split(':').filter(|d| !d.is_empty()) {
            theme_dirs.push(Path::new(d).join("ghostty/themes"));
        }

        let kitty_config = env_path("KANBAN_NATIVE_KITTY_CONFIG")
            .or_else(|| env_path("KITTY_CONFIG_DIRECTORY").map(|d| d.join("kitty.conf")))
            .or_else(|| Some(config_dir.join("kitty").join("kitty.conf")))
            .filter(|p| p.is_file());

        ConfigLocations {
            ghostty_config,
            ghostty_theme_dirs: theme_dirs,
            kitty_config,
        }
    }

    pub fn available(&self, source: TerminalSource) -> bool {
        match source {
            TerminalSource::Ghostty => self.ghostty_config.is_some(),
            TerminalSource::Kitty => self.kitty_config.is_some(),
            TerminalSource::BuiltIn => true,
        }
    }

    pub fn path_for(&self, source: TerminalSource) -> Option<&Path> {
        match source {
            TerminalSource::Ghostty => self.ghostty_config.as_deref(),
            TerminalSource::Kitty => self.kitty_config.as_deref(),
            TerminalSource::BuiltIn => None,
        }
    }

    /// Ghostty if found, else kitty, else built-in.
    pub fn default_source(&self) -> TerminalSource {
        [TerminalSource::Ghostty, TerminalSource::Kitty]
            .into_iter()
            .find(|s| self.available(*s))
            .unwrap_or(TerminalSource::BuiltIn)
    }

    pub fn load(&self, source: TerminalSource) -> TerminalTheme {
        let read = |p: Option<&Path>| p.and_then(|p| fs::read_to_string(p).ok());
        match source {
            TerminalSource::Ghostty => read(self.path_for(source))
                .map(|t| load_ghostty(&t, &self.ghostty_theme_dirs))
                .unwrap_or_default(),
            TerminalSource::Kitty => read(self.path_for(source))
                .map(|t| parse_kitty(&t))
                .unwrap_or_default(),
            TerminalSource::BuiltIn => TerminalTheme::default(),
        }
    }
}

/// Everything a VTE terminal needs, fully resolved.
#[derive(Debug, Clone, PartialEq)]
pub struct ResolvedTerminal {
    pub source: TerminalSource,
    pub foreground: Rgb,
    pub background: Rgb,
    pub cursor: Option<Rgb>,
    pub cursor_text: Option<Rgb>,
    pub selection_foreground: Option<Rgb>,
    pub selection_background: Option<Rgb>,
    pub palette: [Rgb; 16],
    pub font_family: String,
    pub font_size: f64,
}

/// Layers settings overrides over the chosen config over the built-in palette.
pub fn resolve(settings: &TerminalSettings, locations: &ConfigLocations) -> ResolvedTerminal {
    let source = settings
        .source
        .filter(|s| locations.available(*s))
        .unwrap_or_else(|| locations.default_source());
    resolve_theme(settings, source, locations.load(source))
}

pub fn resolve_theme(
    settings: &TerminalSettings,
    source: TerminalSource,
    theme: TerminalTheme,
) -> ResolvedTerminal {
    let mut palette = BUILTIN_PALETTE;
    for (slot, c) in palette.iter_mut().zip(theme.palette) {
        if let Some(c) = c {
            *slot = c;
        }
    }
    let background = if settings.use_terminal_background {
        theme.background.unwrap_or(STUDIO_BACKGROUND)
    } else {
        STUDIO_BACKGROUND
    };
    let font_family = settings
        .font_family
        .as_deref()
        .map(str::trim)
        .filter(|f| !f.is_empty())
        .map(str::to_string)
        .or(theme.font_family)
        .unwrap_or_else(|| BUILTIN_FONT_FAMILY.to_string());
    ResolvedTerminal {
        source,
        foreground: settings
            .foreground
            .as_deref()
            .and_then(Rgb::parse)
            .or(theme.foreground)
            .unwrap_or(BUILTIN_FOREGROUND),
        background,
        cursor: theme.cursor,
        cursor_text: theme.cursor_text,
        selection_foreground: theme.selection_foreground,
        selection_background: theme.selection_background,
        palette,
        font_family,
        font_size: settings
            .font_size
            .filter(|s| s.is_finite() && *s > 0.0)
            .or(theme.font_size)
            .unwrap_or(BUILTIN_FONT_SIZE),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn fixtures() -> PathBuf {
        Path::new(env!("CARGO_MANIFEST_DIR")).join("tests/fixtures/terminal")
    }

    fn fixture(name: &str) -> String {
        fs::read_to_string(fixtures().join(name)).expect("read fixture")
    }

    fn fixture_locations() -> ConfigLocations {
        ConfigLocations {
            ghostty_config: Some(fixtures().join("ghostty/config")),
            ghostty_theme_dirs: vec![
                fixtures().join("no-such-dir"),
                fixtures().join("ghostty/themes"),
            ],
            kitty_config: Some(fixtures().join("kitty/kitty.conf")),
        }
    }

    #[test]
    fn rgb_parses_short_long_and_bare_hex() {
        assert_eq!(Rgb::parse("#F00"), Some(Rgb(255, 0, 0)));
        assert_eq!(Rgb::parse("#ff0000"), Some(Rgb(255, 0, 0)));
        assert_eq!(Rgb::parse("1d1f21"), Some(Rgb(0x1d, 0x1f, 0x21)));
        assert_eq!(Rgb::parse("\"#00ff00\""), Some(Rgb(0, 255, 0)));
        assert_eq!(Rgb::parse("red"), None);
        assert_eq!(Rgb::parse("#12345"), None);
        assert_eq!(Rgb::parse("#ff000g"), None);
        assert_eq!(Rgb(255, 0, 10).to_hex(), "#ff000a");
    }

    #[test]
    fn ghostty_parses_supported_keys_and_ignores_others() {
        let cfg = parse_ghostty(&fixture("ghostty/config"));
        assert_eq!(cfg.theme_name.as_deref(), Some("Fixture Theme"));
        let t = cfg.theme;
        assert_eq!(t.foreground, Some(Rgb(255, 0, 0)));
        assert_eq!(t.cursor, Some(Rgb(255, 0, 0)));
        assert_eq!(t.font_family.as_deref(), Some("JetBrains Mono"));
        assert_eq!(t.font_size, Some(12.0));
        assert_eq!(t.palette[4], Some(Rgb(0x3d, 0x7b, 0xff)));
        // Not set in the config itself: comes from the theme later.
        assert_eq!(t.background, None);
    }

    #[test]
    fn ghostty_theme_resolves_and_explicit_keys_override_it() {
        let loc = fixture_locations();
        let t = load_ghostty(&fixture("ghostty/config"), &loc.ghostty_theme_dirs);
        // From the config, overriding the theme's #dddddd.
        assert_eq!(t.foreground, Some(Rgb(255, 0, 0)));
        // From the theme.
        assert_eq!(t.background, Some(Rgb(0, 0, 0)));
        assert_eq!(t.selection_background, Some(Rgb(0x44, 0x44, 0x44)));
        assert_eq!(t.palette[1], Some(Rgb(0xcc, 0x00, 0x00)));
        // The config's palette entry beats the theme's.
        assert_eq!(t.palette[4], Some(Rgb(0x3d, 0x7b, 0xff)));
        // The theme's font is ignored in favour of the config's.
        assert_eq!(t.font_family.as_deref(), Some("JetBrains Mono"));
    }

    #[test]
    fn ghostty_missing_theme_and_garbage_never_fail() {
        let t = load_ghostty(
            "theme = Does Not Exist\nforeground = nonsense\nfont-size = -3\n= =\nnot a line\nbackground=#010203",
            &fixture_locations().ghostty_theme_dirs,
        );
        assert_eq!(t.foreground, None);
        assert_eq!(t.font_size, None);
        assert_eq!(t.background, Some(Rgb(1, 2, 3)));
    }

    #[test]
    fn ghostty_theme_names_cannot_escape_theme_dirs() {
        let dirs = fixture_locations().ghostty_theme_dirs;
        assert!(find_ghostty_theme("../config", &dirs).is_none());
        assert!(find_ghostty_theme("Fixture Theme", &dirs).is_some());
    }

    #[test]
    fn ghostty_light_dark_theme_picks_dark() {
        let cfg = parse_ghostty("theme = light:Paper,dark:Fixture Theme");
        assert_eq!(cfg.theme_name.as_deref(), Some("Fixture Theme"));
    }

    #[test]
    fn ghostty_font_family_keeps_first_and_empty_resets() {
        let t = parse_ghostty("font-family = A\nfont-family = B\n").theme;
        assert_eq!(t.font_family.as_deref(), Some("A"));
        let t = parse_ghostty("font-family = A\nfont-family = \"\"\nfont-family = C").theme;
        assert_eq!(t.font_family.as_deref(), Some("C"));
    }

    #[test]
    fn kitty_parses_colors_cursor_and_font() {
        let t = parse_kitty(&fixture("kitty/kitty.conf"));
        assert_eq!(t.foreground, Some(Rgb(255, 0, 0)));
        assert_eq!(t.background, Some(Rgb(0x10, 0x10, 0x10)));
        assert_eq!(t.cursor, Some(Rgb(255, 0, 0)));
        assert_eq!(t.palette[0], Some(Rgb(0, 0, 0)));
        assert_eq!(t.palette[15], Some(Rgb(0xff, 0xff, 0xff)));
        assert_eq!(t.selection_foreground, None); // "none"
        assert_eq!(t.font_family.as_deref(), Some("JetBrains Mono"));
        assert_eq!(t.font_size, Some(11.0));
    }

    #[test]
    fn kitty_font_family_forms() {
        assert_eq!(kitty_font_family("Fira Code").as_deref(), Some("Fira Code"));
        assert_eq!(
            kitty_font_family("family=\"Iosevka Term\" style=Light").as_deref(),
            Some("Iosevka Term")
        );
        assert_eq!(kitty_font_family("family=Hack").as_deref(), Some("Hack"));
        assert_eq!(kitty_font_family("monospace"), None);
    }

    #[test]
    fn resolve_defaults_to_ghostty_then_kitty_then_builtin() {
        let mut loc = fixture_locations();
        assert_eq!(loc.default_source(), TerminalSource::Ghostty);
        loc.ghostty_config = None;
        assert_eq!(loc.default_source(), TerminalSource::Kitty);
        loc.kitty_config = None;
        assert_eq!(loc.default_source(), TerminalSource::BuiltIn);

        let r = resolve(&TerminalSettings::default(), &loc);
        assert_eq!(r.foreground, BUILTIN_FOREGROUND);
        assert_eq!(r.palette, BUILTIN_PALETTE);
        assert_eq!(r.font_family, BUILTIN_FONT_FAMILY);
        assert_eq!(r.font_size, BUILTIN_FONT_SIZE);
    }

    #[test]
    fn resolve_keeps_studio_background_unless_asked() {
        let loc = fixture_locations();
        let mut s = TerminalSettings::default();
        let r = resolve(&s, &loc);
        assert_eq!(r.source, TerminalSource::Ghostty);
        assert_eq!(r.foreground, Rgb(255, 0, 0));
        assert_eq!(r.background, STUDIO_BACKGROUND);
        assert_eq!(r.font_family, "JetBrains Mono");
        assert_eq!(r.font_size, 12.0);
        s.use_terminal_background = true;
        assert_eq!(resolve(&s, &loc).background, Rgb(0, 0, 0));
    }

    #[test]
    fn resolve_applies_settings_overrides() {
        let loc = fixture_locations();
        let s = TerminalSettings {
            source: Some(TerminalSource::Kitty),
            foreground: Some("#00ff00".into()),
            font_family: Some("Fira Code".into()),
            font_size: Some(14.5),
            use_terminal_background: true,
        };
        let r = resolve(&s, &loc);
        assert_eq!(r.source, TerminalSource::Kitty);
        assert_eq!(r.foreground, Rgb(0, 255, 0));
        assert_eq!(r.background, Rgb(0x10, 0x10, 0x10));
        assert_eq!(r.font_family, "Fira Code");
        assert_eq!(r.font_size, 14.5);
    }

    #[test]
    fn resolve_falls_back_when_chosen_source_is_missing() {
        let mut loc = fixture_locations();
        loc.kitty_config = None;
        let s = TerminalSettings {
            source: Some(TerminalSource::Kitty),
            ..Default::default()
        };
        assert_eq!(resolve(&s, &loc).source, TerminalSource::Ghostty);
    }

    #[test]
    fn settings_round_trip_through_toml() {
        let s = TerminalSettings {
            source: Some(TerminalSource::BuiltIn),
            foreground: Some("#ff0000".into()),
            font_family: None,
            font_size: Some(12.0),
            use_terminal_background: false,
        };
        let text = toml::to_string(&s).unwrap();
        assert!(text.contains("source = \"builtin\""), "{text}");
        assert_eq!(toml::from_str::<TerminalSettings>(&text).unwrap(), s);
    }
}
