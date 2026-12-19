use std::time::Duration;

/// How often the VTE grid size is sampled.
pub(super) const RESIZE_POLL: Duration = Duration::from_millis(100);

/// Gap between the one-row nudge and the real size in a forced repaint.
pub(super) const REPAINT_NUDGE_DELAY: Duration = Duration::from_millis(150);

/// What the resize poll should send to the PTY after one grid sample.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub(super) enum ResizeStep {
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
pub(super) struct ResizeGate {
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
    pub(super) fn new(size: (u16, u16)) -> Self {
        Self {
            sent: size,
            candidate: None,
            mapped: false,
            repaint_pending: false,
        }
    }

    /// A fresh connection told the server `size` and replays the screen, so
    /// there is nothing to repaint.
    pub(super) fn reset(&mut self, size: (u16, u16)) {
        self.sent = size;
        self.candidate = None;
        self.repaint_pending = false;
    }

    pub(super) fn sent(&self) -> (u16, u16) {
        self.sent
    }

    pub(super) fn sample(&mut self, mapped: bool, size: (u16, u16)) -> ResizeStep {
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

#[cfg(test)]
mod tests {
    use super::*;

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
}
