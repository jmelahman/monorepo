use crate::term_theme::TerminalSettings;
use crate::theme::Accent;
use serde::{Deserialize, Serialize};
use std::fs;
use std::path::{Path, PathBuf};
use url::Url;

pub const SUGGESTED_LOCAL_URL: &str = "http://127.0.0.1:7474";
pub const SUGGESTED_TAILNET_URL: &str = "https://amber.snapper-pride.ts.net:8443";

#[derive(Debug, Clone, Default, Serialize, Deserialize, PartialEq)]
pub struct AppConfig {
    #[serde(default)]
    pub server_url: Option<String>,
    #[serde(default)]
    pub terminal: TerminalSettings,
    #[serde(default)]
    pub accent: Accent,
    /// Height in pixels of the bottom director terminal pane, remembered
    /// across launches after the user drags its divider.
    #[serde(default)]
    pub director_height: Option<i32>,
    /// Width in pixels of the ticket sidebar over the Board view, remembered
    /// across launches after the user drags its divider.
    #[serde(default)]
    pub ticket_sidebar_width: Option<i32>,
    /// Progress thumbnail zoom for the grid, sidebar and filmstrip, from 0
    /// (compact) up; unset is the default size.
    #[serde(default)]
    pub progress_thumb_zoom: Option<u8>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub command_palette_binding: Option<String>,
}

impl AppConfig {
    pub fn config_path() -> PathBuf {
        if let Ok(override_path) = std::env::var("KANBAN_NATIVE_CONFIG") {
            if !override_path.trim().is_empty() {
                return PathBuf::from(override_path);
            }
        }
        let base = dirs::config_dir().unwrap_or_else(|| PathBuf::from("."));
        base.join("agentic-kanban").join("native.toml")
    }

    pub fn load_from(path: &Path) -> Self {
        match fs::read_to_string(path) {
            Ok(raw) => toml::from_str(&raw).unwrap_or_default(),
            Err(_) => Self::default(),
        }
    }

    pub fn load() -> Self {
        Self::load_from(&Self::config_path())
    }

    pub fn save_to(&self, path: &Path) -> Result<(), String> {
        if let Some(parent) = path.parent() {
            fs::create_dir_all(parent).map_err(|e| format!("create config dir: {e}"))?;
        }
        let serialized =
            toml::to_string_pretty(self).map_err(|e| format!("serialize config: {e}"))?;
        fs::write(path, serialized).map_err(|e| format!("write config: {e}"))
    }

    pub fn save(&self) -> Result<(), String> {
        self.save_to(&Self::config_path())
    }
}

/// Validates and normalizes a kanban server base URL.
/// Strips trailing slashes and ensures the scheme is `http` or `https` with a host.
pub fn normalize_server_url(raw: &str) -> Result<String, String> {
    let trimmed = raw.trim();
    if trimmed.is_empty() {
        return Err("Server URL cannot be empty".to_string());
    }
    let parsed = Url::parse(trimmed).map_err(|e| format!("Invalid URL: {e}"))?;
    match parsed.scheme() {
        "http" | "https" => {}
        other => {
            return Err(format!(
                "Unsupported URL scheme '{other}' (use http or https)"
            ))
        }
    }
    if parsed.host_str().is_none() {
        return Err("Server URL must include a host".to_string());
    }
    Ok(trimmed.trim_end_matches('/').to_string())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn normalize_accepts_http_and_https_and_strips_trailing_slash() {
        assert_eq!(
            normalize_server_url("http://127.0.0.1:7474/").unwrap(),
            "http://127.0.0.1:7474"
        );
        assert_eq!(
            normalize_server_url("  https://amber.snapper-pride.ts.net:8443///  ").unwrap(),
            "https://amber.snapper-pride.ts.net:8443"
        );
    }

    #[test]
    fn normalize_rejects_invalid_urls() {
        assert!(normalize_server_url("").is_err());
        assert!(normalize_server_url("not-a-url").is_err());
        assert!(normalize_server_url("ftp://example.com").is_err());
        assert!(normalize_server_url("http://").is_err());
    }

    #[test]
    fn config_round_trip() {
        let dir =
            std::env::temp_dir().join(format!("kanban-native-config-test-{}", std::process::id()));
        let path = dir.join("native.toml");
        let cfg = AppConfig {
            server_url: Some(SUGGESTED_LOCAL_URL.to_string()),
            terminal: TerminalSettings {
                foreground: Some("#ff0000".to_string()),
                ..Default::default()
            },
            accent: Accent::Red,
            director_height: Some(280),
            ticket_sidebar_width: Some(520),
            progress_thumb_zoom: Some(3),
            command_palette_binding: Some("Ctrl+J".into()),
        };
        cfg.save_to(&path).expect("save config");
        let loaded = AppConfig::load_from(&path);
        assert_eq!(loaded, cfg);

        // Existing configs without `accent` default to sky blue.
        let minimal: AppConfig = toml::from_str("director_height = 240\n").unwrap();
        assert_eq!(minimal.accent, Accent::Sky);
        assert_eq!(minimal.progress_thumb_zoom, None);

        let _ = fs::remove_dir_all(&dir);
    }
}
