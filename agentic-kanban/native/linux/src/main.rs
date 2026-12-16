mod api;
mod config;
mod protocol;
mod pty_ws;
mod term_theme;
mod terminal;
mod theme;
mod ui;
mod vertical_label;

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

fn main() {
    let server_override = parse_server_override();

    let rt = tokio::runtime::Builder::new_multi_thread()
        .enable_all()
        .build()
        .expect("create tokio runtime");
    let handle = rt.handle().clone();

    // A distinct id keeps a second instance (tests, screenshots) from handing
    // off to an already running client.
    let app_id = std::env::var("KANBAN_NATIVE_APP_ID")
        .ok()
        .filter(|id| gio::Application::id_is_valid(id))
        .unwrap_or_else(|| APP_ID.to_string());
    let app = gtk4::Application::builder().application_id(&app_id).build();

    app.connect_startup(|_| {
        theme::install_theme();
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
