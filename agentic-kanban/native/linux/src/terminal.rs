use crate::osc52::{ClipboardWrite, Osc52Scanner};
use crate::pty_ws::{run_pty_websocket, PtyCommand, PtyOutput};
use crate::term_theme::{resolve_theme, ResolvedTerminal, Rgb, TerminalSettings, TerminalSource};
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
/// - `Ctrl+Shift+C` always intercepts as `Copy` (copies when a selection exists).
/// - `Ctrl+Shift+V` always intercepts as `Paste`.
/// - Plain `Ctrl+C` intercepts as `Copy` when `has_selection` is true, and
///   passes through to VTE as `SIGINT` when nothing is selected.
/// - All other key combinations (including bare `Shift` for `Shift+drag`
///   selection bypass) pass through to VTE.
pub fn classify_terminal_key(
    key: gdk::Key,
    state: gdk::ModifierType,
    has_selection: bool,
) -> TerminalKeyAction {
    let mods = state & SIGNIFICANT_MODS;
    let ctrl = gdk::ModifierType::CONTROL_MASK;
    let ctrl_shift = gdk::ModifierType::CONTROL_MASK | gdk::ModifierType::SHIFT_MASK;
    if mods == ctrl_shift {
        match key {
            gdk::Key::C | gdk::Key::c => return TerminalKeyAction::Copy,
            gdk::Key::V | gdk::Key::v => return TerminalKeyAction::Paste,
            _ => {}
        }
    } else if mods == ctrl && has_selection && matches!(key, gdk::Key::C | gdk::Key::c) {
        return TerminalKeyAction::Copy;
    }
    TerminalKeyAction::PassThrough
}

fn copy_selection_to_clipboard(term: &vte4::Terminal) {
    if term.has_selection() {
        term.copy_clipboard_format(vte4::Format::Text);
    }
}

/// A native VTE4 terminal widget bridged to an agentic-kanban PTY WebSocket.
pub struct PtyTerminalWidget {
    container: gtk4::ScrolledWindow,
    terminal: vte4::Terminal,
    context_menu: gtk4::PopoverMenu,
    cmd_tx: RefCell<Option<mpsc::UnboundedSender<PtyCommand>>>,
    connected_path: RefCell<Option<String>>,
    on_closed: RefCell<Option<Rc<dyn Fn()>>>,
    /// Bumped on every connect/disconnect so a previous connection's reader
    /// task can't feed stale output into a freshly reset terminal or fire its
    /// on_closed callback against the new connection.
    generation: Rc<Cell<u64>>,
    /// Expected reply to the sentinel query appended to the replay snapshot.
    /// While set, VTE is still asynchronously parsing replayed history, so
    /// all `commit` output is swallowed instead of being sent to the PTY as
    /// input. The sentinel clears it once the replay has been consumed.
    awaiting_replay: Rc<RefCell<Option<String>>>,
    /// Decides which sampled VTE grid sizes reach the PTY. See
    /// [`ResizeGate`].
    resize_gate: Rc<RefCell<ResizeGate>>,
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

        apply_style(
            &terminal,
            &resolve_theme(
                &TerminalSettings::default(),
                TerminalSource::BuiltIn,
                Default::default(),
            ),
        );

