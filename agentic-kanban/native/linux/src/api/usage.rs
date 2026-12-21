use super::queue::{format_countdown, now_unix};
use super::QueueSummary;
use crate::ticket_view::parse_rfc3339_unix;
use crate::ticket_view::{agent_state, AgentStateSession};
use serde::Deserialize;

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct UsageTokens {
    #[serde(default)]
    pub input: i64,
    #[serde(default)]
    pub output: i64,
    #[serde(default)]
    pub reasoning: i64,
    #[serde(default)]
    pub cache_read: i64,
    #[serde(default)]
    pub cache_write: i64,
    #[serde(default)]
    pub total: i64,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct PlanUsage {
    #[serde(default)]
    pub source: String,
    #[serde(default)]
    pub last_seen_at: Option<String>,
    #[serde(default)]
    pub stale: bool,
    #[serde(default)]
    pub weekly_percent: Option<f64>,
    #[serde(default)]
    pub weekly_resets_at: Option<String>,
    #[serde(default)]
    pub weekly_reset_text: Option<String>,
    #[serde(default)]
    pub weekly_as_of: Option<String>,
    #[serde(default)]
    pub weekly_stale: bool,
    #[serde(default)]
    pub session_percent: Option<f64>,
    #[serde(default)]
    pub session_resets_at: Option<String>,
    #[serde(default)]
    pub session_reset_text: Option<String>,
    #[serde(default)]
    pub session_as_of: Option<String>,
    #[serde(default)]
    pub session_stale: bool,
    #[serde(default)]
    pub monthly_percent: Option<f64>,
    #[serde(default)]
    pub monthly_resets_at: Option<String>,
    #[serde(default)]
    pub monthly_reset_text: Option<String>,
    #[serde(default)]
    pub monthly_as_of: Option<String>,
    #[serde(default)]
    pub monthly_stale: bool,
    #[serde(default)]
    pub window_days: Option<i64>,
    #[serde(default)]
    pub cost_usd: Option<f64>,
    #[serde(default)]
    pub tokens: Option<UsageTokens>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct HarnessUsage {
    #[serde(default)]
    pub id: String,
    #[serde(default)]
    pub label: String,
    #[serde(default)]
    pub used: i64,
    #[serde(default)]
    pub limit: Option<i64>,
    #[serde(default)]
    pub plan: Option<PlanUsage>,
}

/// One plan window line shown in the usage popover.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct UsageWindowRow {
    pub label: String,
    pub text: String,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct UsageWorker {
    #[serde(default)]
    pub session_id: i64,
    #[serde(default)]
    pub board_id: i64,
    #[serde(default)]
    pub project: String,
    #[serde(default)]
    pub ticket_id: i64,
    #[serde(default)]
    pub slug: String,
    #[serde(default)]
    pub title: String,
    #[serde(default)]
    pub harness: String,
    #[serde(default)]
    pub activity: String,
    #[serde(default)]
    pub column: String,
    #[serde(default)]
    pub idle_seconds: i64,
    #[serde(default)]
    pub running_seconds: i64,
    #[serde(default)]
    pub last_output_at: Option<String>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct UsageResponse {
    #[serde(default)]
    pub generated_at: String,
    #[serde(default)]
    pub harnesses: Vec<HarnessUsage>,
    #[serde(default)]
    pub workers: Vec<UsageWorker>,
}

#[derive(Debug, Clone, Default, PartialEq)]
pub struct UsageWorkerGroup {
    pub harness: String,
    pub label: String,
    pub workers: Vec<UsageWorker>,
}

pub fn harness_short_label(id: &str, fallback: &str) -> String {
    match id {
        "claude" => "Claude".to_string(),
        "agy" => "agy".to_string(),
        "opencode" => "OpenCode".to_string(),
        "codex" => "Codex".to_string(),
        _ if !fallback.is_empty() => fallback.to_string(),
        _ => id.to_string(),
    }
}

pub fn format_percent(p: f64) -> String {
    if (p.fract()).abs() < f64::EPSILON {
        format!("{p:.0}%")
    } else {
        format!("{p:.1}%")
    }
}

pub fn format_cost(usd: f64) -> String {
    format!("${usd:.2}")
}

pub fn format_tokens(n: i64) -> String {
    if n >= 1_000_000 {
        format!("{:.1}M", n as f64 / 1_000_000.0)
    } else if n >= 1_000 {
        format!("{:.1}k", n as f64 / 1_000.0)
    } else {
        n.to_string()
    }
}

pub fn format_duration(seconds: i64) -> String {
    let s = seconds.max(0);
    if s < 60 {
        format!("{s}s")
    } else if s < 3600 {
        format!("{}m", s / 60)
    } else {
        let h = s / 3600;
        let m = (s % 3600) / 60;
        if m > 0 {
            format!("{h}h {m}m")
        } else {
            format!("{h}h")
        }
    }
}

pub fn format_iso_time(s: &str) -> String {
    let trimmed = s.trim();
    if let (Some(date), Some(time)) = (trimmed.get(0..10), trimmed.get(11..16)) {
        let date_ok = date.as_bytes().get(4) == Some(&b'-');
        let time_ok = time.as_bytes().get(2) == Some(&b':');
        if date_ok && time_ok {
            if trimmed.ends_with('Z') || trimmed.ends_with('z') {
                return format!("{date} {time} UTC");
            }
            if let Some(tail) = trimmed.get(16..) {
                if let Some(idx) = tail.rfind(['+', '-']) {
                    let off = &tail[idx..];
                    let ob = off.as_bytes();
                    let offset_ok = (ob.len() == 6 && ob[3] == b':') || ob.len() == 5;
                    if offset_ok && ob[0].is_ascii_punctuation() {
                        return format!("{date} {time} {off}");
                    }
                }
            }
            return format!("{date} {time} UTC");
        }
    }
    trimmed.to_string()
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Window {
    Session,
    Weekly,
    Monthly,
}

impl Window {
    pub fn label(self) -> &'static str {
        match self {
            Window::Session => "ses",
            Window::Weekly => "wk",
            Window::Monthly => "mo",
        }
    }
}

impl HarnessUsage {
    pub fn headline_stale(&self) -> bool {
        let Some(plan) = &self.plan else { return false };
        match self.plan_window() {
            Some(Window::Session) => plan.session_stale,
            Some(Window::Weekly) => plan.weekly_stale,
            Some(Window::Monthly) => plan.monthly_stale,
            None => false,
        }
    }

    pub fn warning(&self) -> bool {
        !self.headline_stale() && self.plan_percent().is_some_and(|v| v > 80.0)
    }

    /// The fullest plan window: its percentage and window. Plans that only
    /// carry cost/token totals expose no percentage here and fall back to
    /// worker slots or cost.
    pub fn plan_headline(&self) -> Option<(f64, Window)> {
        let plan = self.plan.as_ref()?;
        let mut best: Option<(f64, Window)> = None;
        for (percent, window) in [
            (plan.session_percent, Window::Session),
            (plan.weekly_percent, Window::Weekly),
            (plan.monthly_percent, Window::Monthly),
        ] {
            let Some(percent) = percent else { continue };
            if best.is_none_or(|(current, _)| percent > current) {
                best = Some((percent, window));
            }
        }
        best
    }

    /// The plan percentage to show in the header ring: the fullest of the
    /// session, weekly and monthly limits.
    pub fn plan_percent(&self) -> Option<f64> {
        self.plan_headline().map(|(pct, _)| pct)
    }

    /// The plan window behind the header ring, or None when the ring's
    /// fraction comes from worker slots instead of a plan percentage.
    pub fn plan_window(&self) -> Option<Window> {
        self.plan_headline().map(|(_, window)| window)
    }

    /// Fraction in `0.0..=1.0` for the header usage ring: the plan percentage
    /// when the server reports one, otherwise used workers over the harness
    /// cap. A missing or zero cap yields an empty ring.
    pub fn usage_fraction(&self) -> f64 {
        if let Some(pct) = self.plan_percent() {
            return (pct / 100.0).clamp(0.0, 1.0);
        }
        match self.limit {
            Some(limit) if limit > 0 => (self.used.max(0) as f64 / limit as f64).clamp(0.0, 1.0),
            _ => 0.0,
        }
    }

    /// Whether the ring should be drawn empty and dimmed: the harness is capped
    /// at zero (or has no usable cap) and exposes no plan percentage.
    pub fn ring_dimmed(&self) -> bool {
        self.plan_percent().is_none() && self.limit.unwrap_or(0) <= 0
    }

    pub fn chip_text(&self) -> String {
        let label = harness_short_label(&self.id, &self.label);
        let count = match self.limit {
            Some(limit) => format!("{}/{}", self.used, limit),
            None => self.used.to_string(),
        };
        let mut out = format!("{label} {count}");
        if let Some((pct, window)) = self.plan_headline() {
            let label = if self.id == "claude" && window == Window::Session {
                "5h"
            } else {
                window.label()
            };
            let status = if self.headline_stale() { "stale " } else { "" };
            out.push_str(&format!(" · {status}{} {label}", format_percent(pct)));
        }
        if let Some(plan) = &self.plan {
            if self.id == "opencode" {
                if let Some(cost) = plan.cost_usd {
                    out.push_str(&format!(
                        " · {} {}d",
                        format_cost(cost),
                        plan.window_days.unwrap_or(7)
                    ));
                }
            }
        }
        out
    }

    pub fn tooltip(&self) -> String {
        self.tooltip_at(now_unix())
    }

    pub fn freshness_text(&self) -> Option<String> {
        self.freshness_text_at(now_unix())
    }

    pub fn freshness_text_at(&self, now: i64) -> Option<String> {
        let p = self.plan.as_ref()?;
        let as_of = p.last_seen_at.as_deref()?;
        let age = format_observation_age(as_of, now);
        Some(if p.stale {
            format!("stale · as of {age}")
        } else {
            format!("as of {age}")
        })
    }

    pub fn window_rows(&self) -> Vec<UsageWindowRow> {
        self.window_rows_at(now_unix())
    }

    /// Each plan window with its reset time and observation age, listed in
    /// the usage popover instead of living only in a hover tooltip.
    pub fn window_rows_at(&self, now: i64) -> Vec<UsageWindowRow> {
        let Some(p) = &self.plan else {
            return Vec::new();
        };
        let mut rows = Vec::new();
        if let Some(pct) = p.session_percent {
            let reset = reset_suffix(
                p.session_resets_at.as_deref(),
                p.session_reset_text.as_deref(),
                now,
            );
            let as_of = format_observation(p.session_as_of.as_deref(), p.session_stale, now);
            let label = if self.id == "claude" {
                "5-hour session limit"
            } else {
                "Session limit"
            };
            rows.push(UsageWindowRow {
                label: label.to_string(),
                text: format!("{}{reset}{as_of}", format_percent(pct)),
            });
        }
        if let Some(pct) = p.weekly_percent {
            let reset = reset_suffix(
                p.weekly_resets_at.as_deref(),
                p.weekly_reset_text.as_deref(),
                now,
            );
            let as_of = format_observation(p.weekly_as_of.as_deref(), p.weekly_stale, now);
            rows.push(UsageWindowRow {
                label: "Weekly limit".to_string(),
                text: format!("{}{reset}{as_of}", format_percent(pct)),
            });
        }
        if let Some(pct) = p.monthly_percent {
            let reset = reset_suffix(
                p.monthly_resets_at.as_deref(),
                p.monthly_reset_text.as_deref(),
                now,
            );
            let as_of = format_observation(p.monthly_as_of.as_deref(), p.monthly_stale, now);
            rows.push(UsageWindowRow {
                label: "Monthly limit".to_string(),
                text: format!("{}{reset}{as_of}", format_percent(pct)),
            });
        }
        rows
    }

    pub fn tooltip_at(&self, now: i64) -> String {
        let label = if self.label.is_empty() {
            harness_short_label(&self.id, &self.id)
        } else {
            self.label.clone()
        };
        let cap = match self.limit {
            Some(limit) => format!("{}/{}", self.used, limit),
            None => self.used.to_string(),
        };
        let mut lines = vec![format!("{label}: {cap} workers")];
        if let Some(p) = &self.plan {
            for row in self.window_rows_at(now) {
                lines.push(format!("{}: {}", row.label, row.text));
            }
            let mut parts: Vec<String> = Vec::new();
            if let Some(cost) = p.cost_usd {
                parts.push(format_cost(cost));
            }
            if let Some(t) = p.tokens.as_ref() {
                parts.push(format!(
                    "{} tokens ({} in, {} out)",
                    format_tokens(t.total),
                    t.input,
                    t.output
                ));
            }
            if !parts.is_empty() {
                lines.push(format!(
                    "Last {} days: {}",
                    p.window_days.unwrap_or(7),
                    parts.join(" · ")
                ));
            }
            if let Some(seen) = p.last_seen_at.as_deref() {
                let source = if p.source.is_empty() {
                    String::new()
                } else {
                    format!(" ({})", p.source)
                };
                lines.push(format!(
                    "Last seen {}{}",
                    format_observation_age(seen, now),
                    source
                ));
            }
        }
        lines.join("\n")
    }
}

fn reset_suffix(resets_at: Option<&str>, reset_text: Option<&str>, now: i64) -> String {
    if let Some(at) = resets_at {
        let Some(reset) = parse_rfc3339_unix(at) else {
            return format!(" · resets {}", format_iso_time(at));
        };
        if reset <= now {
            return " · reset due".to_string();
        }
        return format!(" · resets in {}", format_countdown(reset - now));
    }
    reset_text
        .map(|r| format!(" · resets {r}"))
        .unwrap_or_default()
}

pub(crate) fn format_observation_age(as_of: &str, now: i64) -> String {
    let Some(observed) = parse_rfc3339_unix(as_of) else {
        return as_of.to_string();
    };
    let seconds = (now - observed).max(0);
    if seconds < 60 {
        "just now".to_string()
    } else if seconds < 3600 {
        format!("{}m ago", seconds / 60)
    } else if seconds < 86400 {
        format!("{}h ago", seconds / 3600)
    } else {
        format!("{}d ago", seconds / 86400)
    }
}

fn format_observation(as_of: Option<&str>, stale: bool, now: i64) -> String {
    let mut text = if stale {
        " · stale".to_owned()
    } else {
        String::new()
    };
    if let Some(time) = as_of {
        text.push_str(&format!(" · as of {}", format_observation_age(time, now)));
    }
    text
}

pub fn fallback_usage_workers(q: &QueueSummary) -> Vec<UsageWorker> {
    q.workers
        .iter()
        .map(|w| {
            let board_id = if w.board_id > 0 {
                w.board_id
            } else {
                q.board_id
            };
            UsageWorker {
                session_id: w.session_id,
                board_id,
                project: String::new(),
                ticket_id: w.ticket_id,
                slug: w.slug.clone(),
                title: w.title.clone(),
                harness: if w.harness.is_empty() {
                    "agent".to_string()
                } else {
                    w.harness.clone()
                },
                activity: w.activity.clone(),
                column: w.column.clone(),
                idle_seconds: w.idle_seconds,
                running_seconds: 0,
                last_output_at: None,
            }
        })
        .collect()
}

pub fn worker_groups_from_workers(
    workers: &[UsageWorker],
    harnesses: &[HarnessUsage],
) -> Vec<UsageWorkerGroup> {
    let harness_id = |w: &UsageWorker| -> String {
        if w.harness.is_empty() {
            "agent".to_string()
        } else {
            w.harness.clone()
        }
    };
    let mut groups: Vec<UsageWorkerGroup> = Vec::new();
    for h in harnesses {
        let matched: Vec<UsageWorker> = workers
            .iter()
            .filter(|w| harness_id(w) == h.id)
            .cloned()
            .collect();
        if !matched.is_empty() {
            groups.push(UsageWorkerGroup {
                harness: h.id.clone(),
                label: if h.label.is_empty() {
                    harness_short_label(&h.id, &h.id)
                } else {
                    h.label.clone()
                },
                workers: matched,
            });
        }
    }
    for w in workers {
        let id = harness_id(w);
        if groups.iter().any(|g| g.harness == id) {
            continue;
        }
        let matched: Vec<UsageWorker> = workers
            .iter()
            .filter(|x| harness_id(x) == id)
            .cloned()
            .collect();
        groups.push(UsageWorkerGroup {
            label: harness_short_label(&id, &id),
            harness: id,
            workers: matched,
        });
    }
    groups
}

/// The harnesses always shown in the native header status widget, in display
/// order (the server's harness registry order).
pub const HEADER_HARNESS_IDS: [&str; 4] = ["claude", "agy", "opencode", "codex"];

/// One harness's header ring: which icon to draw, how full the ring is, whether
/// it is dimmed (capped at zero/unavailable), and the exact tooltip numbers.
#[derive(Debug, Clone, PartialEq)]
pub struct HarnessRing {
    pub id: &'static str,
    pub label: String,
    pub fraction: f64,
    pub dimmed: bool,
    pub stale: bool,
    pub window: Option<Window>,
    pub tooltip: String,
}

/// Builds the header rings for `claude`, `agy`, `opencode` and `codex`. Missing
/// harnesses or a missing usage response still produce an empty, dimmed ring.
pub fn harness_rings(usage: Option<&UsageResponse>) -> Vec<HarnessRing> {
    harness_rings_at(usage, now_unix())
}

pub fn harness_rings_at(usage: Option<&UsageResponse>, now: i64) -> Vec<HarnessRing> {
    HEADER_HARNESS_IDS
        .iter()
        .map(|&id| {
            if let Some(h) = usage.and_then(|u| u.harnesses.iter().find(|h| h.id == id)) {
                return HarnessRing {
                    id,
                    label: harness_short_label(id, &h.label),
                    fraction: h.usage_fraction(),
                    dimmed: h.ring_dimmed(),
                    stale: h.headline_stale(),
                    window: h.plan_window(),
                    tooltip: h.tooltip_at(now),
                };
            }
            let label = harness_short_label(id, id);
            HarnessRing {
                id,
                fraction: 0.0,
                dimmed: true,
                stale: false,
                window: None,
                tooltip: format!("{label}: usage unavailable"),
                label,
            }
        })
        .collect()
}

impl UsageResponse {
    pub fn worker_groups(&self) -> Vec<UsageWorkerGroup> {
        worker_groups_from_workers(&self.workers, &self.harnesses)
    }

    /// Key for the native popover cache. `generated_at` changes on every poll
    /// even when the rest of the payload is identical, so it is excluded.
    pub fn popover_cache_key(&self) -> String {
        let mut copy = self.clone();
        copy.generated_at.clear();
        format!("{copy:?}")
    }
}

impl QueueSummary {
    pub fn fallback_worker_groups(&self) -> Vec<UsageWorkerGroup> {
        worker_groups_from_workers(&fallback_usage_workers(self), &[])
    }
}

pub fn worker_duration_seconds(w: &UsageWorker) -> i64 {
    if w.activity == "working" || w.activity == "reviewing" {
        if w.running_seconds > 0 {
            w.running_seconds
        } else {
            w.idle_seconds.max(0)
        }
    } else {
        w.idle_seconds.max(0)
    }
}

/// Words a worker as its ticket is worded everywhere else.
pub fn activity_label(activity: &str, column: &str) -> String {
    let session = AgentStateSession {
        activity,
        ..Default::default()
    };
    match agent_state(column, Some(session), None, false) {
        Some(state) => state.label.to_string(),
        None if activity.is_empty() => "unknown".to_string(),
        None => activity.to_string(),
    }
}
