mod actions;
mod build;
mod model;
mod render;

use crate::api::Session;
use crate::ticket_view::{agent_attachable, session_is_live};
use crate::ui::TicketTab;

pub use self::build::build_ticket_pane;
pub use self::model::TicketWidgets;

/// Returns true when a ticket's session already has a live PTY to attach to.
pub fn is_session_attachable(session: Option<&Session>) -> bool {
    session.is_some_and(|s| session_is_live(&s.status))
}

/// Whether the ticket pane should offer a Start Session button: no running
/// agent to attach to, and not currently starting.
pub fn can_start_session(session: Option<&Session>, user_started: bool) -> bool {
    match session {
        None => true,
        Some(sess) => {
            sess.status != "starting"
                && !agent_attachable(&sess.status, &sess.activity, user_started)
        }
    }
}

/// Picks the initial tab when opening a ticket without an explicit tab:
/// Info for waiting tickets or tickets without an active session, Agent
/// when a live worker session is already running.
pub(super) fn default_ticket_tab(is_waiting: bool, session: Option<&Session>) -> TicketTab {
    if is_waiting || !is_session_attachable(session) {
        TicketTab::Info
    } else {
        TicketTab::Agent
    }
}

#[cfg(test)]
mod tests {
    use crate::api::WorkerModels;

    use super::*;

    #[test]
    fn worker_evidence_can_arrive_after_the_model_request() {
        let mut pending: WorkerModels = serde_json::from_str(
            r#"{"harness":"codex","requested_model":"configured","observed_models":[]}"#,
        )
        .expect("parse worker without observations");
        assert_eq!(pending.observed_text(), "Not observed");
        pending.observed_models.push("actual".into());
        assert_eq!(pending.observed_text(), "actual");
        pending.observed_models.push("fallback".into());
        assert_eq!(pending.observed_text(), "actual, fallback (mixed)");
        assert_eq!(pending.requested_model.as_deref(), Some("configured"));
    }

    fn session(status: &str) -> Session {
        Session {
            agent_exit_code: None,
            worktree_cleaned_at: None,
            id: 1,
            ticket_id: 2,
            worktree_path: String::new(),
            branch_name: String::new(),
            status: status.to_string(),
            activity: String::new(),
            harness: None,
            model: None,
            started_at: None,
            pr_number: None,
        }
    }

    #[test]
    fn default_tab_opens_info_without_live_session_and_agent_when_running() {
        assert_eq!(default_ticket_tab(false, None), TicketTab::Info);
        assert_eq!(
            default_ticket_tab(false, Some(&session("stopped"))),
            TicketTab::Info
        );
        assert_eq!(
            default_ticket_tab(false, Some(&session("working"))),
            TicketTab::Agent
        );
        assert_eq!(
            default_ticket_tab(true, Some(&session("working"))),
            TicketTab::Info
        );
    }

    #[test]
    fn can_start_session_offers_start_only_when_no_agent_is_running_or_starting() {
        let mut exited = session("idle");
        exited.activity = "exited".to_string();

        assert!(can_start_session(None, false));
        assert!(can_start_session(Some(&session("stopped")), false));
        assert!(can_start_session(Some(&session("error")), false));
        assert!(can_start_session(Some(&exited), false));
        assert!(!can_start_session(Some(&exited), true));
        assert!(!can_start_session(Some(&session("starting")), false));
        assert!(!can_start_session(Some(&session("working")), false));
        assert!(!can_start_session(Some(&session("idle")), false));
    }
}
