#[cfg(test)]
mod tests {
    use crate::api::*;

    #[test]
    fn session_harness_falls_back_to_board_default() {
        let state: BoardState = serde_json::from_str(
            r#"{"board":{"id":1,"name":"b","slug":"b"},"default_harness":"agy",
                "sessions":[{"id":1,"ticket_id":1},{"id":2,"ticket_id":2,"harness":"claude"}]}"#,
        )
        .unwrap();
        assert_eq!(state.session_harness(&state.sessions[0]), Some("agy"));
        assert_eq!(state.session_harness(&state.sessions[1]), Some("claude"));
    }

    #[test]
    fn director_status_defaults_agent_to_agy() {
        let minimal: DirectorStatus =
            serde_json::from_str(r#"{"running":true}"#).expect("parse minimal director status");
        assert!(minimal.running);
        assert_eq!(minimal.agent_label(), "agy");
        assert!(minimal.workers.is_empty());

        let blank_agent: DirectorStatus =
            serde_json::from_str(r#"{"running":false,"agent":"  "}"#).expect("parse blank agent");
        assert_eq!(blank_agent.agent_label(), "agy");
    }

    #[test]
    fn director_status_parses_limits_and_brief() {
        let st: DirectorStatus = serde_json::from_str(
            r#"{"enabled":true,"running":true,"brief":true,
                "limits":{"mode":"operator","max_sessions":4,"max_jobs_per_hour":6,
                          "worker_harness":"claude","forbid":["land"],"allowed_tools":["Read"]}}"#,
        )
        .unwrap();
        assert!(st.enabled && st.brief);
        assert!(st.limits.operator());
        assert_eq!(st.limits.max_sessions, 4);
        assert_eq!(st.limits.worker_harness, "claude");
        assert!(st.limits.may("workers"));
        assert!(!st.limits.may("land"));
    }

    #[test]
    fn settings_patch_sends_only_set_fields() {
        let patch = DirectorSettingsPatch {
            max_sessions: Some(3),
            worker_harness: Some(String::new()),
            ..Default::default()
        };
        assert_eq!(
            serde_json::to_string(&patch).unwrap(),
            r#"{"max_sessions":3,"worker_harness":""}"#
        );
    }

    #[test]
    fn director_status_parses_agent_and_workers() {
        let full: DirectorStatus = serde_json::from_str(
            r#"{
                "running": true,
                "agent": "claude",
                "workers": [
                    {"session_id": 7, "slug": "fix-bug", "title": "Fix bug", "status": "working"}
                ]
            }"#,
        )
        .expect("parse full director status");
        assert_eq!(full.agent_label(), "claude");
        assert_eq!(full.workers.len(), 1);
        assert_eq!(full.workers[0].slug, "fix-bug");
        assert_eq!(full.workers[0].title, "Fix bug");
        assert_eq!(full.workers[0].status, "working");
    }

    #[test]
    fn board_response_parses_staff_names() {
        let board: Board =
            serde_json::from_str(r#"{"id":4,"name":"Repo","staff":["scout","sre"]}"#)
                .expect("parse board with staff");
        assert_eq!(board.id, 4);
        assert_eq!(board.staff, vec!["scout", "sre"]);

        let no_staff: Board =
            serde_json::from_str(r#"{"id":5,"name":"Plain"}"#).expect("parse board without staff");
        assert!(no_staff.staff.is_empty());

        let state: BoardState =
            serde_json::from_str(r#"{"board":{"id":4,"name":"Repo","staff":["scout"]}}"#)
                .expect("parse board state with staff");
        assert_eq!(state.board.staff, vec!["scout"]);
    }

    #[test]
    fn staff_endpoint_paths_match_server_routes() {
        assert_eq!(
            staff_screen_path(4, "scout"),
            "/api/boards/4/staff/scout/screen"
        );
        assert_eq!(staff_log_path(4, "sre"), "/api/boards/4/staff/sre/log");
        assert_eq!(
            staff_send_path(4, "scout"),
            "/api/boards/4/staff/scout/send"
        );
        assert_eq!(staff_ws_path(4, "sre"), "/ws/boards/4/staff/sre");
    }

    #[test]
    fn progress_still_and_lab_job_shapes_parse() {
        let still: ProgressStill = serde_json::from_str(
            r#"{
                "slug": "coast-pass",
                "title": "Coastal cliff pass",
                "index": 2,
                "caption": "coast descent",
                "group": "v12",
                "added": "2026-12-15T20:10:00Z"
            }"#,
        )
        .expect("parse progress still");
        assert_eq!(still.slug, "coast-pass");
        assert_eq!(still.index, 2);
        assert_eq!(still.group, "v12");
        assert_eq!(
            attachment_path(4, "coast-pass", 2),
            "/api/boards/4/files/coast-pass/attachments/2"
        );

        let lab: Lab = serde_json::from_str(
            r#"{
                "name": "sun-lighting",
                "title": "Sun lighting",
                "params": [
                    {"name": "colour_warmth", "label": "Colour warmth", "type": "number", "min": -1, "max": 1, "step": 0.1, "default": 0},
                    {"name": "fog", "type": "bool", "default": true},
                    {"name": "preset", "type": "enum", "options": ["dawn", "noon"], "default": "dawn"}
                ],
                "command": "scripts/look.sh --warmth {colour_warmth}",
                "resource": "gpu",
                "shots": ["out/*.png"]
            }"#,
        )
        .expect("parse lab");
        assert_eq!(lab.name, "sun-lighting");
        assert_eq!(lab.params.len(), 3);
        assert_eq!(lab.params[0].kind, "number");
        assert_eq!(lab.params[2].options, vec!["dawn", "noon"]);

        let job: Job = serde_json::from_str(
            r#"{
                "id": 9,
                "name": "lab:sun-lighting",
                "board_id": 4,
                "session_id": 0,
                "command": "scripts/look.sh",
                "dir": "/tmp/repo",
                "outputs": ["out/coast.png"],
                "state": "succeeded",
                "created_at": "2026-12-15T20:11:00Z"
            }"#,
        )
        .expect("parse job");
        assert!(!job.is_active());
        assert_eq!(job_output_path(job.id, 0), "/api/jobs/9/outputs/0");
    }

    #[test]
    fn research_types_parse() {
        let list: Vec<ResearchReportSummary> = serde_json::from_str(
            r#"[
                {"slug": "rendering-approach", "title": "Rendering approach",
                 "updated_at": "2026-12-17T10:00:00Z", "bytes": 2048},
                {"slug": "physics-engine"}
            ]"#,
        )
        .expect("parse research list");
        assert_eq!(list.len(), 2);
        assert_eq!(list[0].slug, "rendering-approach");
        assert_eq!(list[0].title, "Rendering approach");
        assert_eq!(list[0].updated_at, "2026-12-17T10:00:00Z");
        assert_eq!(list[0].bytes, 2048);
        assert_eq!(list[1].slug, "physics-engine");
        assert_eq!(list[1].title, "");
        assert_eq!(list[1].bytes, 0);

        let report: ResearchReport = serde_json::from_str(
            r##"{"slug": "rendering-approach", "title": "Rendering approach",
                "updated_at": "2026-12-17T10:00:00Z",
                "markdown": "# Rendering approach\n\n## Question\nWhich one?"}"##,
        )
        .expect("parse research report");
        assert_eq!(report.slug, "rendering-approach");
        assert_eq!(report.title, "Rendering approach");
        assert_eq!(report.updated_at, "2026-12-17T10:00:00Z");
        assert!(report.markdown.contains("## Question"));

        let sparse: ResearchReport = serde_json::from_str("{}").expect("parse empty report");
        assert_eq!(sparse.slug, "");
        assert_eq!(sparse.markdown, "");
    }

    #[test]
    fn reviewing_workers_render_in_queue_and_usage() {
        let q: QueueSummary = serde_json::from_str(
            r#"{
                "board_id": 1,
                "state": "running",
                "running_workers": 0,
                "waiting_workers": 0,
                "reviewing_workers": 1,
                "active_workers": 1,
                "slots": 2,
                "ready_count": 0
            }"#,
        )
        .expect("parse reviewing queue");
        assert_eq!(q.chip_label(), "● REVIEWING 1/2 · QUEUED 0");
        assert_eq!(q.compact_chip_label(), "● REVIEWING 1/2 · Q0");
        assert!(q.chip_tooltip().contains("1 reviewing"));

        let mixed: QueueSummary = serde_json::from_str(
            r#"{
                "board_id": 1,
                "state": "running",
                "running_workers": 1,
                "reviewing_workers": 1,
                "waiting_workers": 0,
                "active_workers": 2,
                "slots": 2,
                "ready_count": 3
            }"#,
        )
        .expect("parse mixed queue");
        assert_eq!(mixed.chip_label(), "● RUNNING 1/2 · 1 REVIEWING · QUEUED 3");

        assert_eq!(activity_label("reviewing", ""), "reviewing");
        let reviewing_worker = UsageWorker {
            activity: "reviewing".to_string(),
            running_seconds: 125,
            idle_seconds: 30,
            ..Default::default()
        };
        assert_eq!(worker_duration_seconds(&reviewing_worker), 125);

        let bs: BoardState = serde_json::from_str(
            r#"{
                "board": {"id": 10, "name": "agentic-kanban", "repo_path": "/repo"},
                "columns": [{"id": 2, "name": "Doing", "position": 1}],
                "tickets": [{"id": 101, "column_id": 2, "title": "Review me", "slug": "review-me"}],
                "sessions": [{"id": 201, "ticket_id": 101, "status": "reviewing", "activity": "reviewing", "harness": "opencode"}]
            }"#,
        )
        .expect("parse reviewing board state");
        let fallback = QueueSummary::from_board_states(10, &[&bs], None);
        assert_eq!(fallback.state, "running");
        assert_eq!(fallback.reviewing_workers, 1);
        assert_eq!(fallback.running_workers, 0);
        assert_eq!(fallback.active_workers, 1);
        assert_eq!(fallback.chip_label(), "● REVIEWING 1/2 · QUEUED 0");
    }

    #[test]
    fn create_ticket_payload_includes_non_empty_description() {
        assert_eq!(
            create_ticket_payload(3, "Fix bug", "   "),
            serde_json::json!({"column_id": 3, "title": "Fix bug"})
        );
        assert_eq!(
            create_ticket_payload(3, "Fix bug", "  Details here\nline two  "),
            serde_json::json!({"column_id": 3, "title": "Fix bug", "body": "Details here\nline two"})
        );
    }
}
