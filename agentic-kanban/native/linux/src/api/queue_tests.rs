#[cfg(test)]
mod tests {
    use crate::api::*;

    #[test]
    fn aggregate_tooltip_keeps_global_limits() {
        let q: QueueSummary = serde_json::from_str(
            r#"{"harness_slots":{"agy":{"limit":0,"usage_status":"limited until 2026-12-21 22:08:00Z (manual)"}}}"#,
        )
        .unwrap();
        let tooltip = QueueSummary::aggregate(1, &[q], None).chip_tooltip();
        assert!(tooltip.contains("agy: limited until 2026-12-21 22:08:00Z (manual)"));
    }

    #[test]
    fn queue_summary_formats_running_stalled_and_idle() {
        let running: QueueSummary = serde_json::from_str(
            r#"{
                "board_id": 1,
                "state": "running",
                "running_workers": 2,
                "waiting_workers": 0,
                "active_workers": 2,
                "slots": 2,
                "ready_count": 7,
                "director_running": true,
                "director_waiting": true
            }"#,
        )
        .expect("parse running queue");
        assert_eq!(running.chip_label(), "● RUNNING 2/2 · QUEUED 7");
        assert_eq!(running.compact_chip_label(), "● 2/2 · Q7");
        assert_eq!(running.chip_css_class(), "queue-running");

        let running_waiting = QueueSummary {
            waiting_workers: 1,
            running_workers: 1,
            ..running.clone()
        };
        assert_eq!(
            running_waiting.chip_label(),
            "● RUNNING 1/2 · 1 WAITING · QUEUED 7"
        );
        assert_eq!(running_waiting.compact_chip_label(), "● 1/2 · Q7");

