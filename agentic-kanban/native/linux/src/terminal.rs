use crate::pty_ws::{run_pty_websocket, PtyCommand, PtyOutput};
use gtk4::gdk;
use gtk4::gio;
use gtk4::glib;
use gtk4::pango;
use gtk4::prelude::*;
use std::cell::{Cell, RefCell};
use std::rc::Rc;
use std::time::Duration;
use tokio::runtime::Handle as TokioHandle;
use tokio::sync::mpsc;
use vte4::prelude::*;

/// Scrollback capacity for native VTE terminals (20,000 lines, comfortably above 10,000+).
pub const DEFAULT_SCROLLBACK_LINES: i64 = 20_000;

/// Modifiers considered significant when matching terminal clipboard shortcuts.
/// Lock keys (CapsLock, NumLock, ScrollLock) are intentionally excluded.
const SIGNIFICANT_MODS: gdk::ModifierType = gdk::ModifierType::CONTROL_MASK
    .union(gdk::ModifierType::SHIFT_MASK)
    .union(gdk::ModifierType::ALT_MASK)
    .union(gdk::ModifierType::SUPER_MASK)
    .union(gdk::ModifierType::HYPER_MASK)
    .union(gdk::ModifierType::META_MASK);

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum TerminalKeyAction {
    Copy,
    Paste,
    PassThrough,
}

/// Classifies a key press on a VTE terminal.
///
/// Only exact `Ctrl+Shift+C` (Copy) and `Ctrl+Shift+V` (Paste) are intercepted.
/// Plain `Ctrl+C` (SIGINT) and all other key combinations pass through to VTE.
pub fn classify_terminal_key(key: gdk::Key, state: gdk::ModifierType) -> TerminalKeyAction {
    let mods = state & SIGNIFICANT_MODS;
    let ctrl_shift = gdk::ModifierType::CONTROL_MASK | gdk::ModifierType::SHIFT_MASK;
    if mods == ctrl_shift {
        match key {
            gdk::Key::C | gdk::Key::c => return TerminalKeyAction::Copy,
            gdk::Key::V | gdk::Key::v => return TerminalKeyAction::Paste,
            _ => {}
        }
    }
    TerminalKeyAction::PassThrough
}

/// A native VTE4 terminal widget bridged to an agentic-kanban PTY WebSocket.
pub struct PtyTerminalWidget {
    container: gtk4::ScrolledWindow,
    terminal: vte4::Terminal,
    context_menu: gtk4::PopoverMenu,
    cmd_tx: RefCell<Option<mpsc::UnboundedSender<PtyCommand>>>,
    connected_path: RefCell<Option<String>>,
    last_size: Rc<Cell<(u16, u16)>>,
    tokio_handle: TokioHandle,
}

