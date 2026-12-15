mod api;
mod config;
mod protocol;
mod pty_ws;
mod terminal;
mod ui;

use gtk4::gdk;
use gtk4::prelude::*;
use libadwaita as adw;

const APP_ID: &str = "dev.jmelahman.AgenticKanban";

/// Cobalt accent matching the web client's `oklch(70% 0.165 250)` with minimal
/// libadwaita-native styling.
const APP_CSS: &str = r#"
:root {
  --accent-bg-color: #3b82f6;
  --accent-fg-color: #ffffff;
  --accent-color: #4d9bff;
}

.accent-text {
  color: #4d9bff;
}

.status-pill {
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  background-color: alpha(currentColor, 0.10);
}

.accent-pill {
  color: #4d9bff;
  background-color: alpha(#4d9bff, 0.18);
}

.agent-pill {
  font-family: monospace;
  color: alpha(currentColor, 0.85);
  background-color: alpha(currentColor, 0.12);
}

.status-running {
  color: #5fd38d;
  background-color: alpha(#5fd38d, 0.16);
}

.status-paused {
  color: #f0b95b;
  background-color: alpha(#f0b95b, 0.16);
}

.status-stopped {
  color: alpha(currentColor, 0.65);
  background-color: alpha(currentColor, 0.08);
}

.needs-you-section {
  background-color: alpha(#4d9bff, 0.05);
}

.needs-you-card {
  padding: 8px 10px;
  border-radius: 8px;
  background-color: alpha(currentColor, 0.05);
}

.ticket-row {
  padding: 4px 8px;
  border-radius: 6px;
}

.ticket-row-selected {
  background-color: alpha(#4d9bff, 0.22);
}

.pty-terminal {
  background-color: #14161a;
}
"#;

fn parse_server_override() -> Option<String> {
    let args: Vec<String> = std::env::args().collect();
    let mut i = 1;
    while i < args.len() {
        if args[i] == "--server" {
            if let Some(val) = args.get(i + 1) {
                return Some(val.clone());
            }
        } else if let Some(rest) = args[i].strip_prefix("--server=") {
            return Some(rest.to_string());
        }
        i += 1;
    }
    std::env::var("KANBAN_NATIVE_SERVER")
        .ok()
        .filter(|s| !s.trim().is_empty())
}

fn main() {
    let server_override = parse_server_override();

    let rt = tokio::runtime::Builder::new_multi_thread()
        .enable_all()
        .build()
        .expect("create tokio runtime");
    let handle = rt.handle().clone();

    let app = adw::Application::builder().application_id(APP_ID).build();

    app.connect_startup(|_| {
        adw::StyleManager::default().set_color_scheme(adw::ColorScheme::PreferDark);
        if let Some(display) = gdk::Display::default() {
            let provider = gtk4::CssProvider::new();
            provider.load_from_string(APP_CSS);
            gtk4::style_context_add_provider_for_display(
                &display,
                &provider,
                gtk4::STYLE_PROVIDER_PRIORITY_APPLICATION,
            );
        }
    });

    app.connect_activate(move |app| {
        let studio = ui::StudioWindow::build(app, handle.clone(), server_override.clone());
        studio.present();
        // Keep the Rc<StudioWindow> alive until the window is closed.
        std::mem::forget(studio);
    });

    // Pass empty argv to GTK so custom flags like `--server` don't cause GTK
    // to reject unknown options.
    let empty_args: [&str; 0] = [];
    app.run_with_args(&empty_args);
}
