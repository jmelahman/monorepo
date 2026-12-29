use super::input::{
    apply_clipboard_write, replay_sentinel_param, replay_sentinel_query, replay_sentinel_reply,
};
use super::PtyTerminalWidget;
use crate::osc52::Osc52Scanner;
use crate::pty_ws::{
    run_pty_websocket, PtyCommand, PtyOutput, PTY_CMD_CHANNEL_CAPACITY, PTY_OUT_CHANNEL_CAPACITY,
};
use gtk4::glib;
use gtk4::prelude::*;
use std::time::Duration;
use tokio::sync::{mpsc, oneshot};
use vte4::prelude::*;

impl PtyTerminalWidget {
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

        let (cmd_tx, cmd_rx) = mpsc::channel(PTY_CMD_CHANNEL_CAPACITY);
        let (out_tx, mut out_rx) = mpsc::channel(PTY_OUT_CHANNEL_CAPACITY);
        let (cancel_tx, cancel_rx) = oneshot::channel();

        *self.cmd_tx.borrow_mut() = Some(cmd_tx);
        *self.cancel_tx.borrow_mut() = Some(cancel_tx);
        *self.pending_resize.borrow_mut() = None;
        *self.connected_path.borrow_mut() = Some(ws_path.to_string());

        let base_owned = server_base.to_string();
        let path_owned = ws_path.to_string();
        self.tokio_handle.spawn(async move {
            run_pty_websocket(
                base_owned, path_owned, init_cols, init_rows, cmd_rx, out_tx, cancel_rx,
            )
            .await;
        });

        let term_weak = self.terminal.downgrade();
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
                let Some(term_clone) = term_weak.upgrade() else {
                    break;
                };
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

    pub fn disconnect(&self) {
        self.generation.set(self.generation.get().wrapping_add(1));
        if let Some(cancel) = self.cancel_tx.borrow_mut().take() {
            let _ = cancel.send(());
        }
        if let Some(tx) = self.cmd_tx.borrow_mut().take() {
            let _ = tx.try_send(PtyCommand::Close);
        }
        *self.pending_resize.borrow_mut() = None;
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
