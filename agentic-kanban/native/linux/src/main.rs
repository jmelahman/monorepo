mod api;
mod config;
mod harness;
mod osc52;
mod protocol;
mod pty_ws;
mod shortcuts;
mod term_theme;
mod terminal;
mod theme;
mod ticket_view;
mod ui;

use gtk4::gio;
use gtk4::prelude::*;

const APP_ID: &str = "dev.jmelahman.AgenticKanban";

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

fn parse_app_id_override() -> Option<String> {
    let args: Vec<String> = std::env::args().collect();
    let mut i = 1;
    while i < args.len() {
        if args[i] == "--app-id" {
            if let Some(val) = args.get(i + 1) {
                return Some(val.clone());
            }
        } else if let Some(rest) = args[i].strip_prefix("--app-id=") {
            return Some(rest.to_string());
        }
        i += 1;
    }
    std::env::var("KANBAN_NATIVE_APP_ID")
        .ok()
        .filter(|s| !s.trim().is_empty())
}

fn parse_non_unique() -> bool {
    std::env::args().any(|a| a == "--non-unique")
        || matches!(
            std::env::var("KANBAN_NATIVE_NON_UNIQUE").as_deref(),
            Ok("1" | "true" | "TRUE")
        )
}

fn parse_initial_view() -> ui::TopView {
    let args: Vec<String> = std::env::args().collect();
    let mut raw: Option<String> = None;
    let mut i = 1;
    while i < args.len() {
        if args[i] == "--view" {
            if let Some(val) = args.get(i + 1) {
                raw = Some(val.clone());
                break;
            }
        } else if let Some(rest) = args[i].strip_prefix("--view=") {
            raw = Some(rest.to_string());
            break;
        }
        i += 1;
    }
    let val = raw.or_else(|| std::env::var("KANBAN_NATIVE_VIEW").ok());
    match val
        .as_deref()
        .map(str::trim)
        .map(str::to_ascii_lowercase)
        .as_deref()
    {
        Some("progress") => ui::TopView::Progress,
        Some("labs") => ui::TopView::Labs,
        Some("insights") => ui::TopView::Insights,
        Some("research") => ui::TopView::Research,
        _ => ui::TopView::Board,
    }
}

fn main() {
    let server_override = parse_server_override();
    let initial_view = parse_initial_view();
    let app_id = parse_app_id_override()
        .filter(|id| gio::Application::id_is_valid(id))
        .unwrap_or_else(|| APP_ID.to_string());
    let flags = if parse_non_unique() {
        gio::ApplicationFlags::NON_UNIQUE
    } else {
        gio::ApplicationFlags::FLAGS_NONE
    };

    let rt = match tokio::runtime::Builder::new_multi_thread()
        .enable_all()
        .build()
    {
        Ok(rt) => rt,
        Err(err) => {
            eprintln!("failed to create tokio runtime: {err}");
            std::process::exit(1);
        }
    };
    let handle = rt.handle().clone();

    let app = gtk4::Application::builder()
        .application_id(&app_id)
        .flags(flags)
        .build();

    app.connect_startup(|_| {
        theme::install_theme();
    });

    app.connect_activate(move |app| {
        // A second launch of a D-Bus-unique application activates the running
        // primary instance instead of starting a new process. Present the
        // existing window rather than stacking another one. `--non-unique`
        // gives each process its own application, so that path still builds a
        // window per launch.
        let windows = app.windows();
        if let Some(window) = windows.first() {
            window.present();
            return;
        }

        let studio =
            ui::StudioWindow::build(app, handle.clone(), server_override.clone(), initial_view);
        studio.present();
        // Keep the Rc<StudioWindow> alive until the window is closed.
        std::mem::forget(studio);
    });

    // Pass empty argv to GTK so custom flags like `--server` don't cause GTK
    // to reject unknown options.
    let empty_args: [&str; 0] = [];
    app.run_with_args(&empty_args);
}