impl PtyTerminalWidget {
    pub fn new(tokio_handle: TokioHandle) -> Rc<Self> {
        let terminal = vte4::Terminal::new();
        terminal.set_hexpand(true);
        terminal.set_vexpand(true);
        terminal.set_scrollback_lines(DEFAULT_SCROLLBACK_LINES);
        terminal.set_scroll_on_output(false);
        terminal.set_scroll_on_keystroke(true);
        terminal.set_bold_is_bright(true);
        terminal.set_cursor_blink_mode(vte4::CursorBlinkMode::System);

        apply_dark_palette(&terminal);
        let font = pango::FontDescription::from_string("Monospace 11");
        terminal.set_font(Some(&font));

        // Keyboard controller (Capture phase): intercept Ctrl+Shift+C/V for
        // clipboard copy/paste while letting plain Ctrl+C (SIGINT) pass through.
        let key_ctrl = gtk4::EventControllerKey::new();
        key_ctrl.set_propagation_phase(gtk4::PropagationPhase::Capture);
        {
            let term = terminal.clone();
            key_ctrl.connect_key_pressed(move |_ctrl, key, _keycode, state| {
                match classify_terminal_key(key, state) {
                    TerminalKeyAction::Copy => {
                        if term.has_selection() {
                            term.copy_clipboard_format(vte4::Format::Text);
                        }
                        glib::Propagation::Stop
                    }
                    TerminalKeyAction::Paste => {
                        term.paste_clipboard();
                        glib::Propagation::Stop
                    }
                    TerminalKeyAction::PassThrough => glib::Propagation::Proceed,
                }
            });
        }
        terminal.add_controller(key_ctrl);

        // Right-click Copy / Paste context menu.
        let action_group = gio::SimpleActionGroup::new();
        let copy_action = gio::SimpleAction::new("copy", None);
        {
            let term = terminal.clone();
            copy_action.connect_activate(move |_, _| {
                if term.has_selection() {
                    term.copy_clipboard_format(vte4::Format::Text);
                }
                term.grab_focus();
            });
        }
        action_group.add_action(&copy_action);

        let paste_action = gio::SimpleAction::new("paste", None);
        {
            let term = terminal.clone();
            paste_action.connect_activate(move |_, _| {
                term.paste_clipboard();
                term.grab_focus();
            });
        }
        action_group.add_action(&paste_action);
        terminal.insert_action_group("term", Some(&action_group));

        let menu = gio::Menu::new();
        menu.append(Some("Copy"), Some("term.copy"));
        menu.append(Some("Paste"), Some("term.paste"));

        let context_menu = gtk4::PopoverMenu::from_model(Some(&menu));
        context_menu.set_parent(&terminal);
        context_menu.set_has_arrow(false);
        context_menu.set_halign(gtk4::Align::Start);
        {
            let term = terminal.clone();
            context_menu.connect_closed(move |_| {
                let t = term.clone();
                glib::idle_add_local_once(move || {
                    t.grab_focus();
                });
            });
        }

        let right_click = gtk4::GestureClick::builder()
            .button(gdk::BUTTON_SECONDARY)
            .build();
        {
            let term = terminal.clone();
            let popover = context_menu.clone();
            let copy_act = copy_action.clone();
            right_click.connect_pressed(move |gesture, _n_press, x, y| {
                copy_act.set_enabled(term.has_selection());
                popover.set_pointing_to(Some(&gdk::Rectangle::new(x as i32, y as i32, 1, 1)));
                gesture.set_state(gtk4::EventSequenceState::Claimed);
                popover.popup();
            });
        }
        terminal.add_controller(right_click);

        let container = gtk4::ScrolledWindow::builder()
            .hexpand(true)
            .vexpand(true)
            .hscrollbar_policy(gtk4::PolicyType::Never)
            .vscrollbar_policy(gtk4::PolicyType::Automatic)
            .child(&terminal)
            .build();
        container.add_css_class("pty-terminal");

        let widget = Rc::new(Self {
            container,
            terminal,
            context_menu,
            cmd_tx: RefCell::new(None),
            connected_path: RefCell::new(None),
            last_size: Rc::new(Cell::new((80, 24))),
            tokio_handle,
        });

        // Forward VTE keyboard input (`commit`) directly to the WebSocket.
        let weak_for_commit = Rc::downgrade(&widget);
        widget.terminal.connect_commit(move |_term, text, _size| {
            if let Some(w) = weak_for_commit.upgrade() {
                if let Some(tx) = w.cmd_tx.borrow().as_ref() {
                    let _ = tx.send(PtyCommand::Input(text.to_string()));
                }
            }
        });

        // Track VTE grid changes (from window resize, sway tiling, or GtkPaned drag)
        // and send resize control frames whenever (cols, rows) changes.
        let weak_for_resize = Rc::downgrade(&widget);
        glib::timeout_add_local(Duration::from_millis(100), move || {
            let Some(w) = weak_for_resize.upgrade() else {
                return glib::ControlFlow::Break;
            };
            let cols = w.terminal.column_count().clamp(1, u16::MAX as i64) as u16;
            let rows = w.terminal.row_count().clamp(1, u16::MAX as i64) as u16;
            if (cols, rows) != w.last_size.get() {
                w.last_size.set((cols, rows));
                if let Some(tx) = w.cmd_tx.borrow().as_ref() {
                    let _ = tx.send(PtyCommand::Resize { cols, rows });
                }
            }
            glib::ControlFlow::Continue
        });

        widget
    }

    pub fn widget(&self) -> &gtk4::ScrolledWindow {
        &self.container
    }

    pub fn focus_deferred(&self) {
        let term = self.terminal.clone();
        glib::idle_add_local_once(move || {
            if term.is_visible() {
                term.grab_focus();
            }
        });
    }

    pub fn current_path(&self) -> Option<String> {
        self.connected_path.borrow().clone()
    }

    /// Connects (or reconnects) the terminal to the given server + WebSocket path.
    /// No-op if already connected to the exact same path.
    pub fn connect(&self, server_base: &str, ws_path: &str) {
        if self.connected_path.borrow().as_deref() == Some(ws_path)
            && self.cmd_tx.borrow().is_some()
        {
            return;
        }
        self.disconnect();
        self.terminal.reset(true, true);

        let cols = self.terminal.column_count().clamp(1, u16::MAX as i64) as u16;
        let rows = self.terminal.row_count().clamp(1, u16::MAX as i64) as u16;
        let init_cols = if cols > 1 { cols } else { 80 };
        let init_rows = if rows > 1 { rows } else { 24 };
        self.last_size.set((init_cols, init_rows));

        let (cmd_tx, cmd_rx) = mpsc::unbounded_channel();
        let (out_tx, mut out_rx) = mpsc::unbounded_channel();

        *self.cmd_tx.borrow_mut() = Some(cmd_tx);
        *self.connected_path.borrow_mut() = Some(ws_path.to_string());

        let base_owned = server_base.to_string();
        let path_owned = ws_path.to_string();
        self.tokio_handle.spawn(async move {
            run_pty_websocket(base_owned, path_owned, init_cols, init_rows, cmd_rx, out_tx).await;
        });

        let term_clone = self.terminal.clone();
        glib::MainContext::default().spawn_local(async move {
            while let Some(msg) = out_rx.recv().await {
                match msg {
                    PtyOutput::Data(bytes) => {
                        term_clone.feed(&bytes);
                    }
                    PtyOutput::Closed(reason) => {
                        let notice = format!("\r\n[{reason}]\r\n");
                        term_clone.feed(notice.as_bytes());
                        break;
                    }
                }
            }
        });
    }

