//! The single table of keyboard shortcuts used by the native client.
//!
//! The Settings > Shortcuts tab, the GTK accelerators and the README table all
//! describe the same actions, so a shortcut only needs to be added here (and
//! documented in the README).

/// The modifier and key combination for an action, mirroring the web app's
/// `Binding` shape (`web/src/keys/types.ts`).
#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash)]
pub struct Binding {
    pub ctrl: bool,
    pub alt: bool,
    pub shift: bool,
    pub meta: bool,
    pub key: &'static str,
}

impl Binding {
    pub const fn new(ctrl: bool, alt: bool, shift: bool, meta: bool, key: &'static str) -> Self {
        Self {
            ctrl,
            alt,
            shift,
            meta,
            key,
        }
    }

    /// A binding without Ctrl, Alt, Shift or Meta (a bare letter, for example)
    /// must not fire while the user is typing or inside a terminal.
    pub const fn is_bare(self) -> bool {
        !self.ctrl && !self.alt && !self.shift && !self.meta
    }

    /// Human-readable label, matching the web app's `formatBinding`.
    pub fn label(self) -> String {
        let mut parts = Vec::with_capacity(5);
        if self.ctrl {
            parts.push("Ctrl");
        }
        if self.alt {
            parts.push("Alt");
        }
        if self.shift {
            parts.push("Shift");
        }
        if self.meta {
            parts.push("Meta");
        }
        let key = match self.key {
            "Escape" => "Esc",
            other => other,
        };
        parts.push(key);
        parts.join("+")
    }

    /// GTK accelerator string for `set_accels_for_action`, e.g.
    /// `<Ctrl><Shift>P` or `<Ctrl><Alt>Page_Down`.
    pub fn gtk_accel(self) -> String {
        let mut accel = String::new();
        if self.ctrl {
            accel.push_str("<Ctrl>");
        }
        if self.alt {
            accel.push_str("<Alt>");
        }
        if self.shift {
            accel.push_str("<Shift>");
        }
        if self.meta {
            accel.push_str("<Meta>");
        }
        let key = match self.key {
            "PageDown" => "Page_Down",
            "PageUp" => "Page_Up",
            other => other,
        };
        accel.push_str(key);
        accel
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct ShortcutAction {
    /// Stable id, matching `web/src/keys/registry.ts` where an action exists there.
    pub id: &'static str,
    pub label: &'static str,
    pub group: &'static str,
    pub binding: Binding,
    /// The `win.*` action to activate for accelerator-driven shortcuts, or `None`
    /// for shortcuts with custom handling (command palette, terminal clipboard, Escape).
    pub action: Option<&'static str>,
}

pub const PALETTE_BINDING: Binding = Binding::new(true, false, false, false, "K");

/// Every shortcut the native client advertises, in display order.
pub const ACTIONS: [ShortcutAction; 15] = [
    ShortcutAction {
        id: "tab.next",
        label: "Next tab",
        group: "Session",
        binding: Binding::new(true, true, false, false, "PageDown"),
        action: Some("next-tab"),
    },
    ShortcutAction {
        id: "tab.prev",
        label: "Previous tab",
        group: "Session",
        binding: Binding::new(true, true, false, false, "PageUp"),
        action: Some("prev-tab"),
    },
    ShortcutAction {
        id: "director.fullscreen",
        label: "Toggle director fullscreen",
        group: "Navigation",
        binding: Binding::new(true, false, true, false, "F"),
        action: Some("toggle-director-fullscreen"),
    },
    ShortcutAction {
        id: "director.hide",
        label: "Hide or show the director",
        group: "Navigation",
        binding: Binding::new(true, false, true, false, "D"),
        action: Some("toggle-director"),
    },
    ShortcutAction {
        id: "studio.mainView",
        label: "Maximize or restore the open ticket",
        group: "Navigation",
        binding: Binding::new(true, false, true, false, "B"),
        action: Some("toggle-ticket-size"),
    },
    ShortcutAction {
        id: "studio.closeTicket",
        label: "Close the open ticket",
        group: "Navigation",
        binding: Binding::new(true, false, true, false, "W"),
        action: Some("close-ticket"),
    },
    ShortcutAction {
        id: "app.refresh",
        label: "Refresh everything from the server",
        group: "Navigation",
        binding: Binding::new(true, false, true, false, "R"),
        action: Some("refresh"),
    },
    ShortcutAction {
        id: "app.settings",
        label: "Open Settings",
        group: "Navigation",
        binding: Binding::new(true, false, true, false, "P"),
        action: Some("preferences"),
    },
    ShortcutAction {
        id: "board.search",
        label: "Command palette",
        group: "Navigation",
        binding: PALETTE_BINDING,
        action: None,
    },
    ShortcutAction {
        id: "board.create",
        label: "New board",
        group: "Navigation",
        binding: Binding::new(false, false, false, false, "B"),
        action: Some("new-board"),
    },
    ShortcutAction {
        id: "ticket.create",
        label: "New ticket",
        group: "Ticket",
        binding: Binding::new(false, false, false, false, "N"),
        action: Some("new-ticket"),
    },
    ShortcutAction {
        id: "ticket.archive",
        label: "Archive ticket",
        group: "Ticket",
        binding: Binding::new(false, false, false, false, "A"),
        action: Some("archive-ticket"),
    },
    ShortcutAction {
        id: "studio.escape",
        label: "Close the ticket sidebar or dialog",
        group: "Navigation",
        binding: Binding::new(false, false, false, false, "Escape"),
        action: None,
    },
    ShortcutAction {
        id: "terminal.copy",
        label: "Copy terminal selection",
        group: "Terminal",
        binding: Binding::new(true, false, true, false, "C"),
        action: None,
    },
    ShortcutAction {
        id: "terminal.paste",
        label: "Paste into the terminal",
        group: "Terminal",
        binding: Binding::new(true, false, true, false, "V"),
        action: None,
    },
];

/// Where keyboard focus currently is, as far as bare-letter shortcuts care.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum FocusKind {
    /// Inside a VTE terminal (the director's or a ticket's).
    Terminal,
    /// Inside a text entry or text view.
    TextInput,
    /// Anywhere else.
    Other,
}

/// Classifies focus from whether it is inside a terminal or a text input.
pub fn classify_focus(in_terminal: bool, in_text_input: bool) -> FocusKind {
    if in_terminal {
        FocusKind::Terminal
    } else if in_text_input {
        FocusKind::TextInput
    } else {
        FocusKind::Other
    }
}

/// Bare-key shortcuts are allowed only when focus isn't in a terminal or text
/// input, mirroring the Esc focus guard.
pub fn bare_shortcut_allowed(kind: FocusKind) -> bool {
    kind == FocusKind::Other
}

/// Finds the bare-key action matching a pressed key and its significant
/// modifiers, if any.
pub fn bare_action_for(
    key: &str,
    ctrl: bool,
    alt: bool,
    shift: bool,
    meta: bool,
) -> Option<&'static str> {
    ACTIONS
        .iter()
        .find(|action| {
            action.binding.is_bare()
                && action.binding.key.eq_ignore_ascii_case(key)
                && action.binding.ctrl == ctrl
                && action.binding.alt == alt
                && action.binding.shift == shift
                && action.binding.meta == meta
        })
        .map(|action| action.id)
}

