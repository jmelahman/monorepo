#[cfg(test)]
mod tests {
    use crate::api::*;

    #[test]
    fn insights_response_parses_and_formats() {
        let insights: InsightsResponse = serde_json::from_str(
            r#"{
                "generated_at": "2026-12-17T12:00:00Z",
                "window": {"hours": 24, "since": "2026-12-16T12:00:00Z",
                           "until": "2026-12-17T12:00:00Z", "board_id": 30},
                "throughput": {"done_tickets": 6, "done_per_hour": 0.25,
                               "done_tickets_per_day": {"2026-12-16": 2, "2026-12-17": 4},
                               "landed_commits": 9,
                               "landed_commits_per_day": {"2026-12-16": 4, "2026-12-17": 5},
                               "median_ready_to_done_seconds": 8100},
                "spend": {"window_days": 7, "harnesses": [
                    {"id": "claude", "label": "Claude Code", "source": "claude-cache",
                     "percent_only": true, "weekly_percent": 92.5,
                     "weekly_resets_at": "2026-12-18T18:00:00Z",
                     "session_percent": 99, "last_seen_at": "2026-12-17T11:00:00Z"},
                    {"id": "agy", "label": "Antigravity CLI", "source": "agy-db",
                     "window_days": 7, "session_percent": 79.1,
                     "tokens": {"input": 50000, "output": 9000, "reasoning": 3000,
                                "cache_read": 120000, "cache_write": 0, "total": 182000},
                     "last_seen_at": "2026-12-17T10:00:00Z"},
                    {"id": "opencode", "label": "OpenCode", "source": "opencode-db",
                     "window_days": 7, "cost_usd": 0.42,
                     "tokens": {"input": 100, "output": 20, "reasoning": 5,
                                "cache_read": 1000, "cache_write": 0, "total": 1125},
                     "last_seen_at": "2026-12-17T09:00:00Z"}
                ]},
                "quality_loop": {"auto_review_rounds": 7, "auto_review_lgtm": 4,
                                 "auto_review_changes_needed": 2, "auto_review_errors": 1,
                                 "auto_review_max_round": 3, "review_notes": 5},
                "efficiency": {"landed_tickets": 10, "timeout_tickets": 1,
                               "timeout_rate": 0.1, "changes_needed_tickets": 1,
                               "changes_needed_rate": 0.1, "first_pass_lgtm_tickets": 8,
                               "first_pass_lgtm_rate": 0.8, "rounds": 10,
                               "rounds_per_ticket": 1.0,
                               "median_ready_to_doing_seconds": 3600,
                               "ready_to_doing_tickets": 10,
                               "median_doing_to_review_seconds": 7200,
                               "doing_to_review_tickets": 10,
                               "median_review_to_done_seconds": 10800,
                               "review_to_done_tickets": 10,
                               "exceptions": [{"metric": "timeout_rate", "current": 0.1,
                                               "baseline": 0.0, "delta": 0.1,
                                               "current_n": 10, "baseline_n": 10,
                                               "ticket_slugs": ["cur-timeout"]}]},
                "workforce": {"worker_seconds": 8100, "worker_hours": 2.25,
                              "worker_seconds_per_day": {"2026-12-16": 3600, "2026-12-17": 4500},
                              "sessions_started": 8, "sessions_stopped": 6,
                              "harnesses": [
                                  {"id": "claude", "label": "Claude Code",
                                   "used": 1, "limit": 2},
                                  {"id": "opencode", "label": "OpenCode", "used": 2}
                              ]},
                "reliability": {"error_board_id": 29, "error_tickets_filed": 4,
                                "error_tickets_closed_as_noise": 2,
                                "error_tickets_noise_total": 3}
            }"#,
        )
        .expect("parse insights response");
        assert_eq!(insights.generated_at, "2026-12-17T12:00:00Z");
        assert_eq!(insights.window.hours, 24);
        assert_eq!(insights.window.board_id, Some(30));
        assert_eq!(insights.throughput.done_tickets, 6);
        assert_eq!(insights.throughput.done_per_hour, 0.25);
        assert_eq!(insights.throughput.done_tickets_per_day["2026-12-16"], 2);
        assert_eq!(insights.throughput.done_tickets_per_day["2026-12-17"], 4);
        assert_eq!(insights.throughput.landed_commits_per_day["2026-12-17"], 5);
        assert_eq!(
            insights
                .throughput
                .median_ready_to_done_seconds
                .map(format_human_duration),
            Some("2h 15m".to_string())
        );
        assert_eq!(insights.spend.window_days, 7);
        assert_eq!(insights.spend.harnesses.len(), 3);
        let claude = &insights.spend.harnesses[0];
        assert!(claude.percent_only);
        assert_eq!(claude.display_label(), "Claude");
        assert_eq!(claude.summary_text(), "92.5% wk · 99% ses · percent only");
        let agy = &insights.spend.harnesses[1];
        assert_eq!(agy.summary_text(), "79.1% ses · 182.0k tokens");
        let opencode = &insights.spend.harnesses[2];
        assert_eq!(opencode.summary_text(), "$0.42 · 1.1k tokens");
        assert_eq!(insights.quality_loop.auto_review_max_round, 3);
        assert_eq!(insights.quality_loop.review_notes, 5);
        assert_eq!(insights.efficiency.landed_tickets, 10);
        assert_eq!(insights.efficiency.timeout_tickets, 1);
        assert_eq!(insights.efficiency.timeout_rate, Some(0.1));
        assert_eq!(insights.efficiency.first_pass_lgtm_rate, Some(0.8));
        assert_eq!(
            insights.efficiency.median_review_to_done_seconds,
            Some(10800.0)
        );
        assert_eq!(insights.efficiency.review_to_done_tickets, 10);
        assert_eq!(insights.efficiency.exceptions.len(), 1);
        assert_eq!(
            insights.efficiency.exceptions[0].ticket_slugs,
            vec!["cur-timeout".to_string()]
        );
        assert_eq!(insights.workforce.worker_seconds, 8100);
        assert_eq!(
            insights.workforce.worker_seconds_per_day["2026-12-17"],
            4500
        );
        assert_eq!(insights.workforce.worker_hours, 2.25);
        assert_eq!(insights.workforce.harnesses[0].usage_text(), "1 / 2");
        assert_eq!(insights.workforce.harnesses[0].display_label(), "Claude");
        assert!((insights.workforce.harnesses[0].usage_fraction() - 0.5).abs() < 1e-9);
        assert_eq!(insights.workforce.harnesses[1].usage_text(), "2 (uncapped)");
        assert_eq!(insights.workforce.harnesses[1].usage_fraction(), 0.0);
        assert_eq!(insights.reliability.error_board_id, Some(29));
        assert_eq!(insights.reliability.error_tickets_closed_as_noise, 2);
        assert_eq!(insights.reliability.error_tickets_noise_total, 3);

