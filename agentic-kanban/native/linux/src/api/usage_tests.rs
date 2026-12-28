#[cfg(test)]
mod tests {
    use crate::api::*;
    use crate::ticket_view::parse_rfc3339_unix;

    #[test]
    fn stale_follows_the_fullest_window() {
        let mut usage: UsageResponse = serde_json::from_str(
            r#"{"harnesses":[{"id":"claude","plan":{
            "weekly_percent":89,"weekly_stale":true,"weekly_as_of":"2026-12-19T03:16:00Z",
            "session_percent":12}}]}"#,
        )
        .unwrap();
        let now = parse_rfc3339_unix("2026-12-19T03:21:00Z").unwrap();
        let ring = &harness_rings_at(Some(&usage), now)[0];
        assert!(ring.stale);
        assert!(
            ring.tooltip.contains("Weekly limit: 89% · stale"),
            "{}",
            ring.tooltip
        );
        assert!(!ring.tooltip.contains("as of"), "{}", ring.tooltip);
        let h = &mut usage.harnesses[0];
        assert!(h.chip_text().contains("stale 89% wk"));
        assert!(!h.warning());
        h.plan.as_mut().unwrap().session_percent = Some(96.0);
        assert!(!h.headline_stale());
        assert!(h.warning());
        assert!(!h.chip_text().contains("stale"));
    }

    #[test]
    fn usage_response_formats_chips_tooltips_and_groups() {
        let usage: UsageResponse = serde_json::from_str(
            r#"{
                "generated_at": "2026-12-16T18:00:00Z",
                "harnesses": [
                    {"id": "claude", "label": "Claude Code", "used": 0, "limit": 0,
                     "plan": {"source": "claude-cache", "weekly_percent": 92.5,
                              "weekly_resets_at": "2026-12-18T18:00:00Z",
                              "weekly_as_of": "2026-12-16T17:00:00Z", "session_percent": 99,
                              "session_as_of": "2026-12-16T18:00:00Z", "last_seen_at": "2026-12-16T18:00:00Z"}},
                    {"id": "agy", "label": "Antigravity CLI", "used": 2, "limit": 2,
                     "plan": {"source": "agy-db", "session_percent": 79.1, "window_days": 7,
                              "tokens": {"input": 50000, "output": 9000, "reasoning": 3000,
                                          "cache_read": 120000, "cache_write": 0, "total": 182000},
                              "last_seen_at": "2026-12-16T16:30:00Z"}},
                    {"id": "opencode", "label": "OpenCode", "used": 1, "limit": 4,
                     "plan": {"source": "opencode-db", "window_days": 7, "cost_usd": 0.42,
                              "tokens": {"input": 100, "output": 20, "reasoning": 5,
                                         "cache_read": 1000, "cache_write": 0, "total": 1125},
                              "last_seen_at": "2026-12-16T17:00:00Z"}}
                ],
                "workers": [
                    {"session_id": 11, "board_id": 7, "project": "agentic-kanban",
                     "ticket_id": 101, "slug": "fix-usage", "title": "Show usage",
                     "harness": "claude", "activity": "working",
                     "idle_seconds": 30, "running_seconds": 125},
                    {"session_id": 12, "board_id": 7, "project": "agentic-kanban",
                     "ticket_id": 102, "slug": "waiting", "title": "Waiting task",
                     "harness": "opencode", "activity": "waiting-for-input",
                     "idle_seconds": 185}
                ]
            }"#,
        )
        .expect("parse usage response");
        assert_eq!(usage.harnesses[0].chip_text(), "Claude 0/0 · 99% 5h");
        assert_eq!(usage.harnesses[1].chip_text(), "agy 2/2 · 79.1% ses");
        assert_eq!(usage.harnesses[2].chip_text(), "OpenCode 1/4 · $0.42 7d");
        assert!(usage.harnesses[0].warning());
        assert!(!usage.harnesses[1].warning());
        let now = parse_rfc3339_unix("2026-12-16T18:00:00Z").unwrap();
        let claude = usage.harnesses[0].tooltip_at(now);
        assert!(
            claude.contains("Weekly limit: 92.5% · resets in 2d"),
            "{claude}"
        );
        assert!(claude.contains("5-hour session limit: 99%"), "{claude}");
        assert!(!claude.contains("as of"), "{claude}");
        assert!(!claude.contains("2026-12-16 17:00 UTC"), "{claude}");
        assert!(
            claude.contains("Last seen just now (claude-cache)"),
            "{claude}"
        );
        assert!(usage.harnesses[2]
            .tooltip_at(now)
            .contains("Last 7 days: $0.42 · 1.1k tokens"));
        let agy = usage.harnesses[1].tooltip_at(now);
        assert!(agy.contains("Session limit: 79.1%"), "{agy}");
        assert!(
            agy.contains("Last 7 days: 182.0k tokens (50000 in, 9000 out)"),
            "{agy}"
        );
        assert!(agy.contains("Last seen 1h ago (agy-db)"), "{agy}");
        let groups = usage.worker_groups();
        assert_eq!(groups.len(), 2);
        assert_eq!(groups[0].harness, "claude");
        assert_eq!(groups[0].workers.len(), 1);
        assert_eq!(worker_duration_seconds(&usage.workers[0]), 125);
        assert_eq!(worker_duration_seconds(&usage.workers[1]), 185);
        assert_eq!(
            activity_label("waiting-for-input", "Doing"),
            "waiting for input"
        );
        assert_eq!(
            activity_label("waiting-for-input", "Review"),
            "ready for review"
        );
        assert_eq!(format_duration(3725), "1h 2m");
        assert_eq!(format_tokens(1500), "1.5k");

        let mut repolled = usage.clone();
        repolled.generated_at = "2026-12-16T18:04:00Z".to_string();
        assert_eq!(usage.popover_cache_key(), repolled.popover_cache_key());
        repolled.workers[0].activity = "waiting-for-input".to_string();
        assert_ne!(usage.popover_cache_key(), repolled.popover_cache_key());

        assert_eq!(
            format_iso_time("2026-12-18T18:00:00Z"),
            "2026-12-18 18:00 UTC"
        );
        assert_eq!(
            format_iso_time("2026-12-18T12:00:00-06:00"),
            "2026-12-18 12:00 -06:00"
        );
        assert_eq!(
            format_iso_time("2026-12-18T12:00:00.250+05:30"),
            "2026-12-18 12:00 +05:30"
        );

        let fallback_q = QueueSummary {
            board_id: 7,
            state: "stalled".to_string(),
            workers: vec![QueueWorker {
                board_id: 0,
                session_id: 3,
                ticket_id: 42,
                slug: "fallback".to_string(),
                title: "Fallback worker".to_string(),
                harness: "agy".to_string(),
                activity: "waiting-for-input".to_string(),
                column: String::new(),
                idle_seconds: 125,
            }],
            ..Default::default()
        };
        let fallback_groups = fallback_q.fallback_worker_groups();
        assert_eq!(fallback_groups.len(), 1);
        assert_eq!(fallback_groups[0].label, "agy");
        assert_eq!(fallback_groups[0].workers.len(), 1);
        assert_eq!(fallback_groups[0].workers[0].board_id, 7);
        assert_eq!(fallback_groups[0].workers[0].ticket_id, 42);
        assert_eq!(fallback_groups[0].workers[0].title, "Fallback worker");
        assert_eq!(worker_duration_seconds(&fallback_groups[0].workers[0]), 125);
    }

    #[test]
    fn header_ring_fraction_prefers_plan_then_worker_slots() {
        let claude: HarnessUsage = serde_json::from_str(
            r#"{"id":"claude","label":"Claude Code","used":1,"limit":2,
                "plan":{"weekly_percent":17,"session_percent":92}}"#,
        )
        .expect("parse claude usage");
        assert_eq!(claude.plan_headline(), Some((92.0, Window::Session)));
        assert!((claude.usage_fraction() - 0.92).abs() < 1e-9);
        assert!(!claude.ring_dimmed());

        let weekly_only: HarnessUsage = serde_json::from_str(
            r#"{"id":"claude","used":0,"limit":0,
                "plan":{"weekly_percent":42}}"#,
        )
        .expect("parse weekly usage");
        assert!((weekly_only.usage_fraction() - 0.42).abs() < 1e-9);
        assert_eq!(weekly_only.chip_text(), "Claude 0/0 · 42% wk");
        assert_eq!(claude.chip_text(), "Claude 1/2 · 92% 5h");
        assert!(!weekly_only.ring_dimmed());

        let capped: HarnessUsage =
            serde_json::from_str(r#"{"id":"agy","used":3,"limit":0}"#).expect("parse capped");
        assert_eq!(capped.usage_fraction(), 0.0);
        assert!(capped.ring_dimmed());

        let slots: HarnessUsage =
            serde_json::from_str(r#"{"id":"agy","used":2,"limit":4}"#).expect("parse slots");
        assert!((slots.usage_fraction() - 0.5).abs() < 1e-9);
        assert!(!slots.ring_dimmed());

        let over: HarnessUsage =
            serde_json::from_str(r#"{"id":"agy","used":5,"limit":4}"#).expect("parse over");
        assert_eq!(over.usage_fraction(), 1.0);

        let percent_over: HarnessUsage = serde_json::from_str(
            r#"{"id":"claude","used":0,"limit":0,"plan":{"weekly_percent":125}}"#,
        )
        .expect("parse over plan");
        assert_eq!(percent_over.usage_fraction(), 1.0);

        let uncapped: HarnessUsage =
            serde_json::from_str(r#"{"id":"agy","used":1}"#).expect("parse uncapped");
        assert_eq!(uncapped.usage_fraction(), 0.0);
        assert!(uncapped.ring_dimmed());

        let usage = UsageResponse {
            harnesses: vec![
                claude,
                HarnessUsage {
                    id: "opencode".to_string(),
                    label: "OpenCode".to_string(),
                    used: 1,
                    limit: Some(4),
                    plan: Some(PlanUsage {
                        cost_usd: Some(0.42),
                        window_days: Some(7),
                        ..Default::default()
                    }),
                },
                HarnessUsage {
                    id: "agy".to_string(),
                    label: "Antigravity CLI".to_string(),
                    used: 2,
                    limit: Some(2),
                    plan: None,
                },
                serde_json::from_str(
                    r#"{"id":"codex","label":"Codex","used":0,
                        "plan":{"source":"codex-rollout","session_percent":42,
                                "weekly_percent":17}}"#,
                )
                .expect("parse codex usage"),
            ],
            ..Default::default()
        };
        let now = parse_rfc3339_unix("2026-12-16T18:00:00Z").unwrap();
        let rings = harness_rings_at(Some(&usage), now);
        assert_eq!(
            rings.iter().map(|r| r.id).collect::<Vec<_>>(),
            vec!["claude", "agy", "opencode", "codex"]
        );
        assert!((rings[0].fraction - 0.92).abs() < 1e-9);
        assert!((rings[1].fraction - 1.0).abs() < 1e-9);
        assert!((rings[2].fraction - 0.25).abs() < 1e-9);
        assert!(rings[0].tooltip.contains("Weekly limit: 17%"));
        assert!(rings[0].tooltip.contains("5-hour session limit: 92%"));
        assert!(rings[1].tooltip.contains("2/2 workers"));
        assert!(rings[2].tooltip.contains("Last 7 days: $0.42"));
        assert!((rings[3].fraction - 0.42).abs() < 1e-9);
        assert!(!rings[3].dimmed);
        assert!(rings[3].tooltip.contains("Session limit: 42%"));
        assert!(rings[3].tooltip.contains("Weekly limit: 17%"));

        let missing = harness_rings(None);
        assert_eq!(missing.len(), 4);
        assert!(missing.iter().all(|r| r.fraction == 0.0
            && r.dimmed
            && r.window.is_none()
            && r.tooltip.contains("unavailable")));
    }

    #[test]
    fn plan_headline_and_ring_window_cover_monthly() {
        let monthly_fullest: HarnessUsage = serde_json::from_str(
            r#"{"id":"claude","used":0,"limit":0,
                "plan":{"session_percent":20,"weekly_percent":40,"monthly_percent":93}}"#,
        )
        .expect("parse monthly usage");
        assert_eq!(
            monthly_fullest.plan_headline(),
            Some((93.0, Window::Monthly))
        );
        assert_eq!(monthly_fullest.plan_window(), Some(Window::Monthly));
        assert!(monthly_fullest.warning());
        assert_eq!(monthly_fullest.chip_text(), "Claude 0/0 · 93% mo");
        assert!(monthly_fullest.tooltip().contains("Monthly limit: 93%"));
        assert!(monthly_fullest
            .tooltip()
            .contains("5-hour session limit: 20%"));
        assert!(monthly_fullest.tooltip().contains("Weekly limit: 40%"));

        let weekly_fullest: HarnessUsage = serde_json::from_str(
            r#"{"id":"codex","used":0,"limit":0,
                "plan":{"session_percent":20,"weekly_percent":80,"monthly_percent":30}}"#,
        )
        .expect("parse weekly usage");
        assert_eq!(weekly_fullest.plan_headline(), Some((80.0, Window::Weekly)));
        assert!(!weekly_fullest.warning());

        let monthly_only: HarnessUsage = serde_json::from_str(
            r#"{"id":"opencode","used":0,"limit":0,
                "plan":{"monthly_percent":81}}"#,
        )
        .expect("parse monthly-only usage");
        assert_eq!(monthly_only.plan_headline(), Some((81.0, Window::Monthly)));
        assert!(monthly_only.warning());

        let slots: HarnessUsage =
            serde_json::from_str(r#"{"id":"agy","used":1,"limit":4,"plan":{"cost_usd":0.5}}"#)
                .expect("parse slots usage");
        assert_eq!(slots.plan_window(), None);

        let usage = UsageResponse {
            harnesses: vec![monthly_fullest, weekly_fullest, monthly_only, slots],
            ..Default::default()
        };
        let now = parse_rfc3339_unix("2026-12-16T18:00:00Z").unwrap();
        let rings = harness_rings_at(Some(&usage), now);
        assert_eq!(rings[0].window, Some(Window::Monthly));
        assert_eq!(rings[1].window, None);
        assert_eq!(rings[2].window, Some(Window::Monthly));
        assert_eq!(rings[3].window, Some(Window::Weekly));
        assert_eq!(rings[0].window.unwrap().label(), "mo");
        assert_eq!(rings[3].window.unwrap().label(), "wk");
    }

    #[test]
    fn reached_opencode_limit_fills_the_ring_with_its_reset() {
        // The plan the server builds once OpenCode reports "usage limit
        // reached (weekly, resets in 23h 33m)" over a stale 70% footer.
        let opencode: HarnessUsage = serde_json::from_str(
            r#"{"id":"opencode","label":"OpenCode","used":2,"limit":28,
                "plan":{"source":"opencode-screen","weekly_percent":100,
                "weekly_resets_at":"2026-12-21T00:00:16Z","weekly_reset_text":"in 23h 33m",
                "weekly_as_of":"2026-12-20T00:27:16Z","session_percent":15,
                "monthly_percent":100,"monthly_resets_at":"2026-12-30T00:00:00Z",
                "cost_usd":0,"window_days":7}}"#,
        )
        .expect("parse reached usage");
        assert_eq!(opencode.plan_headline(), Some((100.0, Window::Weekly)));
        assert!((opencode.usage_fraction() - 1.0).abs() < 1e-9);
        assert!(opencode.warning());
        let now = parse_rfc3339_unix("2026-12-20T00:27:16Z").unwrap();
        let tip = opencode.tooltip_at(now);
        assert!(
            tip.contains("Weekly limit: 100% · resets in 23h 33m"),
            "{tip}"
        );
        assert!(
            tip.contains("Monthly limit: 100% · resets in 9d 23h"),
            "{tip}"
        );
        assert!(!tip.contains("as of"), "{tip}");
        assert!(!tip.contains("2026-12-21 00:00 UTC"), "{tip}");
    }

    #[test]
    fn usage_tooltip_formats_due_resets_and_keeps_free_text() {
        let opencode: HarnessUsage = serde_json::from_str(
            r#"{"id":"opencode","label":"OpenCode","used":2,"limit":28,
                "plan":{"source":"opencode-screen","weekly_percent":100,
                "weekly_resets_at":"2026-12-25T02:00:00Z",
                "weekly_as_of":"2026-12-21T00:00:00Z","session_percent":50,
                "session_resets_at":"2026-12-20T23:00:00Z","monthly_percent":40,
                "monthly_reset_text":"in 2h 30m"}}"#,
        )
        .expect("parse reached usage");
        let now = parse_rfc3339_unix("2026-12-21T00:00:00Z").unwrap();
        let tip = opencode.tooltip_at(now);
        assert!(
            tip.contains("Weekly limit: 100% · resets in 4d 2h"),
            "{tip}"
        );
        assert!(tip.contains("Session limit: 50% · reset due"), "{tip}");
        assert!(
            tip.contains("Monthly limit: 40% · resets in 2h 30m"),
            "{tip}"
        );
        assert!(!tip.contains("as of"), "{tip}");
        assert_eq!(
            format_observation_age("2026-12-20T23:40:00Z", now),
            "20m ago"
        );
        assert_eq!(
            format_observation_age("2026-12-21T00:00:00Z", now),
            "just now"
        );
        assert_eq!(
            format_observation_age("2026-12-19T00:00:00Z", now),
            "2d ago"
        );
    }

    #[test]
    fn usage_window_rows_and_freshness_cover_both_windows_and_stale() {
        let mut claude: HarnessUsage = serde_json::from_str(
            r#"{"id":"claude","label":"Claude Code","used":1,"plan":{
                "source":"claude-mixed",
                "session_percent":35,
                "session_resets_at":"2026-12-19T21:05:00Z",
                "session_as_of":"2026-12-19T16:35:00Z",
                "session_stale":true,
                "weekly_percent":91,
                "weekly_resets_at":"2026-12-22T18:05:00Z",
                "weekly_as_of":"2026-12-19T18:00:00Z",
                "last_seen_at":"2026-12-19T16:35:00Z",
                "stale":true}}"#,
        )
        .expect("parse claude usage");
        let now = parse_rfc3339_unix("2026-12-19T18:05:00Z").unwrap();
        assert_eq!(
            claude.window_rows_at(now),
            vec![
                UsageWindowRow {
                    label: "5-hour session limit".to_string(),
                    text: "35% · resets in 3h · stale".to_string(),
                },
                UsageWindowRow {
                    label: "Weekly limit".to_string(),
                    text: "91% · resets in 3d".to_string(),
                },
            ]
        );
        assert_eq!(
            claude.tooltip_at(now),
            "Claude Code: 1 workers\n\
             5-hour session limit: 35% · resets in 3h · stale\n\
             Weekly limit: 91% · resets in 3d\n\
             Last seen 1h ago (claude-mixed)"
        );
        assert_eq!(
            claude.freshness_text_at(now).as_deref(),
            Some("stale · as of 1h ago")
        );
        claude.plan.as_mut().unwrap().stale = false;
        assert_eq!(
            claude.freshness_text_at(now).as_deref(),
            Some("as of 1h ago")
        );
    }
}