    pub fn disconnect(&self) {
        if let Some(tx) = self.cmd_tx.borrow_mut().take() {
            let _ = tx.send(PtyCommand::Close);
        }
        *self.connected_path.borrow_mut() = None;
    }
}

impl Drop for PtyTerminalWidget {
    fn drop(&mut self) {
        self.disconnect();
        if self.context_menu.parent().is_some() {
            self.context_menu.unparent();
        }
    }
}

fn rgba(hex: &str) -> gdk::RGBA {
    gdk::RGBA::parse(hex).unwrap_or(gdk::RGBA::BLACK)
}

fn apply_dark_palette(terminal: &vte4::Terminal) {
    let fg = rgba("#e6eaf0");
    let bg = rgba("#14161a");
    let palette_colors = [
        rgba("#1e222a"), // black
        rgba("#f26d6d"), // red
        rgba("#5fd38d"), // green
        rgba("#f0b95b"), // yellow
        rgba("#4d9bff"), // blue (cobalt accent)
        rgba("#c792ea"), // magenta
        rgba("#5ccfe6"), // cyan
        rgba("#cdd6e4"), // white
        rgba("#5c6773"), // bright black
        rgba("#ff8585"), // bright red
        rgba("#7ee6a6"), // bright green
        rgba("#ffd07b"), // bright yellow
        rgba("#75b3ff"), // bright blue
        rgba("#d9b3f5"), // bright magenta
        rgba("#82e0f5"), // bright cyan
        rgba("#f4f7fb"), // bright white
    ];
    let refs: Vec<&gdk::RGBA> = palette_colors.iter().collect();
    terminal.set_colors(Some(&fg), Some(&bg), &refs);
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn ctrl_shift_c_and_v_trigger_clipboard_actions() {
        let ctrl_shift = gdk::ModifierType::CONTROL_MASK | gdk::ModifierType::SHIFT_MASK;
        assert_eq!(
            classify_terminal_key(gdk::Key::C, ctrl_shift),
            TerminalKeyAction::Copy
        );
        assert_eq!(
            classify_terminal_key(gdk::Key::c, ctrl_shift),
            TerminalKeyAction::Copy
        );
        assert_eq!(
            classify_terminal_key(gdk::Key::V, ctrl_shift),
            TerminalKeyAction::Paste
        );
        assert_eq!(
            classify_terminal_key(gdk::Key::v, ctrl_shift),
            TerminalKeyAction::Paste
        );
    }

    #[test]
    fn plain_ctrl_c_passes_through_for_sigint() {
        let ctrl = gdk::ModifierType::CONTROL_MASK;
        assert_eq!(
            classify_terminal_key(gdk::Key::c, ctrl),
            TerminalKeyAction::PassThrough
        );
        assert_eq!(
            classify_terminal_key(gdk::Key::C, ctrl),
            TerminalKeyAction::PassThrough
        );
        assert_eq!(
            classify_terminal_key(gdk::Key::v, ctrl),
            TerminalKeyAction::PassThrough
        );
    }

    #[test]
    fn lock_modifiers_do_not_break_ctrl_shift_copy_paste() {
        let with_caps = gdk::ModifierType::CONTROL_MASK
            | gdk::ModifierType::SHIFT_MASK
            | gdk::ModifierType::LOCK_MASK;
        assert_eq!(
            classify_terminal_key(gdk::Key::c, with_caps),
            TerminalKeyAction::Copy
        );
        assert_eq!(
            classify_terminal_key(gdk::Key::v, with_caps),
            TerminalKeyAction::Paste
        );
    }

    #[test]
    fn extra_modifiers_or_other_keys_pass_through() {
        let ctrl_shift_alt = gdk::ModifierType::CONTROL_MASK
            | gdk::ModifierType::SHIFT_MASK
            | gdk::ModifierType::ALT_MASK;
        assert_eq!(
            classify_terminal_key(gdk::Key::C, ctrl_shift_alt),
            TerminalKeyAction::PassThrough
        );
        assert_eq!(
            classify_terminal_key(gdk::Key::C, gdk::ModifierType::SHIFT_MASK),
            TerminalKeyAction::PassThrough
        );
        assert_eq!(
            classify_terminal_key(
                gdk::Key::R,
                gdk::ModifierType::CONTROL_MASK | gdk::ModifierType::SHIFT_MASK
            ),
            TerminalKeyAction::PassThrough
        );
    }

    #[test]
    fn scrollback_is_at_least_ten_thousand_lines() {
        assert!(DEFAULT_SCROLLBACK_LINES >= 10_000);
    }
}
