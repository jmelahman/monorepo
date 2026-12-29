use super::input::{
    copy_selection_to_clipboard, is_replay_sentinel_reply, is_zero_pixel_size_report,
};
use super::render::{apply_style, set_container_background};
use super::resize::{ResizeGate, ResizeStep, REPAINT_NUDGE_DELAY, RESIZE_POLL};
use super::PtyTerminalWidget;
use super::DEFAULT_SCROLLBACK_LINES;
use super::{classify_terminal_key, TerminalKeyAction};
use crate::pty_ws::PtyCommand;
use crate::term_theme::{resolve_theme, ResolvedTerminal, TerminalSettings, TerminalSource};
use gtk4::gdk;
use gtk4::gio;
use gtk4::glib;
use gtk4::prelude::*;
use std::cell::{Cell, RefCell};
use std::rc::Rc;
use tokio::runtime::Handle as TokioHandle;
use tokio::sync::mpsc::error::TrySendError;
use vte4::prelude::*;

fn try_send_resize(
    tx: Option<&tokio::sync::mpsc::Sender<PtyCommand>>,
    pending: &RefCell<Option<(u16, u16)>>,
    cols: u16,
    rows: u16,
) {
    let Some(tx) = tx else {
        *pending.borrow_mut() = None;
        return;
    };
    match tx.try_send(PtyCommand::Resize { cols, rows }) {
        Ok(()) | Err(TrySendError::Closed(_)) => {
            *pending.borrow_mut() = None;
        }
        Err(TrySendError::Full(_)) => {
            *pending.borrow_mut() = Some((cols, rows));
        }
    }
}