        // Keyboard controller (Capture phase): intercept Ctrl+Shift+C/V and
        // Ctrl+C when text is selected for clipboard copy/paste, while letting
        // plain Ctrl+C without a selection (SIGINT) and Shift (for Shift+drag
        // selection over mouse-reporting TUIs) pass through to VTE.
        let key_ctrl = gtk4::EventControllerKey::new();
        key_ctrl.set_propagation_phase(gtk4::PropagationPhase::Capture);
        {
            let term = terminal.clone();
            key_ctrl.connect_key_pressed(move |_ctrl, key, _keycode, state| {
                match classify_terminal_key(key, state, term.has_selection()) {
                    TerminalKeyAction::Copy => {
                        copy_selection_to_clipboard(&term);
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
        copy_action.set_enabled(false);
        {
            let term = terminal.clone();
            copy_action.connect_activate(move |_, _| {
                copy_selection_to_clipboard(&term);
                term.grab_focus();
            });
        }
        action_group.add_action(&copy_action);

        // Keep the Copy action's enabled state synced with VTE's selection.
        // VTE automatically copies mouse-drag (and Shift+drag) selections to
        // PRIMARY for middle-click paste.
        {
            let copy_act = copy_action.clone();
            terminal.connect_selection_changed(move |term| {
                copy_act.set_enabled(term.has_selection());
            });
        }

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

        // Capture phase ensures right-click opens the context menu before VTE's
        // internal click gesture can extend/clear the selection or forward
        // button-3 to a mouse-reporting TUI.
        let right_click = gtk4::GestureClick::builder()
            .button(gdk::BUTTON_SECONDARY)
            .propagation_phase(gtk4::PropagationPhase::Capture)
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
            .hscrollbar_policy(gtk4::PolicyType::External)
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
            on_closed: RefCell::new(None),
            generation: Rc::new(Cell::new(0)),
            awaiting_replay: Rc::new(RefCell::new(None)),
            resize_gate: Rc::new(RefCell::new(ResizeGate::new((80, 24)))),
            tokio_handle,
        });

        // Forward VTE keyboard input (`commit`) directly to the WebSocket.
        let weak_for_commit = Rc::downgrade(&widget);
        widget.terminal.connect_commit(move |_term, text, _size| {
            if let Some(w) = weak_for_commit.upgrade() {
                // VTE emits terminal query responses through `commit` just
                // like keyboard input, and processes `feed` asynchronously on
                // the frame clock. Drop everything until the sentinel reply at
                // the end of the replayed snapshot arrives, then drop the
                // sentinel itself. Otherwise stale replies to historical
                // queries get injected into the PTY input and the line
                // discipline can echo them as visible garbage. See
                // REGRESSIONS.md: "Native terminal replay must not answer
                // replayed queries".
                let replay = {
                    let awaiting = w.awaiting_replay.borrow();
                    awaiting.as_deref().map(|expected| text == expected)
                };
                if let Some(is_sentinel) = replay {
                    if is_sentinel {
                        w.awaiting_replay.borrow_mut().take();
                    }
                    return;
                }
                // A superseded connection's sentinel can finish after the new
                // replay has already completed; never forward it as input.
                if is_replay_sentinel_reply(text) {
                    return;
                }
                // VTE answers XTWINOPS pixel-size probes (CSI 14 t) from its
                // cell metrics, which stay 0 until the widget is mapped. A
                // folded dock hides the pane but keeps this socket attached,
                // so a TUI probing the window while hidden is told the
                // window is 0x0 pixels — Claude Code in Code Mode reports
                // that as invalid window dimensions. No answer at all is the
                // failure apps already handle with guarded defaults, so drop
                // the degenerate report. See REGRESSIONS.md: "An unmapped
                // VTE answers window-size probes with 0x0".
                if is_zero_pixel_size_report(text) {
                    return;
                }
                if let Some(tx) = w.cmd_tx.borrow().as_ref() {
                    let _ = tx.send(PtyCommand::Input(text.to_string()));
                }
            }
        });

        // Track VTE grid changes (from window resize, sway tiling, GtkPaned
        // drag, or folding the director dock) and send resize control frames
        // once a new (cols, rows) has settled. See REGRESSIONS.md: "A hidden
        // native terminal must repaint its TUI when shown again".
        let weak_for_resize = Rc::downgrade(&widget);
        glib::timeout_add_local(RESIZE_POLL, move || {
            let Some(w) = weak_for_resize.upgrade() else {
                return glib::ControlFlow::Break;
            };
            let cols = w.terminal.column_count().clamp(1, u16::MAX as i64) as u16;
            let rows = w.terminal.row_count().clamp(1, u16::MAX as i64) as u16;
            let mapped =
                w.terminal.is_mapped() && w.terminal.width() > 0 && w.terminal.height() > 0;
            let step = w.resize_gate.borrow_mut().sample(mapped, (cols, rows));
            match step {
                ResizeStep::Hold => {}
                ResizeStep::Send((cols, rows)) => {
                    if let Some(tx) = w.cmd_tx.borrow().as_ref() {
                        let _ = tx.send(PtyCommand::Resize { cols, rows });
                    }
                }
                ResizeStep::Repaint { nudge } => {
                    let Some(tx) = w.cmd_tx.borrow().clone() else {
                        return glib::ControlFlow::Continue;
                    };
                    let _ = tx.send(PtyCommand::Resize {
                        cols: nudge.0,
                        rows: nudge.1,
                    });
                    // The kernel only raises SIGWINCH when the size changes,
                    // and Node only emits 'resize' when the size it reads
                    // differs from the last one, so the real size goes out a
                    // beat later rather than coalescing with the nudge. It
                    // sends whatever size has settled by then.
                    let weak = weak_for_resize.clone();
                    let generation = w.generation.get();
                    glib::timeout_add_local_once(REPAINT_NUDGE_DELAY, move || {
                        let Some(w) = weak.upgrade() else {
                            return;
                        };
                        if w.generation.get() != generation {
                            return;
                        }
                        let (cols, rows) = w.resize_gate.borrow().sent();
                        if let Some(tx) = w.cmd_tx.borrow().as_ref() {
                            let _ = tx.send(PtyCommand::Resize { cols, rows });
                        };
                    });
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

    /// Sets a callback invoked on the GTK main loop when the PTY socket closes
    /// or fails to connect (for example when the server answers 409 because
    /// the agent stopped).
    pub fn set_on_closed(&self, handler: Option<Rc<dyn Fn()>>) {
        *self.on_closed.borrow_mut() = handler;
    }

    /// Connects (or reconnects) the terminal to the given server + WebSocket path.
    /// No-op if already connected to the exact same path.
    pub fn connect(&self, server_base: &str, ws_path: &str) {
        // A socket whose task has ended (the server closed it, or refused
        // it) is reconnected on the next call.
        if self.connected_path.borrow().as_deref() == Some(ws_path)
            && self
                .cmd_tx
                .borrow()
                .as_ref()
                .is_some_and(|tx| !tx.is_closed())
        {
            return;
        }
        self.disconnect();
        let generation = self.generation.get().wrapping_add(1);
        self.generation.set(generation);
        self.terminal.reset(true, true);

        let cols = self.terminal.column_count().clamp(1, u16::MAX as i64) as u16;
        let rows = self.terminal.row_count().clamp(1, u16::MAX as i64) as u16;
        let init_cols = if cols > 1 { cols } else { 80 };
        let init_rows = if rows > 1 { rows } else { 24 };
        self.resize_gate.borrow_mut().reset((init_cols, init_rows));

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
        let on_closed = self.on_closed.borrow().clone();
        let generation_cell = self.generation.clone();
        let awaiting_replay = self.awaiting_replay.clone();
        glib::MainContext::default().spawn_local(async move {
            // Only live output is scanned: a replay must not re-copy whatever
            // the session copied before this connection.
            let mut osc52 = Osc52Scanner::new();
            while let Some(msg) = out_rx.recv().await {
                if generation_cell.get() != generation {
                    break;
                }
                match msg {
                    PtyOutput::Replay(mut bytes) => {
                        let param = replay_sentinel_param(generation);
                        *awaiting_replay.borrow_mut() = Some(replay_sentinel_reply(param));
                        // A trailing partial escape sequence in the raw ring
                        // snapshot would swallow a bare sentinel; CAN cancels
                        // any open sequence before the DECRQM query.
                        bytes.extend_from_slice(replay_sentinel_query(param).as_bytes());
                        term_clone.feed(&bytes);
                        // Failsafe: if this VTE build never answers the
                        // sentinel (or a payload swallows it), the gate must
                        // not swallow keyboard input and live query replies
                        // forever. VTE parses the replay and flushes replies
                        // within a couple of frame ticks, so a gate still
                        // holding after 750ms is stuck, not busy.
                        let gen_cell = generation_cell.clone();
                        let awaiting_cell = awaiting_replay.clone();
                        let expected = replay_sentinel_reply(param);
                        glib::timeout_add_local_once(Duration::from_millis(750), move || {
                            if gen_cell.get() != generation {
                                return;
                            }
                            let mut awaiting = awaiting_cell.borrow_mut();
                            if awaiting.as_deref() == Some(&expected) {
                                awaiting.take();
                            }
                        });
                    }
                    PtyOutput::Data(bytes) => {
                        for write in osc52.feed(&bytes) {
                            apply_clipboard_write(&term_clone, &write);
                        }
                        term_clone.feed(&bytes);
                    }
                    PtyOutput::Closed(reason) => {
                        let notice = format!("\r\n[{reason}]\r\n");
                        term_clone.feed(notice.as_bytes());
                        if let Some(handler) = on_closed {
                            handler();
                        }
                        break;
                    }
                }
            }
        });
    }

    /// Re-styles the terminal live (colors, cursor, selection and font).
    pub fn apply_style(&self, style: &ResolvedTerminal) {
        apply_style(&self.terminal, style);
        set_container_background(style.background);
    }

    pub fn disconnect(&self) {
        self.generation.set(self.generation.get().wrapping_add(1));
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

/// Puts text a program copied with OSC 52 on the desktop clipboard, which VTE
/// won't do. See REGRESSIONS.md: "VTE drops OSC 52, the only way a session
/// can copy".
fn apply_clipboard_write(term: &vte4::Terminal, write: &ClipboardWrite) {
    if write.clipboard {
        term.clipboard().set_text(&write.text);
    }
    if write.primary {
        term.primary_clipboard().set_text(&write.text);
    }
}

fn rgba(c: Rgb) -> gdk::RGBA {
    gdk::RGBA::new(
        f32::from(c.0) / 255.0,
        f32::from(c.1) / 255.0,
        f32::from(c.2) / 255.0,
        1.0,
    )
}

thread_local! {
    static BACKGROUND_CSS: RefCell<Option<(gtk4::CssProvider, String)>> = const { RefCell::new(None) };
}

/// Keeps the padded container around the VTE grid the same color as the
/// terminal background, overriding the Studio stylesheet's black.
fn set_container_background(bg: Rgb) {
    let Some(display) = gdk::Display::default() else {
        return;
    };
    let hex = bg.to_hex();
    BACKGROUND_CSS.with(|cell| {
        let mut slot = cell.borrow_mut();
        let (provider, last_hex) = slot.get_or_insert_with(|| {
            let p = gtk4::CssProvider::new();
            gtk4::style_context_add_provider_for_display(
                &display,
                &p,
                gtk4::STYLE_PROVIDER_PRIORITY_APPLICATION + 1,
            );
            (p, String::new())
        });
        if *last_hex != hex {
            provider.load_from_string(&format!(
                ".pty-terminal, .pty-terminal-director, .pty-terminal-ticket {{ background-color: {hex}; }}"
            ));
            *last_hex = hex;
        }
    });
}

/// Applies resolved colors and font to a VTE terminal. Unset cursor and
/// selection colors reset to VTE's defaults.
fn apply_style(terminal: &vte4::Terminal, style: &ResolvedTerminal) {
    let fg = rgba(style.foreground);
    let bg = rgba(style.background);
    let palette: Vec<gdk::RGBA> = style.palette.iter().map(|c| rgba(*c)).collect();
    let refs: Vec<&gdk::RGBA> = palette.iter().collect();
    terminal.set_colors(Some(&fg), Some(&bg), &refs);
    terminal.set_color_cursor(style.cursor.map(rgba).as_ref());
    terminal.set_color_cursor_foreground(style.cursor_text.map(rgba).as_ref());
    terminal.set_color_highlight(style.selection_background.map(rgba).as_ref());
    terminal.set_color_highlight_foreground(style.selection_foreground.map(rgba).as_ref());

    let mut font = pango::FontDescription::new();
    font.set_family(&style.font_family);
    font.set_size((style.font_size * f64::from(pango::SCALE)).round() as i32);
    terminal.set_font(Some(&font));
}

/// How often the VTE grid size is sampled.
const RESIZE_POLL: Duration = Duration::from_millis(100);

/// Gap between the one-row nudge and the real size in a forced repaint.
const REPAINT_NUDGE_DELAY: Duration = Duration::from_millis(150);

/// What the resize poll should send to the PTY after one grid sample.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum ResizeStep {
    /// Nothing to send.
    Hold,
    /// Send this size.
    Send((u16, u16)),
    /// The grid is back at the size the PTY already has, but the pane was
    /// hidden, so VTE has rewrapped the screen locally without the TUI
    /// knowing. Send `nudge` and then the settled size so the TUI repaints
    /// all of it.
    Repaint { nudge: (u16, u16) },
}

/// Filters VTE grid samples before they become PTY resizes.
///
/// Folding the director dock hides the pane while its socket stays
/// attached. Unfolding lays the pane out over a few frames as the paned gives
/// the strip's height back, so the grid passes through sizes that last a frame
/// or two. Forwarding those makes Claude Code reflow for a size that is gone at
/// once, and VTE rewraps its own grid along the way, so the screen ends up
/// garbled until the app restarts. The gate:
///
/// - never sends a size while the terminal is unmapped or has no allocation,
///   or a degenerate grid (under 2x2);
/// - sends a size only once two samples in a row agree, which drops transient
///   layouts;
/// - after the terminal is shown again, forces a repaint even when the settled
///   size equals the one the PTY already has.
#[derive(Debug, Clone)]
struct ResizeGate {
    /// The size the PTY was last told.
    sent: (u16, u16),
    /// The last usable sample, waiting for a second matching one.
    candidate: Option<(u16, u16)>,
    /// Whether the terminal was mapped at the previous sample.
    mapped: bool,
    /// Set when the terminal is hidden; cleared once the shown pane settles.
    repaint_pending: bool,
}

impl ResizeGate {
    fn new(size: (u16, u16)) -> Self {
        Self {
            sent: size,
            candidate: None,
            mapped: false,
            repaint_pending: false,
        }
    }

    /// A fresh connection told the server `size` and replays the screen, so
    /// there is nothing to repaint.
    fn reset(&mut self, size: (u16, u16)) {
        self.sent = size;
        self.candidate = None;
        self.repaint_pending = false;
    }

    fn sent(&self) -> (u16, u16) {
        self.sent
    }

    fn sample(&mut self, mapped: bool, size: (u16, u16)) -> ResizeStep {
        let was_mapped = std::mem::replace(&mut self.mapped, mapped);
        if !mapped {
            if was_mapped {
                self.repaint_pending = true;
            }
            self.candidate = None;
            return ResizeStep::Hold;
        }
        if size.0 < 2 || size.1 < 2 {
            self.candidate = None;
            return ResizeStep::Hold;
        }
        if self.candidate != Some(size) {
            self.candidate = Some(size);
            return ResizeStep::Hold;
        }
        if size != self.sent {
            self.sent = size;
            self.repaint_pending = false;
            return ResizeStep::Send(size);
        }
        if self.repaint_pending {
            self.repaint_pending = false;
            let nudge_rows = if size.1 > 2 { size.1 - 1 } else { size.1 + 1 };
            return ResizeStep::Repaint {
                nudge: (size.0, nudge_rows),
            };
        }
        ResizeStep::Hold
    }
}

/// DECRQM parameters reserved for the replay-completion sentinel, well away
/// from the modes real terminal apps query. VTE echoes the queried parameter,
/// so the reply uniquely identifies this connection's sentinel.
const REPLAY_SENTINEL_BASE: u16 = 60_000;
const REPLAY_SENTINEL_SPAN: u64 = 4_000;

fn replay_sentinel_param(generation: u64) -> u16 {
    REPLAY_SENTINEL_BASE + (generation % REPLAY_SENTINEL_SPAN) as u16
}

fn replay_sentinel_query(param: u16) -> String {
    format!("\x18\x1b[?{param}$p")
}

fn replay_sentinel_reply(param: u16) -> String {
    format!("\x1b[?{param};0$y")
}

fn is_replay_sentinel_reply(text: &str) -> bool {
    text.strip_prefix("\x1b[?")
        .and_then(|rest| rest.strip_suffix(";0$y"))
        .and_then(|param| param.parse::<u16>().ok())
        .is_some_and(|param| {
            (REPLAY_SENTINEL_BASE..REPLAY_SENTINEL_BASE + REPLAY_SENTINEL_SPAN as u16)
                .contains(&param)
        })
}

/// True for VTE's XTWINOPS pixel-size reply when its cell metrics are unset
/// (`CSI 4 ; 0 ; 0 t`): the widget is unmapped, so it reports a 0x0 window.
fn is_zero_pixel_size_report(text: &str) -> bool {
    let Some(rest) = text.strip_prefix("\x1b[4;") else {
        return false;
    };
    let Some((height, width)) = rest.split_once(';') else {
        return false;
    };
    let Some(width) = width.strip_suffix('t') else {
        return false;
    };
    height.parse::<u32>() == Ok(0) || width.parse::<u32>() == Ok(0)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn ctrl_shift_c_and_v_trigger_clipboard_actions() {
        let ctrl_shift = gdk::ModifierType::CONTROL_MASK | gdk::ModifierType::SHIFT_MASK;
        for has_selection in [false, true] {
            assert_eq!(
                classify_terminal_key(gdk::Key::C, ctrl_shift, has_selection),
                TerminalKeyAction::Copy
            );
            assert_eq!(
                classify_terminal_key(gdk::Key::c, ctrl_shift, has_selection),
                TerminalKeyAction::Copy
            );
            assert_eq!(
                classify_terminal_key(gdk::Key::V, ctrl_shift, has_selection),
                TerminalKeyAction::Paste
            );
            assert_eq!(
                classify_terminal_key(gdk::Key::v, ctrl_shift, has_selection),
                TerminalKeyAction::Paste
            );
        }
    }

    #[test]
    fn ctrl_c_copies_when_selection_exists_and_sends_sigint_otherwise() {
        let ctrl = gdk::ModifierType::CONTROL_MASK;
        assert_eq!(
            classify_terminal_key(gdk::Key::c, ctrl, true),
            TerminalKeyAction::Copy
        );
        assert_eq!(
            classify_terminal_key(gdk::Key::C, ctrl, true),
            TerminalKeyAction::Copy
        );
        assert_eq!(
            classify_terminal_key(gdk::Key::c, ctrl, false),
            TerminalKeyAction::PassThrough
        );
        assert_eq!(
            classify_terminal_key(gdk::Key::C, ctrl, false),
            TerminalKeyAction::PassThrough
        );
        // Plain Ctrl+V always passes through regardless of selection.
        assert_eq!(
            classify_terminal_key(gdk::Key::v, ctrl, true),
            TerminalKeyAction::PassThrough
        );
        assert_eq!(
            classify_terminal_key(gdk::Key::v, ctrl, false),
            TerminalKeyAction::PassThrough
        );
    }

    #[test]
    fn lock_modifiers_do_not_break_copy_and_paste() {
        let ctrl_shift_caps = gdk::ModifierType::CONTROL_MASK
            | gdk::ModifierType::SHIFT_MASK
            | gdk::ModifierType::LOCK_MASK;
        assert_eq!(
            classify_terminal_key(gdk::Key::c, ctrl_shift_caps, false),
            TerminalKeyAction::Copy
        );
        assert_eq!(
            classify_terminal_key(gdk::Key::v, ctrl_shift_caps, false),
            TerminalKeyAction::Paste
        );

        let ctrl_caps = gdk::ModifierType::CONTROL_MASK | gdk::ModifierType::LOCK_MASK;
        assert_eq!(
            classify_terminal_key(gdk::Key::c, ctrl_caps, true),
            TerminalKeyAction::Copy
        );
        assert_eq!(
            classify_terminal_key(gdk::Key::c, ctrl_caps, false),
            TerminalKeyAction::PassThrough
        );
    }

    #[test]
    fn extra_modifiers_or_other_keys_pass_through() {
        let ctrl_shift_alt = gdk::ModifierType::CONTROL_MASK
            | gdk::ModifierType::SHIFT_MASK
            | gdk::ModifierType::ALT_MASK;
        let ctrl_alt = gdk::ModifierType::CONTROL_MASK | gdk::ModifierType::ALT_MASK;
        for has_selection in [false, true] {
            assert_eq!(
                classify_terminal_key(gdk::Key::C, ctrl_shift_alt, has_selection),
                TerminalKeyAction::PassThrough
            );
            assert_eq!(
                classify_terminal_key(gdk::Key::c, ctrl_alt, has_selection),
                TerminalKeyAction::PassThrough
            );
            assert_eq!(
                classify_terminal_key(gdk::Key::C, gdk::ModifierType::SHIFT_MASK, has_selection),
                TerminalKeyAction::PassThrough
            );
            assert_eq!(
                classify_terminal_key(gdk::Key::Shift_L, gdk::ModifierType::empty(), has_selection),
                TerminalKeyAction::PassThrough
            );
            assert_eq!(
                classify_terminal_key(
                    gdk::Key::R,
                    gdk::ModifierType::CONTROL_MASK | gdk::ModifierType::SHIFT_MASK,
                    has_selection
                ),
                TerminalKeyAction::PassThrough
            );
        }
    }

    #[test]
    fn scrollback_is_at_least_ten_thousand_lines() {
        const { assert!(DEFAULT_SCROLLBACK_LINES >= 10_000) };
    }

    #[test]
    fn replay_sentinel_round_trips_through_vte_reply_format() {
        let param = replay_sentinel_param(7);
        assert_eq!(param, 60_007);
        assert_eq!(replay_sentinel_query(param), "\x18\x1b[?60007$p");
        let reply = replay_sentinel_reply(param);
        assert_eq!(reply, "\x1b[?60007;0$y");
        assert!(is_replay_sentinel_reply(&reply));
    }

    #[test]
    fn replay_sentinel_distinguishes_its_range_from_app_queries() {
        assert!(!is_replay_sentinel_reply("\x1b[?2026;4$y"));
        assert!(!is_replay_sentinel_reply("\x1b[?60000;1$y"));
        assert!(!is_replay_sentinel_reply("not a reply"));
        assert!(is_replay_sentinel_reply(&replay_sentinel_reply(60_000)));
        assert!(is_replay_sentinel_reply(&replay_sentinel_reply(63_999)));
        assert!(!is_replay_sentinel_reply(&replay_sentinel_reply(64_000)));
        assert_eq!(replay_sentinel_param(0), 60_000);
        assert_eq!(replay_sentinel_param(4_001), 60_001);
    }

    /// Feeds samples through a gate and collects every non-hold step.
    fn run_gate(gate: &mut ResizeGate, samples: &[(bool, (u16, u16))]) -> Vec<ResizeStep> {
        samples
            .iter()
            .map(|&(mapped, size)| gate.sample(mapped, size))
            .filter(|step| *step != ResizeStep::Hold)
            .collect()
    }

    #[test]
    fn resize_gate_sends_a_size_once_it_settles() {
        let mut gate = ResizeGate::new((80, 24));
        let steps = run_gate(
            &mut gate,
            &[
                (true, (80, 24)),
                (true, (80, 24)),
                (true, (120, 40)),
                (true, (120, 40)),
                (true, (120, 40)),
            ],
        );
        assert_eq!(steps, vec![ResizeStep::Send((120, 40))]);
        assert_eq!(gate.sent(), (120, 40));
    }

    #[test]
    fn resize_gate_drops_transient_sizes_while_a_pane_lays_out() {
        let mut gate = ResizeGate::new((120, 40));
        // An unfolding dock passes through short-lived heights.
        let steps = run_gate(
            &mut gate,
            &[
                (true, (120, 40)),
                (true, (120, 40)),
                (true, (120, 3)),
                (true, (120, 31)),
                (true, (120, 40)),
                (true, (120, 40)),
            ],
        );
        assert!(steps.is_empty(), "{steps:?}");
    }

    #[test]
    fn resize_gate_holds_while_hidden_and_repaints_when_shown_at_the_same_size() {
        // Regression: folding then unfolding the director dock left Claude
        // Code's screen garbled until the app restarted.
        let mut gate = ResizeGate::new((120, 40));
        let steps = run_gate(
            &mut gate,
            &[
                (true, (120, 40)),
                (true, (120, 40)),
                // Folded: unmapped, and the grid may report anything.
                (false, (120, 40)),
                (false, (1, 1)),
                (false, (80, 24)),
                // Unfolded: a transient frame, then the old size settles.
                (true, (120, 12)),
                (true, (120, 40)),
                (true, (120, 40)),
                (true, (120, 40)),
            ],
        );
        assert_eq!(steps, vec![ResizeStep::Repaint { nudge: (120, 39) }]);
        assert_eq!(gate.sent(), (120, 40));
    }

    #[test]
    fn resize_gate_sends_the_new_size_instead_of_a_repaint_when_shown_resized() {
        let mut gate = ResizeGate::new((120, 40));
        let steps = run_gate(
            &mut gate,
            &[
                (true, (120, 40)),
                (true, (120, 40)),
                (false, (120, 40)),
                (true, (120, 30)),
                (true, (120, 30)),
                (true, (120, 30)),
            ],
        );
        assert_eq!(steps, vec![ResizeStep::Send((120, 30))]);
    }

    #[test]
    fn resize_gate_ignores_degenerate_grids_and_the_first_map() {
        let mut gate = ResizeGate::new((80, 24));
        // Starts unmapped: showing it for the first time is not a re-show.
        let steps = run_gate(
            &mut gate,
            &[
                (false, (80, 24)),
                (true, (1, 1)),
                (true, (1, 1)),
                (true, (80, 1)),
                (true, (80, 1)),
                (true, (80, 24)),
                (true, (80, 24)),
            ],
        );
        assert!(steps.is_empty(), "{steps:?}");
    }

    #[test]
    fn resize_gate_reconnect_cancels_a_pending_repaint() {
        let mut gate = ResizeGate::new((120, 40));
        run_gate(
            &mut gate,
            &[(true, (120, 40)), (true, (120, 40)), (false, (120, 40))],
        );
        // A new connection replays the screen at the size it attached with.
        gate.reset((120, 40));
        let steps = run_gate(&mut gate, &[(true, (120, 40)), (true, (120, 40))]);
        assert!(steps.is_empty(), "{steps:?}");
    }

    #[test]
    fn resize_gate_nudge_stays_a_usable_size() {
        let mut gate = ResizeGate::new((40, 2));
        let steps = run_gate(
            &mut gate,
            &[
                (true, (40, 2)),
                (false, (40, 2)),
                (true, (40, 2)),
                (true, (40, 2)),
            ],
        );
        assert_eq!(steps, vec![ResizeStep::Repaint { nudge: (40, 3) }]);
    }

    #[test]
    fn zero_pixel_size_reports_are_recognized_and_real_sizes_pass() {
        // VTE emits exactly this while its widget is unmapped.
        assert!(is_zero_pixel_size_report("\x1b[4;0;0t"));
        // A zero on either axis is degenerate.
        assert!(is_zero_pixel_size_report("\x1b[4;0;720t"));
        assert!(is_zero_pixel_size_report("\x1b[4;480;0t"));
        // Real dimensions forward.
        assert!(!is_zero_pixel_size_report("\x1b[4;480;720t"));
        assert!(!is_zero_pixel_size_report("\x1b[4;1020;621t"));
        // Cell-size reports and other replies are untouched.
        assert!(!is_zero_pixel_size_report("\x1b[8;40;120t"));
        assert!(!is_zero_pixel_size_report("\x1b[?60001;0$y"));
        assert!(!is_zero_pixel_size_report("plain input"));
        assert!(!is_zero_pixel_size_report("\x1b[4;480;720"));
    }
}