        let stalled: QueueSummary = serde_json::from_str(
            r#"{
                "board_id": 1,
                "state": "stalled",
                "reason": "director not running",
                "running_workers": 0,
                "slots": 2,
                "ready_count": 9
            }"#,
        )
        .expect("parse stalled queue");
        assert_eq!(
            stalled.chip_label(),
            "● STALLED · director not running · QUEUED 9"
        );
        assert_eq!(stalled.compact_chip_label(), "● STALLED · Q9");
        assert_eq!(stalled.chip_css_class(), "queue-stalled-critical");

        let stalled_worker = QueueSummary {
            state: "stalled".to_string(),
            reason: "fix-auth waiting at prompt (3m)".to_string(),
            running_workers: 1,
            waiting_workers: 1,
            ready_count: 2,
            stalled_session: Some(QueueWorker {
                board_id: 1,
                session_id: 5,
                ticket_id: 42,
                slug: "fix-auth".to_string(),
                title: "Fix auth".to_string(),
                harness: "agy".to_string(),
                activity: "waiting-for-input".to_string(),
                idle_seconds: 185,
            }),
            ..Default::default()
        };
        assert_eq!(stalled_worker.chip_css_class(), "queue-stalled");
        assert!(stalled_worker
            .chip_tooltip()
            .contains("Click to open stalled session"));

        let idle: QueueSummary = serde_json::from_str(
            r#"{
                "board_id": 1,
                "state": "idle",
                "slots": 2,
                "ready_count": 0
            }"#,
        )
        .expect("parse idle queue");
        assert_eq!(idle.chip_label(), "○ IDLE · QUEUED 0");
        assert_eq!(idle.compact_chip_label(), "○ IDLE · Q0");
        assert_eq!(idle.chip_css_class(), "queue-idle");
    }

    #[test]
    fn queue_summary_fallback_counts_two_working_sessions_from_board_states() {
        let b1: BoardState = serde_json::from_str(
            r#"{
                "board": {"id": 10, "name": "agentic-kanban", "repo_path": "/repo", "project_dir": "agentic-kanban"},
                "columns": [
                    {"id": 1, "name": "Ready", "position": 0},
                    {"id": 2, "name": "Doing", "position": 1}
                ],
                "tickets": [
                    {"id": 101, "column_id": 2, "title": "Fix queue", "slug": "fix-queue"},
                    {"id": 102, "column_id": 2, "title": "Switch harness", "slug": "switch-harness"},
                    {"id": 103, "column_id": 1, "title": "Next task", "slug": "next-task"},
                    {"id": 104, "column_id": 2, "title": "Archived", "slug": "archived", "archived_at": 1700000000}
                ],
                "sessions": [
                    {"id": 201, "ticket_id": 101, "status": "working", "activity": "working", "harness": "claude"},
                    {"id": 202, "ticket_id": 102, "status": "working", "activity": "", "harness": "agy"},
                    {"id": 203, "ticket_id": 104, "status": "working", "activity": "working"}
                ]
            }"#,
        )
        .expect("parse board state");
        let dir = DirectorStatus {
            running: true,
            limits: DirectorLimits {
                max_sessions: 2,
                ..Default::default()
            },
            ..Default::default()
        };

        let summary = QueueSummary::from_board_states(1, &[&b1], Some(&dir));
        assert_eq!(summary.state, "running");
        assert_eq!(summary.running_workers, 2);
        assert_eq!(summary.waiting_workers, 0);
        assert_eq!(summary.active_workers, 2);
        assert_eq!(summary.queued(), 1);
        assert_eq!(summary.doing_count, 2);
        assert_eq!(summary.workers.len(), 2);
        assert_eq!(summary.workers[0].board_id, 10);
        assert_eq!(summary.chip_label(), "● RUNNING 2/2 · QUEUED 1");
        assert_eq!(summary.chip_css_class(), "queue-running");
    }

    #[test]
    fn queue_summary_aggregate_combines_monorepo_project_boards() {
        // Root monorepo board has director running but 0 tickets/workers;
        // project board has 2 working sessions and reports director_running=false.
        let root_q = QueueSummary {
            board_id: 1,
            state: "idle".to_string(),
            slots: 2,
            director_running: true,
            director_waiting: true,
            ..Default::default()
        };
        let proj_q = QueueSummary {
            board_id: 30,
            state: "running".to_string(),
            running_workers: 2,
            active_workers: 2,
            slots: 2,
            ready_count: 3,
            doing_count: 2,
            director_running: false,
            workers: vec![
                QueueWorker {
                    board_id: 0,
                    session_id: 11,
                    ticket_id: 101,
                    slug: "t1".to_string(),
                    title: "Ticket 1".to_string(),
                    harness: "claude".to_string(),
                    activity: "working".to_string(),
                    idle_seconds: 0,
                },
                QueueWorker {
                    board_id: 0,
                    session_id: 12,
                    ticket_id: 102,
                    slug: "t2".to_string(),
                    title: "Ticket 2".to_string(),
                    harness: "claude".to_string(),
                    activity: "working".to_string(),
                    idle_seconds: 0,
                },
            ],
            ..Default::default()
        };
        let dir = DirectorStatus {
            running: true,
            limits: DirectorLimits {
                max_sessions: 2,
                ..Default::default()
            },
            ..Default::default()
        };

        let agg = QueueSummary::aggregate(1, &[root_q, proj_q], Some(&dir));
        assert_eq!(agg.state, "running");
        assert_eq!(agg.running_workers, 2);
        assert_eq!(agg.active_workers, 2);
        assert_eq!(agg.queued(), 3);
        assert!(agg.director_running);
        assert!(agg.director_waiting);
        assert_eq!(agg.workers.len(), 2);
        assert_eq!(agg.workers[0].board_id, 30);
        assert_eq!(agg.chip_label(), "● RUNNING 2/2 · QUEUED 3");
    }

    #[test]
    fn queue_summary_prefers_queued_count_over_ready_count() {
        let q: QueueSummary = serde_json::from_str(
            r#"{"state": "idle", "queued_count": 2, "queue_column": "Backlog", "ready_count": 5}"#,
        )
        .expect("parse queue");
        assert_eq!(q.queued(), 2);
        assert_eq!(q.queue_column, "Backlog");
        assert_eq!(q.chip_label(), "○ IDLE · QUEUED 2");
    }
}