fn flush_pending_resize(
    tx: Option<&tokio::sync::mpsc::Sender<PtyCommand>>,
    pending: &RefCell<Option<(u16, u16)>>,
) {
    let Some((cols, rows)) = *pending.borrow() else {
        return;
    };
    try_send_resize(tx, pending, cols, rows);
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
        // Use weak refs in closures owned by `terminal` to avoid GObject
        // reference cycles that would leak dropped terminals and scrollback.
        let key_ctrl = gtk4::EventControllerKey::new();
        key_ctrl.set_propagation_phase(gtk4::PropagationPhase::Capture);
        {
            let term_weak = terminal.downgrade();
            key_ctrl.connect_key_pressed(move |_ctrl, key, _keycode, state| {
                let Some(term) = term_weak.upgrade() else {
                    return glib::Propagation::Proceed;
                };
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
            let term_weak = terminal.downgrade();
            copy_action.connect_activate(move |_, _| {
                if let Some(term) = term_weak.upgrade() {
                    copy_selection_to_clipboard(&term);
                    term.grab_focus();
                }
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
            let term_weak = terminal.downgrade();
            paste_action.connect_activate(move |_, _| {
                if let Some(term) = term_weak.upgrade() {
                    term.paste_clipboard();
                    term.grab_focus();
                }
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
            let term_weak = terminal.downgrade();
            context_menu.connect_closed(move |_| {
                let term_weak = term_weak.clone();
                glib::idle_add_local_once(move || {
                    if let Some(t) = term_weak.upgrade() {
                        t.grab_focus();
                    }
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
            let term_weak = terminal.downgrade();
            let popover_weak = context_menu.downgrade();
            let copy_act_weak = copy_action.downgrade();
            right_click.connect_pressed(move |gesture, _n_press, x, y| {
                let (Some(term), Some(popover), Some(copy_act)) = (
                    term_weak.upgrade(),
                    popover_weak.upgrade(),
                    copy_act_weak.upgrade(),
                ) else {
                    return;
                };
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
            cancel_tx: RefCell::new(None),
            pending_resize: RefCell::new(None),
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
                // discipline can echo them as visible garbage.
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
                // the degenerate report.
                if is_zero_pixel_size_report(text) {
                    return;
                }
                if let Some(tx) = w.cmd_tx.borrow().as_ref() {
                    if let Err(TrySendError::Full(_)) =
                        tx.try_send(PtyCommand::Input(text.to_string()))
                    {
                        eprintln!(
                            "agentic-kanban: terminal input queue full; dropped {} byte(s)",
                            text.len()
                        );
                    }
                }
            }
        });

        // Track VTE grid changes (from window resize, sway tiling, GtkPaned
        // drag, or folding the director dock) and send resize control frames
        // once a new (cols, rows) has settled.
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
                ResizeStep::Hold => {
                    let tx = w.cmd_tx.borrow();
                    flush_pending_resize(tx.as_ref(), &w.pending_resize);
                }
                ResizeStep::Send((cols, rows)) => {
                    let tx = w.cmd_tx.borrow();
                    try_send_resize(tx.as_ref(), &w.pending_resize, cols, rows);
                }
                ResizeStep::Repaint { nudge } => {
                    let Some(tx) = w.cmd_tx.borrow().clone() else {
                        return glib::ControlFlow::Continue;
                    };
                    try_send_resize(Some(&tx), &w.pending_resize, nudge.0, nudge.1);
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
                        let tx = w.cmd_tx.borrow();
                        try_send_resize(tx.as_ref(), &w.pending_resize, cols, rows);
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

    /// Re-styles the terminal live (colors, cursor, selection and font).
    pub fn apply_style(&self, style: &ResolvedTerminal) {
        apply_style(&self.terminal, style);
        set_container_background(style.background);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn dropped_terminal_widget_releases_vte_terminal() {
        if std::env::var_os("DISPLAY").is_none() && std::env::var_os("WAYLAND_DISPLAY").is_none() {
            let require_display = std::env::var_os("KANBAN_REQUIRE_DISPLAY")
                .is_some_and(|v| !v.is_empty() && v != "0");
            assert!(
                !require_display,
                "GTK terminal drop test requires a display (KANBAN_REQUIRE_DISPLAY is set)"
            );
            eprintln!(
                "GTK terminal drop test requires a display (run ./native/linux/scripts/test.sh)"
            );
            return;
        }
        gtk4::test_synced(|| {
            let rt = tokio::runtime::Builder::new_current_thread()
                .enable_all()
                .build()
                .unwrap_or_else(|e| panic!("tokio runtime: {e}"));
            let widget = PtyTerminalWidget::new(rt.handle().clone());
            let term_weak = widget.terminal.downgrade();
            let menu_weak = widget.context_menu.downgrade();
            drop(widget);
            let context = glib::MainContext::default();
            while context.iteration(false) {}
            assert!(
                term_weak.upgrade().is_none(),
                "vte4::Terminal leaked after dropping PtyTerminalWidget"
            );
            assert!(
                menu_weak.upgrade().is_none(),
                "PopoverMenu leaked after dropping PtyTerminalWidget"
            );
        });
    }

    #[test]
    fn pending_resize_coalesces_when_channel_full_and_flushes() {
        let (tx, mut rx) = tokio::sync::mpsc::channel(1);
        let pending = RefCell::new(None);
        try_send_resize(Some(&tx), &pending, 80, 24);
        assert_eq!(*pending.borrow(), None);
        // Channel full: newer resizes coalesce into pending_resize.
        try_send_resize(Some(&tx), &pending, 100, 30);
        try_send_resize(Some(&tx), &pending, 120, 40);
        assert_eq!(*pending.borrow(), Some((120, 40)));

        // Drain the first frame, then flush sends the coalesced latest resize.
        assert!(matches!(
            rx.try_recv(),
            Ok(PtyCommand::Resize { cols: 80, rows: 24 })
        ));
        flush_pending_resize(Some(&tx), &pending);
        assert_eq!(*pending.borrow(), None);
        assert!(matches!(
            rx.try_recv(),
            Ok(PtyCommand::Resize {
                cols: 120,
                rows: 40
            })
        ));
    }
}
