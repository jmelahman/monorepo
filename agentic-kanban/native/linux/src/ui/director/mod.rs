mod actions;
mod answers;
mod build;
mod model;
mod view;

pub use answers::AnswerState;
pub(in crate::ui) use answers::TicketCard;
pub use build::build_director_pane;
pub use model::{clamp_director_height, DirectorWidgets, StaffProbe, DIRECTOR_DEFAULT_HEIGHT};
pub(in crate::ui) use view::CardPlace;

#[cfg(test)]
mod tests {
    use super::model::{
        director_fullscreen_button, director_state_text, format_driver_chip, selected_driver_index,
        DIRECTOR_MIN_HEIGHT,
    };
    use super::*;

    #[test]
    fn formats_driver_chip_labels() {
        assert_eq!(format_driver_chip("claude"), "Claude Code ▾");
        assert_eq!(format_driver_chip("claude-code"), "Claude Code ▾");
        assert_eq!(format_driver_chip("agy"), "Antigravity ▾");
        assert_eq!(format_driver_chip("antigravity"), "Antigravity ▾");
        assert_eq!(format_driver_chip(""), "Antigravity ▾");
        assert_eq!(format_driver_chip("opencode"), "OpenCode ▾");
        assert_eq!(format_driver_chip("codex"), "codex ▾");
    }

    #[test]
    fn selected_driver_index_matches_claude_agy_and_opencode() {
        assert_eq!(selected_driver_index("claude"), Some(0));
        assert_eq!(selected_driver_index("claude-code"), Some(0));
        assert_eq!(selected_driver_index("agy"), Some(1));
        assert_eq!(selected_driver_index("antigravity"), Some(1));
        assert_eq!(selected_driver_index(""), Some(1));
        assert_eq!(selected_driver_index("opencode"), Some(2));
        assert_eq!(selected_driver_index("unknown"), None);
    }

    #[test]
    fn director_state_text_covers_each_state() {
        assert_eq!(director_state_text(false, false, 0), "Stopped");
        assert_eq!(director_state_text(false, true, 0), "Starting…");
        assert_eq!(director_state_text(true, true, 0), "Stopping…");
        assert_eq!(director_state_text(true, false, 1), "Running · 1 worker");
        assert_eq!(director_state_text(true, false, 3), "Running · 3 workers");
    }

    #[test]
    fn clamp_director_height_keeps_both_sections_usable() {
        assert_eq!(clamp_director_height(320, 900), 320);
        assert_eq!(clamp_director_height(10, 900), DIRECTOR_MIN_HEIGHT);
        assert_eq!(clamp_director_height(5000, 900), 900 - DIRECTOR_MIN_HEIGHT);
        // A window too short for both still yields the minimum, not a panic.
        assert_eq!(clamp_director_height(320, 100), DIRECTOR_MIN_HEIGHT);
    }

    #[test]
    fn director_fullscreen_button_icons_and_tooltips() {
        let (icon, tip) = director_fullscreen_button(false);
        assert_eq!(icon, "window-maximize-symbolic");
        assert!(tip.contains("Ctrl+Shift+F"));

        let (icon, tip) = director_fullscreen_button(true);
        assert_eq!(icon, "window-restore-symbolic");
        assert!(tip.contains("Ctrl+Shift+F"));
    }
}
