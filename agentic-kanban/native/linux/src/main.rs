mod api;
mod config;
mod protocol;
mod pty_ws;

fn main() {
    let _ = config::AppConfig::load();
}
