use crate::osc52::ClipboardWrite;
use gtk4::gdk;
use gtk4::prelude::*;
use vte4::prelude::*;

/// Modifiers considered significant when matching terminal clipboard shortcuts.
/// Lock keys (CapsLock, NumLock, ScrollLock) are intentionally excluded.
pub(super) const SIGNIFICANT_MODS: gdk::ModifierType = gdk::ModifierType::CONTROL_MASK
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

pub(super) fn copy_selection_to_clipboard(term: &vte4::Terminal) {
    if term.has_selection() {
        term.copy_clipboard_format(vte4::Format::Text);
    }
}

/// Puts text a program copied with OSC 52 on the desktop clipboard, which VTE
/// won't do. See REGRESSIONS.md: "VTE drops OSC 52, the only way a session
/// can copy".
pub(super) fn apply_clipboard_write(term: &vte4::Terminal, write: &ClipboardWrite) {
    if write.clipboard {
        term.clipboard().set_text(&write.text);
    }
    if write.primary {
        term.primary_clipboard().set_text(&write.text);
    }
}

/// DECRQM parameters reserved for the replay-completion sentinel, well away
/// from the modes real terminal apps query. VTE echoes the queried parameter,
/// so the reply uniquely identifies this connection's sentinel.
const REPLAY_SENTINEL_BASE: u16 = 60_000;
const REPLAY_SENTINEL_SPAN: u64 = 4_000;

pub(super) fn replay_sentinel_param(generation: u64) -> u16 {
    REPLAY_SENTINEL_BASE + (generation % REPLAY_SENTINEL_SPAN) as u16
}

pub(super) fn replay_sentinel_query(param: u16) -> String {
    format!("\x18\x1b[?{param}$p")
}

pub(super) fn replay_sentinel_reply(param: u16) -> String {
    format!("\x1b[?{param};0$y")
}

pub(super) fn is_replay_sentinel_reply(text: &str) -> bool {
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
pub(super) fn is_zero_pixel_size_report(text: &str) -> bool {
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
