mod formatting;
mod model;
mod page;
mod sections;
mod view_model;

pub use self::page::{build_insights_page, InsightsWidgets};

/// Default Insights report window: 7 days, so per-day charts carry a week of
/// buckets instead of two partial days at 24h.
pub const DEFAULT_INSIGHTS_HOURS: i64 = 7 * 24;

/// Report windows offered by the picker, as (label, hours). 90d is the
/// server's maximum window.
pub const INSIGHTS_WINDOWS: [(&str, i64); 4] = [
    ("24h", 24),
    ("7d", 7 * 24),
    ("30d", 30 * 24),
    ("90d", 90 * 24),
];

/// Hours for the picker's selected index (unknown indexes fall back to the
/// default window).
pub fn insights_window_hours(index: u32) -> i64 {
    INSIGHTS_WINDOWS
        .get(index as usize)
        .map_or(DEFAULT_INSIGHTS_HOURS, |(_, hours)| *hours)
}

/// Picker index showing `hours`, or the default window's index.
pub fn insights_window_index(hours: i64) -> u32 {
    let find = |h: i64| INSIGHTS_WINDOWS.iter().position(|(_, wh)| *wh == h);
    find(hours)
        .or_else(|| find(DEFAULT_INSIGHTS_HOURS))
        .unwrap_or(0) as u32
}

#[cfg(test)]
mod tests {
    use super::formatting::*;
    use super::sections::*;
    use super::*;
    use crate::api::{
        format_human_duration, format_rate, InsightsHarnessWorkforce, InsightsResponse,
        InsightsTrends, InsightsWindow,
    };
    use crate::theme::Accent;
    use crate::ui::chart::WARNING_RGB;

    #[test]
    fn tokens_per_landed_ticket_is_rounded_with_thousands_separators() {
        assert_eq!(format_tokens_per_landed_ticket(None), "—");
        assert_eq!(format_tokens_per_landed_ticket(Some(40_000.0)), "40,000");
        assert_eq!(format_tokens_per_landed_ticket(Some(40_000.6)), "40,001");
        assert_eq!(format_tokens_per_landed_ticket(Some(999.4)), "999");
        assert_eq!(
            format_tokens_per_landed_ticket(Some(1_234_567.0)),
            "1,234,567"
        );
    }

    #[test]
    fn model_evidence_decodes_partial_and_mixed_without_inventing_zeros() {
        let response: InsightsResponse = serde_json::from_str(
            r#"{
            "model_efficiency": {"landed_tickets":1, "comparisons":[{
                "board_id":4, "task_category":"bug", "harness":"codex", "mixed_model":true,
                "sample_size":1, "small_sample":true,
                "turnaround_seconds":{"n":1,"median":120,"p90":120},
                "active_seconds":{"n":0},
                "tickets":[{"slug":"fix","observed_models":["a","b"],"review_rounds":0}]
            }]}
        }"#,
        )
        .expect("parse model comparison");
        let groups = response
            .model_efficiency
            .comparisons
            .expect("comparison rows");
        let group = &groups[0];
        assert!(group.mixed_model && group.small_sample);
        assert_eq!(group.tickets[0].review_rounds, Some(0));
        assert_eq!(
            distribution_text(&group.active_seconds, format_human_duration),
            "— / — (n=0)"
        );
        assert_eq!(
            distribution_text(&group.turnaround_seconds, format_human_duration),
            "2m / 2m (n=1)"
        );

        let empty: InsightsResponse =
            serde_json::from_str(r#"{"model_efficiency":{"comparisons":[]}}"#)
                .expect("parse empty evidence");
        assert_eq!(empty.model_efficiency.comparisons, Some(vec![]));
        assert_eq!(
            InsightsResponse::default().model_efficiency.comparisons,
            None
        );
    }

