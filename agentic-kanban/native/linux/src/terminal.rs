use crate::pty_ws::{run_pty_websocket, PtyCommand, PtyOutput};
use gtk4::gdk;
use gtk4::glib;
use gtk4::pango;
use gtk4::prelude::*;
use std::cell::{Cell, RefCell};
use std::rc::Rc;
use std::time::Duration;
use tokio::runtime::Handle as TokioHandle;
use tokio::sync::mpsc;
use vte4::prelude::*;

/// A native VTE4 terminal widget bridged to an agentic-kanban PTY WebSocket.
pub struct PtyTerminalWidget {
    container: gtk4::ScrolledWindow,
    terminal: vte4::Terminal,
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
        terminal.set_scrollback_lines(10_000);
        terminal.set_scroll_on_output(false);
        terminal.set_scroll_on_keystroke(true);
        terminal.set_bold_is_bright(true);
        terminal.set_cursor_blink_mode(vte4::CursorBlinkMode::System);

        apply_dark_palette(&terminal);
        let font = pango::FontDescription::from_string("Monospace 11");
        terminal.set_font(Some(&font));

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

    pub fn grab_focus(&self) {
        self.terminal.grab_focus();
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
