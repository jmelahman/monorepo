mod input;
mod pty;
mod render;
mod resize;
mod widget;

pub use input::{classify_terminal_key, TerminalKeyAction};

use crate::pty_ws::PtyCommand;
use std::cell::{Cell, RefCell};
use std::rc::Rc;
use tokio::runtime::Handle as TokioHandle;
use tokio::sync::{mpsc, oneshot};

/// Scrollback capacity for native VTE terminals (20,000 lines, comfortably above 10,000+).
pub const DEFAULT_SCROLLBACK_LINES: i64 = 20_000;

/// A native VTE4 terminal widget bridged to an agentic-kanban PTY WebSocket.
pub struct PtyTerminalWidget {
    container: gtk4::ScrolledWindow,
    terminal: vte4::Terminal,
    context_menu: gtk4::PopoverMenu,
    cmd_tx: RefCell<Option<mpsc::Sender<PtyCommand>>>,
    cancel_tx: RefCell<Option<oneshot::Sender<()>>>,
    /// Latest resize that could not be queued while `cmd_tx` was full; retried
    /// on subsequent poll ticks so resizes coalesce instead of disappearing.
    pending_resize: RefCell<Option<(u16, u16)>>,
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
    resize_gate: Rc<RefCell<resize::ResizeGate>>,
    tokio_handle: TokioHandle,
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn scrollback_is_at_least_ten_thousand_lines() {
        const { assert!(DEFAULT_SCROLLBACK_LINES >= 10_000) };
    }
}