    fn sample_response() -> InsightsResponse {
        serde_json::from_str(
            r#"{
                "generated_at": "2026-12-17T12:00:00Z",
                "window": {"hours": 168, "since": "2026-12-10T12:00:00Z",
                           "until": "2026-12-17T12:00:00Z", "scope": "boards",
                           "board_ids": [30]},
                "throughput": {"done_tickets": 3, "done_per_hour": 0.125,
                               "done_tickets_per_day": {"2026-12-17": 3},
                               "landed_commits": 4,
                               "landed_commits_per_day": {"2026-12-17": 4},
                               "ready_to_done_tickets": 3,
                               "median_ready_to_done_seconds": 8100},
                "spend": {"scope": "machine-wide", "window_days": 1, "harnesses": [
                    {"id": "claude", "label": "Claude Code", "percent_only": true,
                     "weekly_percent": 40, "session_percent": 12},
                    {"id": "opencode", "label": "OpenCode", "window_days": 7,
                     "cost_usd": 1.5,
                     "tokens": {"total": 2500}}
                ]},
                "quality_loop": {"auto_review_rounds": 5, "auto_review_lgtm": 3,
                                 "auto_review_changes_needed": 1,
                                 "auto_review_errors": 1, "auto_review_max_round": 2,
                                 "review_notes": 4},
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
                "workforce": {"worker_seconds": 9000, "worker_hours": 2.5,
                              "worker_seconds_per_day": {"2026-12-16": 3600, "2026-12-17": 5400},
                              "sessions_started": 6, "sessions_stopped": 5,
                              "harnesses": [
                                  {"id": "claude", "label": "Claude Code",
                                   "used": 1, "limit": 2}
                              ]},
                "reliability": {"scope": "server-wide", "error_board_id": 30,
                                "error_tickets_filed": 8,
                                "error_tickets_closed_as_noise": 3,
                                "error_tickets_noise_total": 5},
                "trends": {"bucket": "day",
                           "buckets": [
                               {"start": "2026-12-16", "days": 1, "landed_tickets": 0,
                                "worker_seconds": 3600},
                               {"start": "2026-12-17", "days": 1, "landed_tickets": 4,
                                "first_pass_lgtm_tickets": 3, "changes_needed_tickets": 1,
                                "worker_seconds": 5400, "cycle_tickets": 4,
                                "median_cycle_seconds": 7200}
                           ],
                           "current": {"landed_tickets": 4, "first_pass_lgtm_tickets": 3,
                                       "changes_needed_tickets": 1, "cycle_tickets": 4,
                                       "median_cycle_seconds": 7200},
                           "previous": {"landed_tickets": 2, "first_pass_lgtm_tickets": 1,
                                        "changes_needed_tickets": 1, "cycle_tickets": 2,
                                        "median_cycle_seconds": 9000}}
            }"#,
        )
        .expect("parse insights")
    }

    #[test]
    fn sections_render_from_response() {
        let resp = sample_response();
        // Building the sections requires a display connection, so this test
        // only exercises the parsed values and pure helpers used by them.
        assert_eq!(resp.window.hours, DEFAULT_INSIGHTS_HOURS);
        assert_eq!(resp.throughput.done_tickets, 3);
        assert_eq!(
            series_data(&resp.throughput.done_tickets_per_day),
            vec![("2026-12-17".to_string(), 3)]
        );
        assert_eq!(
            resp.throughput
                .median_ready_to_done_seconds
                .map(format_human_duration),
            Some("2h 15m".to_string())
        );
        assert_eq!(
            median_sample_text(
                resp.throughput.median_ready_to_done_seconds,
                resp.throughput.ready_to_done_tickets
            ),
            "2h 15m (n=3)"
        );
        assert_eq!(window_scope_text(&resp.window, false), "visible projects");
        assert_eq!(window_scope_text(&resp.window, true), "");
        assert_eq!(spend_scope_note(&resp), "global (machine-wide) · last 1d");
        assert_eq!(
            reliability_scope_note(&resp),
            "global (server-wide) · Errors board"
        );
        assert_eq!(resp.spend.harnesses[0].display_label(), "Claude");
        assert!(resp.spend.harnesses[0]
            .summary_text()
            .contains("percent only"));
        assert_eq!(
            resp.spend.harnesses[1].summary_text(),
            "$1.50 · 2.5k tokens"
        );
        assert_eq!(resp.workforce.harnesses[0].usage_text(), "1 / 2");
        assert_eq!(resp.workforce.harnesses[0].usage_fraction(), 0.5);
        assert_eq!(resp.reliability.error_tickets_noise_total, 5);
        assert_eq!(
            format_rate_with_n(
                resp.efficiency.timeout_rate,
                resp.efficiency.timeout_tickets,
                resp.efficiency.landed_tickets
            ),
            "10% (1/10)"
        );
        assert_eq!(
            format_rounds_per_ticket(
                resp.efficiency.rounds_per_ticket,
                resp.efficiency.rounds,
                resp.efficiency.landed_tickets
            ),
            "1 (10 rounds / 10 tickets)"
        );
        assert_eq!(
            format_median_with_n(
                resp.efficiency.median_review_to_done_seconds,
                resp.efficiency.review_to_done_tickets
            ),
            "3h (n=10)"
        );
        assert_eq!(
            resp.efficiency.exceptions[0].ticket_slugs,
            vec!["cur-timeout".to_string()]
        );
        assert_eq!(format_human_duration(9000.0), "2h 30m");
        assert_eq!(format_rate(0.126), "0.13");
    }

    #[test]
    fn chart_data_helpers_separate_quota_tokens_and_dollars() {
        let resp = sample_response();
        let (quota_rows, quota_labels) = quota_chart_data(&resp.spend.harnesses);
        assert_eq!(
            quota_rows,
            vec![
                ("Claude wk".to_string(), 40),
                ("Claude ses".to_string(), 12),
            ]
        );
        assert_eq!(quota_labels, vec!["40%", "12%"]);

        // One token source is charted in tokens, not as a fake 100% quota bar.
        let (token_rows, token_labels) = token_chart_data(&resp.spend.harnesses);
        assert_eq!(token_rows, vec![("OpenCode tokens".to_string(), 2500)]);
        assert_eq!(token_labels, vec!["2.5k tok"]);

        let (cost_rows, cost_labels) = cost_chart_data(&resp.spend.harnesses);
        assert_eq!(cost_rows, vec![("OpenCode cost".to_string(), 100)]);
        assert_eq!(cost_labels, vec!["$1.50"]);
    }

    #[test]
    fn workforce_helpers_distinguish_uncapped_and_zero_capacity() {
        let harnesses: Vec<InsightsHarnessWorkforce> = serde_json::from_str(
            r#"[
                {"id":"claude","label":"Claude Code","used":1,"limit":2},
                {"id":"agy","label":"Antigravity CLI","used":1,"limit":0},
                {"id":"opencode","label":"OpenCode","used":3},
                {"id":"codex","label":"Codex","used":1}
            ]"#,
        )
        .expect("parse workforce harnesses");
        let (rows, labels) = workforce_slot_data(&harnesses);
        assert_eq!(
            rows,
            vec![
                ("Claude".to_string(), 50),
                ("agy".to_string(), 0),
                ("OpenCode".to_string(), 100),
                ("Codex".to_string(), 33),
            ]
        );
        assert_eq!(
            labels,
            vec![
                "1 / 2",
                "1 / 0 (no capacity)",
                "3 (uncapped)",
                "1 (uncapped)",
            ]
        );
        assert_eq!(harnesses[1].usage_fraction(), 0.0);
        assert_eq!(harnesses[2].usage_fraction(), 0.0);
    }

    #[test]
    fn window_scope_identifies_server_wide_view() {
        let server: InsightsWindow = serde_json::from_str(
            r#"{"hours":24,"since":"2026-12-16T12:00:00Z","until":"2026-12-17T12:00:00Z","scope":"server"}"#,
        )
        .expect("parse server window");
        assert_eq!(window_scope_text(&server, false), "server-wide view");

        // An older server omits scope; no board filter still means server-wide.
        let legacy: InsightsWindow =
            serde_json::from_str(r#"{"hours":24}"#).expect("parse legacy window");
        assert_eq!(window_scope_text(&legacy, false), "server-wide view");
    }

    #[test]
    fn default_window_is_seven_days() {
        assert_eq!(DEFAULT_INSIGHTS_HOURS, 168);
        assert_eq!(insights_window_index(DEFAULT_INSIGHTS_HOURS), 1);
    }

    #[test]
    fn window_picker_maps_indexes_to_hours() {
        assert_eq!(
            (0..4).map(insights_window_hours).collect::<Vec<_>>(),
            vec![24, 168, 720, 2160]
        );
        assert_eq!(insights_window_hours(9), DEFAULT_INSIGHTS_HOURS);
        assert_eq!(insights_window_index(720), 2);
        assert_eq!(insights_window_index(5), 1);
        assert_eq!(window_label(2160), "90d");
        assert_eq!(window_label(48), "2d");
        assert_eq!(window_label(5), "5h");
    }

    #[test]
    fn deltas_respect_direction_and_empty_windows() {
        assert_eq!(
            count_delta(4, 2, Better::Up),
            ("▲ 100%".to_string(), DeltaTone::Good)
        );
        assert_eq!(
            count_delta(1, 2, Better::Up),
            ("▼ 50%".to_string(), DeltaTone::Bad)
        );
        assert_eq!(
            count_delta(3, 0, Better::Up),
            ("▲ 3".to_string(), DeltaTone::Good)
        );
        assert_eq!(
            count_delta(2, 2, Better::Up),
            ("■ 0%".to_string(), DeltaTone::Flat)
        );
        // Changes-needed going up is bad news.
        assert_eq!(
            rate_delta(Some(0.5), Some(0.25), Better::Down),
            Some(("▲ 25 pts".to_string(), DeltaTone::Bad))
        );
        assert_eq!(rate_delta(None, Some(0.5), Better::Up), None);
        // Faster cycle time is good news.
        assert_eq!(
            duration_delta(Some(7200.0), Some(9000.0), Better::Down),
            Some(("▼ 20%".to_string(), DeltaTone::Good))
        );
        assert_eq!(duration_delta(Some(1.0), Some(0.0), Better::Down), None);
    }

    #[test]
    fn kpis_and_trend_series_come_from_trend_buckets() {
        let resp = sample_response();
        let kpis = kpi_cards(&resp);
        let labels: Vec<_> = kpis.iter().map(|k| k.label).collect();
        assert_eq!(
            labels,
            vec![
                "LANDED TICKETS",
                "WORKER HOURS",
                "FIRST-PASS LGTM",
                "CHANGES NEEDED",
                "MEDIAN CYCLE"
            ]
        );
        assert_eq!(kpis[0].value, "4");
        assert_eq!(
            kpis[0].delta,
            Some(("▲ 100% vs prev 7d".to_string(), DeltaTone::Good))
        );
        assert_eq!(kpis[0].spark, vec![Some(0.0), Some(4.0)]);
        assert_eq!(kpis[1].value, "2.5h");
        assert_eq!(kpis[1].delta, None);
        assert_eq!(kpis[2].value, "75%");
        assert_eq!(kpis[2].caption, "3 of 4 landed");
        assert_eq!(
            kpis[2].delta,
            Some(("▲ 25 pts vs prev 7d".to_string(), DeltaTone::Good))
        );
        // A bucket with no landed tickets has no rate, not a 0% dip.
        assert_eq!(kpis[2].spark, vec![None, Some(0.75)]);
        assert_eq!(
            kpis[3].delta,
            Some(("▼ 25 pts vs prev 7d".to_string(), DeltaTone::Good))
        );
        assert_eq!(kpis[4].value, "2h");
        assert_eq!(kpis[4].spark, vec![None, Some(7200.0)]);

        assert_eq!(bucket_noun(&resp.trends), "day");
        assert_eq!(
            bucket_bars(&resp.trends, |b| b.landed_tickets),
            vec![("2026-12-16".to_string(), 0), ("2026-12-17".to_string(), 4)]
        );
        let series = review_rate_series(&resp.trends, Accent::default());
        assert_eq!(series[1].values, vec![None, Some(0.25)]);
        assert_eq!(series[1].color, Some(WARNING_RGB));
    }

    #[test]
    fn kpis_fall_back_to_efficiency_without_trends() {
        let mut resp = sample_response();
        resp.trends = InsightsTrends::default();
        let kpis = kpi_cards(&resp);
        assert_eq!(kpis[0].value, "10");
        assert_eq!(kpis[0].delta, None);
        assert_eq!(kpis[2].value, "80%");
        assert_eq!(kpis[4].value, "2h 15m");
        assert!(kpis.iter().all(|k| k.spark.is_empty()));
    }
}