        assert_eq!(format_human_duration(45.0), "45s");
        assert_eq!(format_human_duration(720.0), "12m");
        assert_eq!(format_human_duration(8100.0), "2h 15m");
        assert_eq!(format_human_duration(90_000.0), "1d 1h");
        assert_eq!(format_human_duration(-1.0), "—");
        assert_eq!(format_rate(2.0), "2");
        assert_eq!(format_rate(0.5), "0.5");
        assert_eq!(format_rate(1.25), "1.25");

        // Sparse payloads fall back to defaults rather than failing to parse.
        let sparse: InsightsResponse =
            serde_json::from_str(r#"{"throughput": {"done_tickets": 1}}"#)
                .expect("parse sparse insights");
        assert_eq!(sparse.throughput.done_tickets, 1);
        assert!(sparse.throughput.done_tickets_per_day.is_empty());
        assert_eq!(sparse.spend.harnesses.len(), 0);
        assert_eq!(sparse.quality_loop.auto_review_rounds, 0);
        assert_eq!(sparse.efficiency.landed_tickets, 0);
        assert_eq!(sparse.efficiency.timeout_rate, None);
        assert!(sparse.efficiency.exceptions.is_empty());
        assert_eq!(sparse.workforce.worker_seconds, 0);
        assert!(sparse.workforce.worker_seconds_per_day.is_empty());
        assert_eq!(sparse.reliability.error_tickets_filed, 0);
        assert_eq!(sparse.window.board_id, None);
    }

    #[test]
    fn insights_trends_parse_and_default_when_absent() {
        let insights: InsightsResponse = serde_json::from_str(
            r#"{"window": {"hours": 2160},
                "trends": {"bucket": "week",
                           "buckets": [{"start": "2026-09-14", "days": 7,
                                        "landed_tickets": 5, "first_pass_lgtm_tickets": 4,
                                        "changes_needed_tickets": 1, "done_tickets": 6,
                                        "landed_commits": 9, "worker_seconds": 36000,
                                        "cycle_tickets": 5, "median_cycle_seconds": 5400.5},
                                       {"start": "2026-09-21", "days": 7}],
                           "current": {"landed_tickets": 5, "first_pass_lgtm_tickets": 4,
                                       "changes_needed_tickets": 1, "cycle_tickets": 5,
                                       "median_cycle_seconds": 5400.5},
                           "previous": {"landed_tickets": 0, "median_cycle_seconds": null}}}"#,
        )
        .expect("parse trends");
        let trends = &insights.trends;
        assert_eq!(trends.bucket, "week");
        assert_eq!(trends.buckets.len(), 2);
        assert_eq!(trends.buckets[0].worker_seconds, 36000);
        assert_eq!(trends.buckets[0].median_cycle_seconds, Some(5400.5));
        assert_eq!(trends.buckets[1].landed_tickets, 0);
        assert_eq!(trends.buckets[1].median_cycle_seconds, None);
        assert_eq!(trends.current.first_pass_lgtm_tickets, 4);
        assert_eq!(trends.previous.median_cycle_seconds, None);

        let legacy: InsightsResponse =
            serde_json::from_str(r#"{"window": {"hours": 24}}"#).expect("parse legacy");
        assert_eq!(legacy.trends, InsightsTrends::default());
    }
}
