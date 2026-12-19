use crate::terminal::PtyTerminalWidget;
use crate::ui::director_prefs::DRIVERS;
use crate::ui::widgets::EXPAND_ICON;
use std::cell::{Cell, RefCell};
use std::rc::Rc;

/// Height of the bottom director pane before the user drags its divider.
pub const DIRECTOR_DEFAULT_HEIGHT: i32 = 320;
/// Smallest height the remembered director pane height is clamped to.
pub const DIRECTOR_MIN_HEIGHT: i32 = 120;
/// Width of the "waiting on you" column beside the director terminal.
pub const NEEDS_YOU_WIDTH: i32 = 380;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum StaffProbe {
    Unchecked,
    Checking,
    Running,
    NotRunning,
    NotFound,
    Unavailable,
}

pub struct StaffPane {
    pub name: String,
    pub button: gtk4::Button,
    pub page: gtk4::Box,
    pub stack: gtk4::Stack,
    pub terminal: Rc<PtyTerminalWidget>,
    pub input_row: gtk4::Box,
    pub entry: gtk4::Entry,
    pub send_btn: gtk4::Button,
    pub placeholder_title: gtk4::Label,
    pub placeholder_desc: gtk4::Label,
    pub probe: Cell<StaffProbe>,
}

pub struct DirectorWidgets {
    /// Full-width bottom pane: header, then terminal beside the inbox.
    pub expanded_pane: gtk4::Box,
    /// Thin full-width bar shown instead of the pane while it is hidden.
    pub folded_strip: gtk4::Box,
    pub strip_btn: gtk4::Button,
    pub strip_state_label: gtk4::Label,
    pub strip_count_label: gtk4::Label,
    pub tabs_box: gtk4::Box,
    pub tab_director_btn: gtk4::Button,
    pub tab_terminal_btn: gtk4::Button,
    pub staff_tabs: RefCell<Vec<Rc<StaffPane>>>,
    pub driver_chip_btn: gtk4::MenuButton,
    pub driver_chip_label: gtk4::Label,
    pub fullscreen_btn: gtk4::Button,
    pub hide_btn: gtk4::Button,
    pub harness_current_label: gtk4::Label,
    pub harness_btns: Vec<gtk4::Button>,
    pub popover_error_label: gtk4::Label,
    pub workers_label: gtk4::Label,
    pub start_btn: gtk4::Button,
    pub stop_btn: gtk4::Button,
    pub needs_you_frame: gtk4::Box,
    pub needs_you_count: gtk4::Label,
    pub needs_you_list: gtk4::Box,
    pub body_stack: gtk4::Stack,
    pub stopped_title: gtk4::Label,
    pub stopped_desc: gtk4::Label,
    pub stopped_btn: gtk4::Button,
    pub terminal: Rc<PtyTerminalWidget>,
    pub shell: Rc<PtyTerminalWidget>,
}

/// Formats the raw director agent identifier into the Studio driver chip label.
pub fn format_driver_chip(agent: &str) -> String {
    let label = match agent.trim().to_ascii_lowercase().as_str() {
        "claude" | "claude-code" => "Claude Code",
        "agy" | "antigravity" | "" => "Antigravity",
        "opencode" | "open-code" => "OpenCode",
        other => return format!("{other} ▾"),
    };
    format!("{label} ▾")
}

/// Returns the `DRIVERS` index matching a director agent identifier.
pub fn selected_driver_index(agent: &str) -> Option<usize> {
    let lower = agent.trim().to_ascii_lowercase();
    let id = match lower.as_str() {
        "claude" | "claude-code" => "claude",
        "agy" | "antigravity" | "" => "agy",
        "opencode" | "open-code" => "opencode",
        other => other,
    };
    DRIVERS.iter().position(|(k, _)| *k == id)
}

/// One-line director state for the pane header and the hidden bar,
/// e.g. `Running · 2 workers`.
pub fn director_state_text(running: bool, busy: bool, workers: usize) -> String {
    let state = match (running, busy) {
        (true, true) => "Stopping…",
        (true, false) => "Running",
        (false, true) => "Starting…",
        (false, false) => "Stopped",
    };
    match workers {
        0 => state.to_string(),
        1 => format!("{state} · 1 worker"),
        n => format!("{state} · {n} workers"),
    }
}

/// Icon name and tooltip for the director fullscreen toggle button.
pub fn director_fullscreen_button(fullscreen: bool) -> (&'static str, &'static str) {
    if fullscreen {
        (
            "window-restore-symbolic",
            "Restore split view (Ctrl+Shift+F)",
        )
    } else {
        (EXPAND_ICON, "Fullscreen the director (Ctrl+Shift+F)")
    }
}

/// Clamps a remembered director height so the pane stays usable and the
/// main section above keeps at least `DIRECTOR_MIN_HEIGHT` too.
pub fn clamp_director_height(height: i32, available: i32) -> i32 {
    let max = (available - DIRECTOR_MIN_HEIGHT).max(DIRECTOR_MIN_HEIGHT);
    height.clamp(DIRECTOR_MIN_HEIGHT, max)
}