/// The shortcut entry for `id`, if it exists.
pub fn action_by_id(id: &str) -> Option<&'static ShortcutAction> {
    ACTIONS.iter().find(|action| action.id == id)
}

/// Groups actions by their `group` field, preserving table order.
pub fn grouped_actions() -> Vec<(&'static str, Vec<&'static ShortcutAction>)> {
    let mut groups: Vec<(&'static str, Vec<&'static ShortcutAction>)> = Vec::new();
    for action in &ACTIONS {
        match groups.iter_mut().find(|(name, _)| *name == action.group) {
            Some((_, items)) => items.push(action),
            None => groups.push((action.group, vec![action])),
        }
    }
    groups
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::collections::HashSet;

    #[test]
    fn action_ids_are_unique() {
        let mut seen = HashSet::new();
        for action in &ACTIONS {
            assert!(
                seen.insert(action.id),
                "duplicate shortcut id: {}",
                action.id
            );
        }
    }

    #[test]
    fn bindings_are_unique() {
        let mut seen = HashSet::new();
        for action in &ACTIONS {
            assert!(
                seen.insert(action.binding),
                "duplicate binding {} on {}",
                action.binding.label(),
                action.id
            );
        }
    }

    #[test]
    fn web_actions_are_present_with_their_default_bindings() {
        for (id, expected) in [
            ("tab.next", "Ctrl+Alt+PageDown"),
            ("tab.prev", "Ctrl+Alt+PageUp"),
            ("director.fullscreen", "Ctrl+Shift+F"),
            ("director.hide", "Ctrl+Shift+D"),
            ("studio.mainView", "Ctrl+Shift+B"),
            ("studio.closeTicket", "Ctrl+Shift+W"),
            ("app.refresh", "Ctrl+Shift+R"),
            ("app.settings", "Ctrl+Shift+P"),
            ("board.search", "Ctrl+K"),
            ("board.create", "B"),
            ("ticket.create", "N"),
            ("ticket.archive", "A"),
        ] {
            let action = action_by_id(id).unwrap_or_else(|| panic!("missing action {id}"));
            assert_eq!(action.binding.label(), expected, "{id}");
        }
    }

    #[test]
    fn bare_bindings_format_and_gtk_accels() {
        let next = action_by_id("ticket.create").expect("ticket.create");
        assert!(next.binding.is_bare());
        assert_eq!(next.binding.gtk_accel(), "N");

        let next_tab = action_by_id("tab.next").expect("tab.next");
        assert!(!next_tab.binding.is_bare());
        assert_eq!(next_tab.binding.gtk_accel(), "<Ctrl><Alt>Page_Down");

        let escape = action_by_id("studio.escape").expect("studio.escape");
        assert_eq!(escape.binding.label(), "Esc");
    }

    #[test]
    fn bare_keys_match_exact_modifiers_only() {
        assert_eq!(
            bare_action_for("n", false, false, false, false),
            Some("ticket.create")
        );
        assert_eq!(
            bare_action_for("N", false, false, false, false),
            Some("ticket.create")
        );
        assert_eq!(
            bare_action_for("b", false, false, false, false),
            Some("board.create")
        );
        assert_eq!(
            bare_action_for("a", false, false, false, false),
            Some("ticket.archive")
        );
        assert_eq!(bare_action_for("n", true, false, false, false), None);
        assert_eq!(bare_action_for("n", false, false, true, false), None);
        assert_eq!(bare_action_for("x", false, false, false, false), None);
    }

    #[test]
    fn focus_guard_blocks_terminals_and_text_inputs() {
        assert!(bare_shortcut_allowed(classify_focus(false, false)));
        assert!(!bare_shortcut_allowed(classify_focus(true, false)));
        assert!(!bare_shortcut_allowed(classify_focus(false, true)));
        assert!(!bare_shortcut_allowed(classify_focus(true, true)));
    }

    #[test]
    fn grouped_actions_keeps_every_action_once() {
        let total: usize = grouped_actions().iter().map(|(_, items)| items.len()).sum();
        assert_eq!(total, ACTIONS.len());
    }
}
