use crate::protocol::{BoardEventEnvelope, BoardGrouping, SseParser};
use futures_util::StreamExt;
use serde::{Deserialize, Serialize};
use std::collections::BTreeMap;
use std::time::Duration;
use tokio::sync::mpsc;

/// The HTTP API version this app was built for. Bump it with `APIVersion` in
/// `internal/api/apiversion.go`; a Go test fails until they agree. See
/// `docs/guide/api-versions.md`.
pub const API_VERSION: u32 = 5;

/// `GET /api/version`: the server's build and the API version it speaks.
#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct ServerInfo {
    #[serde(default)]
    pub version: String,
    #[serde(default)]
    pub commit: String,
    /// 0 from a server too old to report one.
    #[serde(default)]
    pub api_version: u32,
}

/// The server speaks a different API version than this app was built for.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum ApiVersionMismatch {
    /// The server lacks endpoints this app calls: deploy master.
    ServerOlder { server: u32, client: u32 },
    /// The server has moved on: this app needs rebuilding.
    ServerNewer { server: u32, client: u32 },
}

impl ApiVersionMismatch {
    /// Compares a server's API version with this app's; `None` when they match.
    pub fn check(server: u32, client: u32) -> Option<Self> {
        match server.cmp(&client) {
            std::cmp::Ordering::Less => Some(Self::ServerOlder { server, client }),
            std::cmp::Ordering::Greater => Some(Self::ServerNewer { server, client }),
            std::cmp::Ordering::Equal => None,
        }
    }

    /// The banner text, naming the server's build when it reports one.
    pub fn message(&self, info: &ServerInfo) -> String {
        let build = [info.version.trim(), info.commit.trim()]
            .into_iter()
            .find(|s| !s.is_empty())
            .map(|b| format!(", build {}", b.chars().take(12).collect::<String>()))
            .unwrap_or_default();
        match *self {
            Self::ServerOlder { server, client } => format!(
                "Server is older than this app (API v{server}{build}; app needs v{client}): deploy master. Until then some features will fail."
            ),
            Self::ServerNewer { server, client } => format!(
                "Server is newer than this app (API v{server}{build}; app built for v{client}): rebuild the app."
            ),
        }
    }
}

/// The banner to show for a server's `/api/version`, or `None` when it speaks
/// this app's API version (or couldn't be asked).
pub fn api_version_banner(info: Option<&ServerInfo>) -> Option<String> {
    let info = info?;
    ApiVersionMismatch::check(info.api_version, API_VERSION).map(|m| m.message(info))
}

#[derive(Debug, Clone, Deserialize)]
pub struct Board {
    pub id: i64,
    pub name: String,
    #[serde(default)]
    pub repo_path: String,
    #[serde(default)]
    pub project_dir: String,
    /// Names of the board's configured director.staff agents.
    #[serde(default)]
    pub staff: Vec<String>,
}

impl BoardGrouping for Board {
    fn id(&self) -> i64 {
        self.id
    }
    fn name(&self) -> &str {
        &self.name
    }
    fn repo_path(&self) -> &str {
        &self.repo_path
    }
    fn project_dir(&self) -> &str {
        &self.project_dir
    }
}

#[derive(Debug, Clone, Deserialize)]
pub struct Column {
    pub id: i64,
    pub name: String,
    #[serde(default)]
    pub position: i64,
}

#[derive(Debug, Clone, Deserialize)]
pub struct Ticket {
    pub id: i64,
    pub column_id: i64,
    pub title: String,
    #[serde(default)]
    pub slug: String,
    #[serde(default)]
    pub body: String,
    #[serde(default)]
    pub position: i64,
    #[serde(default)]
    pub archived_at: Option<i64>,
    #[serde(default)]
    pub labels: Vec<String>,
    #[serde(default)]
    pub reporter: String,
}

#[derive(Debug, Clone, Deserialize)]
pub struct Session {
    pub id: i64,
    pub ticket_id: i64,
    #[serde(default)]
    pub worktree_path: String,
    #[serde(default)]
    pub branch_name: String,
    #[serde(default)]
    pub status: String,
    #[serde(default)]
    pub activity: String,
    #[serde(default)]
    pub harness: Option<String>,
    #[serde(default)]
    pub pr_number: Option<i64>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct SessionDiff {
    #[serde(default)]
    pub base: String,
    #[serde(default)]
    pub patch: String,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct TaskRun {
    pub id: i64,
    #[serde(default)]
    pub session_id: i64,
    #[serde(default)]
    pub task_label: String,
    #[serde(default)]
    pub command: String,
    #[serde(default)]
    pub status: String,
    #[serde(default)]
    pub exit_code: Option<i32>,
    #[serde(default)]
    pub started_at: i64,
    #[serde(default)]
    pub stopped_at: Option<i64>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct PRCheckEntry {
    #[serde(default)]
    pub name: String,
    #[serde(default)]
    pub url: String,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct PRChecks {
    #[serde(default)]
    pub total: i32,
    #[serde(default)]
    pub success: i32,
    #[serde(default)]
    pub failure: i32,
    #[serde(default)]
    pub pending: i32,
    #[serde(default)]
    pub failing: Vec<PRCheckEntry>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct PRDetail {
    #[serde(default)]
    pub additions: i64,
    #[serde(default)]
    pub deletions: i64,
    #[serde(default)]
    pub review_decision: String,
    #[serde(default)]
    pub checks: PRChecks,
}

#[derive(Debug, Clone, Deserialize)]
pub struct BoardState {
    pub board: Board,
    #[serde(default)]
    pub columns: Vec<Column>,
    #[serde(default)]
    pub tickets: Vec<Ticket>,
    #[serde(default)]
    pub sessions: Vec<Session>,
    /// The harness a session with no harness of its own runs.
    #[serde(default)]
    pub default_harness: Option<String>,
}

impl BoardState {
    /// Returns the harness a session runs: its own pick, else the board's
    /// default. `None` when neither is known.
    pub fn session_harness<'a>(&'a self, sess: &'a Session) -> Option<&'a str> {
        [sess.harness.as_deref(), self.default_harness.as_deref()]
            .into_iter()
            .flatten()
            .map(str::trim)
            .find(|h| !h.is_empty())
    }
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct DirectorWorker {
    #[serde(default)]
    pub ticket_id: i64,
    #[serde(default)]
    pub slug: String,
    #[serde(default)]
    pub title: String,
    #[serde(default)]
    pub status: String,
    #[serde(default)]
    pub activity: String,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct QueueWorker {
    #[serde(default)]
    pub board_id: i64,
    #[serde(default)]
    pub session_id: i64,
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
    pub idle_seconds: i64,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct QueueSummary {
    #[serde(default)]
    pub board_id: i64,
    #[serde(default)]
    pub state: String,
    #[serde(default)]
    pub reason: String,
    #[serde(default)]
    pub running_workers: i64,
    #[serde(default)]
    pub waiting_workers: i64,
    #[serde(default)]
    pub reviewing_workers: i64,
    #[serde(default)]
    pub active_workers: i64,
    #[serde(default)]
    pub slots: i64,
    #[serde(default)]
    pub ready_count: i64,
    #[serde(default)]
    pub doing_count: i64,
    #[serde(default)]
    pub director_running: bool,
    #[serde(default)]
    pub paused: bool,
    #[serde(default)]
    pub director_waiting: bool,
    #[serde(default)]
    pub stalled_session: Option<QueueWorker>,
    #[serde(default)]
    pub workers: Vec<QueueWorker>,
}

impl QueueSummary {
    pub fn chip_label(&self) -> String {
        let slots = self.slots.max(1);
        match self.state.as_str() {
            "running" => {
                let reviewing = self.reviewing_workers.max(0);
                if self.running_workers == 0 && reviewing > 0 {
                    return format!(
                        "● REVIEWING {}/{} · READY {}",
                        reviewing, slots, self.ready_count
                    );
                }
                let review_part = if reviewing > 0 {
                    format!(" · {reviewing} REVIEWING")
                } else {
                    String::new()
                };
                if self.waiting_workers > 0 {
                    format!(
                        "● RUNNING {}/{}{} · {} WAITING · READY {}",
                        self.running_workers,
                        slots,
                        review_part,
                        self.waiting_workers,
                        self.ready_count
                    )
                } else {
                    format!(
                        "● RUNNING {}/{}{} · READY {}",
                        self.running_workers, slots, review_part, self.ready_count
                    )
                }
            }
            "stalled" => {
                if !self.reason.is_empty() {
                    format!("● STALLED · {} · READY {}", self.reason, self.ready_count)
                } else {
                    format!(
                        "● STALLED {}/{} · READY {}",
                        self.running_workers, slots, self.ready_count
                    )
                }
            }
            _ => format!("○ IDLE · READY {}", self.ready_count),
        }
    }

    pub fn compact_chip_label(&self) -> String {
        let slots = self.slots.max(1);
        match self.state.as_str() {
            "running" => {
                let reviewing = self.reviewing_workers.max(0);
                if self.running_workers == 0 && reviewing > 0 {
                    format!(
                        "● REVIEWING {}/{} · R{}",
                        reviewing, slots, self.ready_count
                    )
                } else {
                    format!(
                        "● {}/{} · R{}",
                        self.running_workers, slots, self.ready_count
                    )
                }
            }
            "stalled" => format!("● STALLED · R{}", self.ready_count),
            _ => format!("○ IDLE · R{}", self.ready_count),
        }
    }

    pub fn chip_css_class(&self) -> &'static str {
        match self.state.as_str() {
            "running" => "queue-running",
            "stalled" => {
                if self.running_workers == 0 && self.ready_count > 0 {
                    "queue-stalled-critical"
                } else {
                    "queue-stalled"
                }
            }
            _ => "queue-idle",
        }
    }

    pub fn chip_tooltip(&self) -> String {
        let mut lines = Vec::new();
        let state = if self.state.is_empty() {
            "idle"
        } else {
            self.state.as_str()
        };
        lines.push(format!(
            "Queue: {} ({}/{} running, {} reviewing, {} waiting, {} ready)",
            state,
            self.running_workers,
            self.slots.max(1),
            self.reviewing_workers,
            self.waiting_workers,
            self.ready_count
        ));
        if !self.reason.is_empty() {
            lines.push(format!("Reason: {}", self.reason));
        }
        let dir_state = if self.director_running {
            if self.director_waiting {
                "running (waiting on events)"
            } else {
                "running (not waiting on events)"
            }
        } else if self.paused {
            "paused (everything paused)"
        } else {
            "stopped"
        };
        lines.push(format!("Director: {dir_state}"));
        for w in &self.workers {
            let name = if !w.title.is_empty() {
                w.title.as_str()
            } else {
                w.slug.as_str()
            };
            lines.push(format!("• {name}: {} ({}s)", w.activity, w.idle_seconds));
        }
        if self.stalled_session.is_some() {
            lines.push("Click to open stalled session".to_string());
        }
        lines.join("\n")
    }

    /// Combines per-board queue summaries (for example, all project boards under
    /// a monorepo director) into a single studio header summary, using the
    /// director board's liveness and slot budget when available.
    pub fn aggregate(
        board_id: i64,
        summaries: &[QueueSummary],
        director_status: Option<&DirectorStatus>,
    ) -> QueueSummary {
        let mut running_workers = 0i64;
        let mut waiting_workers = 0i64;
        let mut reviewing_workers = 0i64;
        let mut active_workers = 0i64;
        let mut ready_count = 0i64;
        let mut doing_count = 0i64;
        let mut workers = Vec::new();
        let mut stalled_session: Option<QueueWorker> = None;
        let mut stalled_reason = String::new();

        for s in summaries {
            running_workers += s.running_workers;
            waiting_workers += s.waiting_workers;
            reviewing_workers += s.reviewing_workers;
            active_workers += s.active_workers;
            ready_count += s.ready_count;
            doing_count += s.doing_count;
            for w in &s.workers {
                let mut tagged = w.clone();
                if tagged.board_id == 0 {
                    tagged.board_id = s.board_id;
                }
                workers.push(tagged);
            }
            if let Some(stalled) = &s.stalled_session {
                let replace = stalled_session
                    .as_ref()
                    .is_none_or(|cur| stalled.idle_seconds > cur.idle_seconds);
                if replace {
                    let mut tagged = stalled.clone();
                    if tagged.board_id == 0 {
                        tagged.board_id = s.board_id;
                    }
                    stalled_session = Some(tagged);
                    stalled_reason = s.reason.clone();
                }
            }
        }

        let slots = director_status
            .map(|d| d.limits.max_sessions)
            .filter(|&n| n > 0)
            .unwrap_or_else(|| summaries.iter().map(|s| s.slots).max().unwrap_or(1))
            .max(1);
        let director_running = director_status
            .map(|d| d.running)
            .unwrap_or_else(|| summaries.iter().any(|s| s.director_running));
        let paused = summaries.iter().any(|s| s.paused);
        let director_waiting = summaries.iter().any(|s| s.director_waiting);

        let (state, reason) = if stalled_session.is_some() {
            ("stalled".to_string(), stalled_reason)
        } else if ready_count > 0 && active_workers < slots {
            let reason = if paused {
                "paused".to_string()
            } else if !director_running {
                "director not running".to_string()
            } else if !director_waiting && running_workers == 0 {
                "director not waiting on events".to_string()
            } else if active_workers == 0 {
                format!("{ready_count} ready, 0/{slots} slots used")
            } else {
                format!(
                    "{ready_count} ready, {}/{slots} slots free",
                    slots - active_workers
                )
            };
            ("stalled".to_string(), reason)
        } else if active_workers > 0 {
            ("running".to_string(), String::new())
        } else {
            ("idle".to_string(), String::new())
        };

        QueueSummary {
            board_id,
            state,
            reason,
            running_workers,
            waiting_workers,
            reviewing_workers,
            active_workers,
            slots,
            ready_count,
            doing_count,
            director_running,
            paused,
            director_waiting,
            stalled_session,
            workers,
        }
    }

    /// Fallback queue summary derived from loaded `BoardState`s when the server
    /// does not expose `GET /api/boards/{id}/queue` (servers predating 574e5741).
    pub fn from_board_states(
        board_id: i64,
        states: &[&BoardState],
        director_status: Option<&DirectorStatus>,
    ) -> QueueSummary {
        let mut running_workers = 0i64;
        let mut waiting_workers = 0i64;
        let mut reviewing_workers = 0i64;
        let mut ready_count = 0i64;
        let mut doing_count = 0i64;
        let mut workers = Vec::new();

        for bs in states {
            let mut ready_cols = Vec::new();
            let mut doing_cols = Vec::new();
            for c in &bs.columns {
                match c.name.trim().to_ascii_lowercase().as_str() {
                    "ready" | "todo" | "to do" => ready_cols.push(c.id),
                    "doing" | "in progress" => doing_cols.push(c.id),
                    _ => {}
                }
            }

            let mut ticket_by_id = std::collections::HashMap::with_capacity(bs.tickets.len());
            for t in &bs.tickets {
                ticket_by_id.insert(t.id, t);
                if t.archived_at.is_some() {
                    continue;
                }
                if ready_cols.contains(&t.column_id) {
                    ready_count += 1;
                }
                if doing_cols.contains(&t.column_id) {
                    doing_count += 1;
                }
            }

            for sess in &bs.sessions {
                let ticket = ticket_by_id.get(&sess.ticket_id).copied();
                if ticket.is_some_and(|t| t.archived_at.is_some()) {
                    continue;
                }
                let activity = match sess.activity.as_str() {
                    "working" => Some("working"),
                    "reviewing" => Some("reviewing"),
                    "prompt-blocked" => Some("prompt-blocked"),
                    "waiting-for-input" => Some("waiting-for-input"),
                    "" => match sess.status.as_str() {
                        "working" | "starting" => Some("working"),
                        "reviewing" => Some("reviewing"),
                        "awaiting_perm" => Some("prompt-blocked"),
                        _ => None,
                    },
                    _ => None,
                };
                if let Some(activity) = activity {
                    match activity {
                        "reviewing" => reviewing_workers += 1,
                        "working" => running_workers += 1,
                        _ => waiting_workers += 1,
                    }
                    workers.push(QueueWorker {
                        board_id: bs.board.id,
                        session_id: sess.id,
                        ticket_id: sess.ticket_id,
                        slug: ticket.map(|t| t.slug.clone()).unwrap_or_default(),
                        title: ticket.map(|t| t.title.clone()).unwrap_or_default(),
                        harness: bs.session_harness(sess).unwrap_or_default().to_string(),
                        activity: activity.to_string(),
                        idle_seconds: 0,
                    });
                }
            }
        }

        let active_workers = running_workers + waiting_workers + reviewing_workers;
        let slots = director_status
            .map(|d| d.limits.max_sessions)
            .filter(|&n| n > 0)
            .unwrap_or_else(|| active_workers.max(2))
            .max(1);
        let director_running = director_status.is_some_and(|d| d.running);

        let (state, reason) = if active_workers > 0 {
            ("running".to_string(), String::new())
        } else if ready_count > 0 && director_status.is_some() && !director_running {
            ("stalled".to_string(), "director not running".to_string())
        } else {
            ("idle".to_string(), String::new())
        };

        QueueSummary {
            board_id,
            state,
            reason,
            running_workers,
            waiting_workers,
            reviewing_workers,
            active_workers,
            slots,
            ready_count,
            doing_count,
            director_running,
            paused: false,
            director_waiting: false,
            stalled_session: None,
            workers,
        }
    }
}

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
    pub weekly_percent: Option<f64>,
    #[serde(default)]
    pub weekly_resets_at: Option<String>,
    #[serde(default)]
    pub weekly_reset_text: Option<String>,
    #[serde(default)]
    pub session_percent: Option<f64>,
    #[serde(default)]
    pub session_resets_at: Option<String>,
    #[serde(default)]
    pub session_reset_text: Option<String>,
    #[serde(default)]
    pub monthly_percent: Option<f64>,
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

impl PlanUsage {
    pub fn last_seen_text(&self) -> String {
        self.last_seen_at
            .as_deref()
            .map(format_iso_time)
            .unwrap_or_default()
    }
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
    pub fn warning(&self) -> bool {
        self.plan.as_ref().is_some_and(|p| {
            p.weekly_percent.is_some_and(|v| v > 80.0)
                || p.session_percent.is_some_and(|v| v > 80.0)
                || p.monthly_percent.is_some_and(|v| v > 80.0)
        })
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
            out.push_str(&format!(" · {} {}", format_percent(pct), window.label()));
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
            if let Some(pct) = p.weekly_percent {
                let reset = p
                    .weekly_resets_at
                    .as_deref()
                    .map(format_iso_time)
                    .or_else(|| p.weekly_reset_text.clone());
                let reset = reset.map(|r| format!(" · resets {r}")).unwrap_or_default();
                lines.push(format!("Weekly limit: {}{}", format_percent(pct), reset));
            }
            if let Some(pct) = p.session_percent {
                let reset = p
                    .session_resets_at
                    .as_deref()
                    .map(format_iso_time)
                    .or_else(|| p.session_reset_text.clone());
                let reset = reset.map(|r| format!(" · resets {r}")).unwrap_or_default();
                lines.push(format!("Session limit: {}{}", format_percent(pct), reset));
            }
            if let Some(pct) = p.monthly_percent {
                lines.push(format!("Monthly limit: {}", format_percent(pct)));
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
                lines.push(format!("Last seen at {}{}", format_iso_time(seen), source));
            }
        }
        lines.join("\n")
    }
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
    pub window: Option<Window>,
    pub tooltip: String,
}

/// Builds the header rings for `claude`, `agy`, `opencode` and `codex`. Missing
/// harnesses or a missing usage response still produce an empty, dimmed ring.
pub fn harness_rings(usage: Option<&UsageResponse>) -> Vec<HarnessRing> {
    HEADER_HARNESS_IDS
        .iter()
        .map(|&id| {
            if let Some(h) = usage.and_then(|u| u.harnesses.iter().find(|h| h.id == id)) {
                return HarnessRing {
                    id,
                    label: harness_short_label(id, &h.label),
                    fraction: h.usage_fraction(),
                    dimmed: h.ring_dimmed(),
                    window: h.plan_window(),
                    tooltip: h.tooltip(),
                };
            }
            let label = harness_short_label(id, id);
            HarnessRing {
                id,
                fraction: 0.0,
                dimmed: true,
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

pub fn activity_label(activity: &str) -> String {
    match activity {
        "waiting-for-input" => "waiting".to_string(),
        "working" | "reviewing" | "prompt-blocked" | "exited" => activity.to_string(),
        "" => "unknown".to_string(),
        other => other.to_string(),
    }
}

/// The rolling window an insights report covers.
#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct InsightsWindow {
    #[serde(default)]
    pub hours: i64,
    #[serde(default)]
    pub since: String,
    #[serde(default)]
    pub until: String,
    #[serde(default)]
    pub board_id: Option<i64>,
    #[serde(default)]
    pub board_ids: Vec<i64>,
    #[serde(default)]
    pub scope: String,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsThroughput {
    #[serde(default)]
    pub done_tickets: i64,
    #[serde(default)]
    pub done_per_hour: f64,
    #[serde(default)]
    pub done_tickets_per_day: BTreeMap<String, i64>,
    #[serde(default)]
    pub landed_commits: i64,
    #[serde(default)]
    pub landed_commits_per_day: BTreeMap<String, i64>,
    #[serde(default)]
    pub ready_to_done_tickets: i64,
    #[serde(default)]
    pub median_ready_to_done_seconds: Option<f64>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsHarnessSpend {
    #[serde(default)]
    pub id: String,
    #[serde(default)]
    pub label: String,
    #[serde(default)]
    pub source: String,
    #[serde(default)]
    pub window_days: i64,
    #[serde(default)]
    pub tokens: Option<UsageTokens>,
    #[serde(default)]
    pub cost_usd: Option<f64>,
    #[serde(default)]
    pub percent_only: bool,
    #[serde(default)]
    pub weekly_percent: Option<f64>,
    #[serde(default)]
    pub weekly_resets_at: Option<String>,
    #[serde(default)]
    pub session_percent: Option<f64>,
    #[serde(default)]
    pub session_resets_at: Option<String>,
    #[serde(default)]
    pub monthly_percent: Option<f64>,
    #[serde(default)]
    pub last_seen_at: Option<String>,
}

impl InsightsHarnessSpend {
    pub fn display_label(&self) -> String {
        harness_short_label(&self.id, &self.label)
    }

    /// One-line summary of whatever usage signal this harness reports.
    pub fn summary_text(&self) -> String {
        let mut parts = Vec::new();
        if let Some(pct) = self.weekly_percent {
            parts.push(format!("{} wk", format_percent(pct)));
        }
        if let Some(pct) = self.session_percent {
            parts.push(format!("{} ses", format_percent(pct)));
        }
        if let Some(pct) = self.monthly_percent {
            parts.push(format!("{} mo", format_percent(pct)));
        }
        if let Some(cost) = self.cost_usd {
            parts.push(format_cost(cost));
        }
        if let Some(tokens) = &self.tokens {
            parts.push(format!("{} tokens", format_tokens(tokens.total)));
        }
        if self.percent_only {
            parts.push("percent only".to_string());
        }
        if parts.is_empty() {
            "no usage recorded".to_string()
        } else {
            parts.join(" · ")
        }
    }
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsSpend {
    #[serde(default)]
    pub scope: String,
    #[serde(default)]
    pub window_days: i64,
    #[serde(default)]
    pub harnesses: Vec<InsightsHarnessSpend>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct InsightsQuality {
    #[serde(default)]
    pub auto_review_rounds: i64,
    #[serde(default)]
    pub auto_review_lgtm: i64,
    #[serde(default)]
    pub auto_review_changes_needed: i64,
    #[serde(default)]
    pub auto_review_errors: i64,
    #[serde(default)]
    pub auto_review_max_round: i64,
    #[serde(default)]
    pub review_notes: i64,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsEfficiencyException {
    #[serde(default)]
    pub metric: String,
    #[serde(default)]
    pub current: f64,
    #[serde(default)]
    pub baseline: f64,
    #[serde(default)]
    pub delta: f64,
    #[serde(default)]
    pub current_n: i64,
    #[serde(default)]
    pub baseline_n: i64,
    #[serde(default)]
    pub ticket_slugs: Vec<String>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsEfficiency {
    #[serde(default)]
    pub landed_tickets: i64,
    #[serde(default)]
    pub timeout_tickets: i64,
    #[serde(default)]
    pub timeout_rate: Option<f64>,
    #[serde(default)]
    pub changes_needed_tickets: i64,
    #[serde(default)]
    pub changes_needed_rate: Option<f64>,
    #[serde(default)]
    pub first_pass_lgtm_tickets: i64,
    #[serde(default)]
    pub first_pass_lgtm_rate: Option<f64>,
    #[serde(default)]
    pub rounds: i64,
    #[serde(default)]
    pub rounds_per_ticket: Option<f64>,
    #[serde(default)]
    pub median_ready_to_doing_seconds: Option<f64>,
    #[serde(default)]
    pub ready_to_doing_tickets: i64,
    #[serde(default)]
    pub median_doing_to_review_seconds: Option<f64>,
    #[serde(default)]
    pub doing_to_review_tickets: i64,
    #[serde(default)]
    pub median_review_to_done_seconds: Option<f64>,
    #[serde(default)]
    pub review_to_done_tickets: i64,
    #[serde(default)]
    pub exceptions: Vec<InsightsEfficiencyException>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct InsightsHarnessWorkforce {
    #[serde(default)]
    pub id: String,
    #[serde(default)]
    pub label: String,
    #[serde(default)]
    pub used: i64,
    #[serde(default)]
    pub limit: Option<i64>,
}

impl InsightsHarnessWorkforce {
    pub fn display_label(&self) -> String {
        harness_short_label(&self.id, &self.label)
    }

    pub fn usage_text(&self) -> String {
        match self.limit {
            Some(0) => format!("{} / 0 (no capacity)", self.used),
            Some(limit) => format!("{} / {}", self.used, limit),
            None => format!("{} (uncapped)", self.used),
        }
    }

    /// Fraction in `0.0..=1.0` of the harness cap, for the workforce bar.
    pub fn usage_fraction(&self) -> f64 {
        match self.limit {
            Some(limit) if limit > 0 => (self.used.max(0) as f64 / limit as f64).clamp(0.0, 1.0),
            _ => 0.0,
        }
    }
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsWorkforce {
    #[serde(default)]
    pub worker_seconds: i64,
    #[serde(default)]
    pub worker_seconds_per_day: BTreeMap<String, i64>,
    #[serde(default)]
    pub worker_hours: f64,
    #[serde(default)]
    pub sessions_started: i64,
    #[serde(default)]
    pub sessions_stopped: i64,
    #[serde(default)]
    pub harnesses: Vec<InsightsHarnessWorkforce>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct InsightsReliability {
    #[serde(default)]
    pub scope: String,
    #[serde(default)]
    pub error_board_id: Option<i64>,
    #[serde(default)]
    pub error_tickets_filed: i64,
    #[serde(default)]
    pub error_tickets_closed_as_noise: i64,
    #[serde(default)]
    pub error_tickets_noise_total: i64,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsResponse {
    #[serde(default)]
    pub generated_at: String,
    #[serde(default)]
    pub window: InsightsWindow,
    #[serde(default)]
    pub throughput: InsightsThroughput,
    #[serde(default)]
    pub spend: InsightsSpend,
    #[serde(default)]
    pub quality_loop: InsightsQuality,
    #[serde(default)]
    pub efficiency: InsightsEfficiency,
    #[serde(default)]
    pub workforce: InsightsWorkforce,
    #[serde(default)]
    pub reliability: InsightsReliability,
    /// Per-day or per-week series; empty from servers older than trends.
    #[serde(default)]
    pub trends: InsightsTrends,
}

/// One day or week of `trends.buckets`; `start` is its first UTC day.
#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsTrendBucket {
    #[serde(default)]
    pub start: String,
    #[serde(default)]
    pub days: i64,
    #[serde(default)]
    pub landed_tickets: i64,
    #[serde(default)]
    pub first_pass_lgtm_tickets: i64,
    #[serde(default)]
    pub changes_needed_tickets: i64,
    #[serde(default)]
    pub done_tickets: i64,
    #[serde(default)]
    pub landed_commits: i64,
    #[serde(default)]
    pub worker_seconds: i64,
    #[serde(default)]
    pub cycle_tickets: i64,
    #[serde(default)]
    pub median_cycle_seconds: Option<f64>,
}

/// Landed-ticket totals over one window, for period-over-period deltas.
#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsTrendTotals {
    #[serde(default)]
    pub landed_tickets: i64,
    #[serde(default)]
    pub first_pass_lgtm_tickets: i64,
    #[serde(default)]
    pub changes_needed_tickets: i64,
    #[serde(default)]
    pub cycle_tickets: i64,
    #[serde(default)]
    pub median_cycle_seconds: Option<f64>,
}

/// The trends section of `GET /api/insights`.
#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
pub struct InsightsTrends {
    /// `"day"` or `"week"`; empty when the server predates trends.
    #[serde(default)]
    pub bucket: String,
    #[serde(default)]
    pub buckets: Vec<InsightsTrendBucket>,
    #[serde(default)]
    pub current: InsightsTrendTotals,
    #[serde(default)]
    pub previous: InsightsTrendTotals,
}

/// Humanizes a duration in seconds, e.g. `45s`, `12m`, `2h 15m`, `1d 3h`.
pub fn format_human_duration(seconds: f64) -> String {
    if !seconds.is_finite() || seconds < 0.0 {
        return "—".to_string();
    }
    let s = seconds.round() as i64;
    if s < 60 {
        format!("{s}s")
    } else if s < 3600 {
        format!("{}m", s / 60)
    } else if s < 86_400 {
        let h = s / 3600;
        let m = (s % 3600) / 60;
        if m > 0 {
            format!("{h}h {m}m")
        } else {
            format!("{h}h")
        }
    } else {
        let d = s / 86_400;
        let h = (s % 86_400) / 3600;
        if h > 0 {
            format!("{d}d {h}h")
        } else {
            format!("{d}d")
        }
    }
}

/// Formats a per-hour rate without trailing zeros (`2`, `0.5`, `1.25`).
pub fn format_rate(per_hour: f64) -> String {
    if !per_hour.is_finite() {
        return "—".to_string();
    }
    let s = format!("{per_hour:.2}");
    let trimmed = s.trim_end_matches('0').trim_end_matches('.');
    if trimmed.is_empty() || trimmed == "-0" {
        "0".to_string()
    } else {
        trimmed.to_string()
    }
}

/// The director settings in the board's `.board/board.json`, defaults filled in.
#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct DirectorLimits {
    /// `"interactive"` or `"operator"`.
    #[serde(default)]
    pub mode: String,
    #[serde(default)]
    pub max_sessions: i64,
    #[serde(default)]
    pub max_jobs_per_hour: i64,
    /// The harness every worker runs; empty lets the director pick.
    #[serde(default)]
    pub worker_harness: String,
    /// What the director may not do on its own: `workers`, `jobs`, `land`.
    #[serde(default)]
    pub forbid: Vec<String>,
}

impl DirectorLimits {
    pub fn operator(&self) -> bool {
        self.mode == "operator"
    }

    pub fn may(&self, act: &str) -> bool {
        !self.forbid.iter().any(|f| f == act)
    }
}

/// A change to the director settings; `None` fields are left as they are.
#[derive(Debug, Clone, Default, Serialize, PartialEq, Eq)]
pub struct DirectorSettingsPatch {
    #[serde(skip_serializing_if = "Option::is_none")]
    pub mode: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub max_sessions: Option<i64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub max_jobs_per_hour: Option<i64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub worker_harness: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub forbid: Option<Vec<String>>,
}

/// The director's brief, `.board/director.md`.
#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct DirectorBrief {
    #[serde(default)]
    pub path: String,
    #[serde(default)]
    pub text: String,
    #[serde(default)]
    pub exists: bool,
}

/// One message of a director or staff conversation.
#[allow(dead_code)]
/// Outcome of probing a staff agent's `/screen` endpoint.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum StaffScreen {
    /// The agent is running; carries the rendered screen text.
    Running(String),
    /// `409`: the named agent isn't running.
    NotRunning,
    /// `404`: the board doesn't configure a staff agent by that name.
    NotFound,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct Turn {
    #[serde(default)]
    pub role: String,
    #[serde(default)]
    pub text: String,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct DirectorStatus {
    #[serde(default)]
    pub enabled: bool,
    #[serde(default)]
    pub running: bool,
    #[serde(default)]
    pub agent: Option<String>,
    /// Whether `.board/director.md` exists.
    #[serde(default)]
    pub brief: bool,
    #[serde(default)]
    pub limits: DirectorLimits,
    #[serde(default)]
    pub workers: Vec<DirectorWorker>,
}

impl DirectorStatus {
    /// Returns the active director harness label, defaulting to `"agy"` when unset.
    pub fn agent_label(&self) -> &str {
        self.agent
            .as_deref()
            .map(str::trim)
            .filter(|s| !s.is_empty())
            .unwrap_or("agy")
    }
}

/// The server-wide pause switch.
#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct PauseState {
    #[serde(default)]
    pub paused: bool,
}

#[derive(Debug, Clone, Deserialize, PartialEq, Eq)]
pub struct InboxItem {
    #[serde(default)]
    pub board_id: i64,
    pub slug: String,
    pub title: String,
    pub question: String,
    #[serde(default)]
    pub options: Vec<String>,
    #[serde(default)]
    pub recommended: Option<String>,
}

#[derive(Debug, Clone, Deserialize)]
pub struct FileNote {
    #[serde(default)]
    pub at: String,
    #[serde(default)]
    pub author: String,
    #[serde(default)]
    pub text: String,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct FileAttachment {
    #[serde(default)]
    pub path: String,
    #[serde(default)]
    pub kind: String,
    #[serde(default)]
    pub caption: String,
    #[serde(default)]
    pub group: String,
    #[serde(default)]
    pub added: String,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct FileQuestion {
    #[serde(default)]
    pub question: String,
    #[serde(default)]
    pub answer: String,
}

#[derive(Debug, Clone, Deserialize)]
pub struct FileTicket {
    #[serde(default)]
    pub body: Option<String>,
    #[serde(default)]
    pub lane: String,
    #[serde(default)]
    pub labels: Vec<String>,
    #[serde(default)]
    pub reporter: String,
    #[serde(default)]
    pub notes: Vec<FileNote>,
    #[serde(default)]
    pub attachments: Vec<FileAttachment>,
    #[serde(default)]
    pub needs_user: Option<FileQuestion>,
}

impl FileTicket {
    /// The open question put to the user, if any.
    pub fn open_question(&self) -> Option<&str> {
        self.needs_user
            .as_ref()
            .filter(|q| q.answer.trim().is_empty())
            .map(|q| q.question.trim())
            .filter(|q| !q.is_empty())
    }
}

#[derive(Debug, Clone, Deserialize, PartialEq, Eq)]
pub struct ProgressStill {
    pub slug: String,
    pub title: String,
    pub index: usize,
    pub caption: String,
    #[serde(default)]
    pub group: String,
    #[serde(default)]
    pub added: String,
}

#[derive(Debug, Clone, Deserialize, PartialEq)]
pub struct LabParam {
    pub name: String,
    #[serde(default)]
    pub label: String,
    #[serde(rename = "type")]
    pub kind: String,
    #[serde(default)]
    pub min: Option<f64>,
    #[serde(default)]
    pub max: Option<f64>,
    #[serde(default)]
    pub step: Option<f64>,
    #[serde(default)]
    pub options: Vec<String>,
    #[serde(default)]
    pub default: Option<serde_json::Value>,
}

/// One report in `GET /api/boards/{id}/research`.
#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct ResearchReportSummary {
    #[serde(default)]
    pub slug: String,
    #[serde(default)]
    pub title: String,
    #[serde(default)]
    pub updated_at: String,
    #[serde(default)]
    pub bytes: i64,
}

/// One report from `GET /api/boards/{id}/research/{slug}`.
#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct ResearchReport {
    #[serde(default)]
    pub slug: String,
    #[serde(default)]
    pub title: String,
    #[serde(default)]
    pub updated_at: String,
    #[serde(default)]
    pub markdown: String,
}

#[derive(Debug, Clone, Deserialize, PartialEq)]
pub struct Lab {
    pub name: String,
    #[serde(default)]
    pub title: String,
    #[serde(default)]
    pub params: Vec<LabParam>,
    #[serde(default)]
    pub command: String,
    #[serde(default)]
    pub resource: String,
    #[serde(default)]
    pub shots: Vec<String>,
}

#[derive(Debug, Clone, Deserialize, PartialEq, Eq)]
pub struct Job {
    pub id: i64,
    #[serde(default)]
    pub name: String,
    #[serde(default)]
    pub board_id: i64,
    #[serde(default)]
    pub ticket_id: Option<i64>,
    #[serde(default)]
    pub session_id: i64,
    #[serde(default)]
    pub resource: String,
    #[serde(default)]
    pub command: String,
    #[serde(default)]
    pub dir: String,
    #[serde(default)]
    pub artifacts: Vec<String>,
    #[serde(default)]
    pub outputs: Vec<String>,
    #[serde(default)]
    pub state: String,
    #[serde(default)]
    pub exit_code: Option<i32>,
    #[serde(default)]
    pub error: String,
    #[serde(default)]
    pub stalled: bool,
    #[serde(default)]
    pub position: Option<i64>,
    #[serde(default)]
    pub created_at: String,
    #[serde(default)]
    pub started_at: Option<String>,
    #[serde(default)]
    pub finished_at: Option<String>,
}

impl Job {
    pub fn is_active(&self) -> bool {
        matches!(self.state.as_str(), "queued" | "running")
    }
}

pub fn attachment_path(board_id: i64, slug: &str, index: usize) -> String {
    let encoded: String = url::form_urlencoded::byte_serialize(slug.as_bytes()).collect();
    format!("/api/boards/{board_id}/files/{encoded}/attachments/{index}")
}

pub fn job_output_path(job_id: i64, index: usize) -> String {
    format!("/api/jobs/{job_id}/outputs/{index}")
}

fn encode_staff_name(name: &str) -> String {
    url::form_urlencoded::byte_serialize(name.as_bytes()).collect()
}

pub fn staff_screen_path(board_id: i64, name: &str) -> String {
    format!(
        "/api/boards/{board_id}/staff/{}/screen",
        encode_staff_name(name)
    )
}

#[allow(dead_code)]
pub fn staff_log_path(board_id: i64, name: &str) -> String {
    format!(
        "/api/boards/{board_id}/staff/{}/log",
        encode_staff_name(name)
    )
}

pub fn staff_send_path(board_id: i64, name: &str) -> String {
    format!(
        "/api/boards/{board_id}/staff/{}/send",
        encode_staff_name(name)
    )
}

pub fn staff_ws_path(board_id: i64, name: &str) -> String {
    format!("/ws/boards/{board_id}/staff/{}", encode_staff_name(name))
}

#[derive(Debug, Clone)]
pub enum SseNotification {
    Connected,
    Event(BoardEventEnvelope),
    Disconnected,
}

#[derive(Clone)]
pub struct ApiClient {
    http: reqwest::Client,
    base_url: String,
}

impl ApiClient {
    pub fn new(base_url: String) -> Result<Self, String> {
        let http = reqwest::Client::builder()
            .timeout(Duration::from_secs(15))
            .build()
            .map_err(|e| format!("http client: {e}"))?;
        Ok(Self {
            http,
            base_url: base_url.trim_end_matches('/').to_string(),
        })
    }

    pub fn base_url(&self) -> &str {
        &self.base_url
    }

    fn url(&self, path: &str) -> String {
        format!("{}{}", self.base_url, path)
    }

    pub async fn health(&self) -> Result<(), String> {
        let resp = self
            .http
            .get(self.url("/api/health"))
            .send()
            .await
            .map_err(|e| format!("connection failed: {e}"))?;
        if resp.status().is_success() {
            Ok(())
        } else {
            Err(format!("health check returned HTTP {}", resp.status()))
        }
    }

    /// The server's build and API version (`GET /api/version`).
    pub async fn server_info(&self) -> Result<ServerInfo, String> {
        self.get_json("/api/version").await
    }

    pub async fn list_boards(&self) -> Result<Vec<Board>, String> {
        self.get_json("/api/boards").await
    }

    /// Creates a board: `POST /api/boards`.
    pub async fn create_board(
        &self,
        name: &str,
        repo_path: &str,
        project_dir: &str,
    ) -> Result<Board, String> {
        self.send_json(
            reqwest::Method::POST,
            "/api/boards",
            &serde_json::json!({
                "name": name,
                "repo_path": repo_path,
                "project_dir": project_dir,
            }),
        )
        .await
    }

    pub async fn board_state(&self, board_id: i64) -> Result<BoardState, String> {
        self.get_json(&format!("/api/boards/{board_id}/state"))
            .await
    }

    /// Creates a ticket in a column: `POST /api/boards/{id}/tickets`.
    pub async fn create_ticket(
        &self,
        board_id: i64,
        column_id: i64,
        title: &str,
    ) -> Result<Ticket, String> {
        self.send_json(
            reqwest::Method::POST,
            &format!("/api/boards/{board_id}/tickets"),
            &serde_json::json!({
                "column_id": column_id,
                "title": title,
            }),
        )
        .await
    }

    /// Archives a ticket: `POST /api/tickets/{id}/archive`.
    pub async fn archive_ticket(&self, ticket_id: i64) -> Result<(), String> {
        let path = format!("/api/tickets/{ticket_id}/archive");
        let resp = self
            .http
            .post(self.url(&path))
            .send()
            .await
            .map_err(|e| format!("POST {path}: {e}"))?;
        let status = resp.status();
        if status.is_success() {
            Ok(())
        } else {
            let body = resp.text().await.unwrap_or_default();
            Err(format!("HTTP {status}: {body}"))
        }
    }

    pub async fn director_status(&self, board_id: i64) -> Result<DirectorStatus, String> {
        self.get_json(&format!("/api/boards/{board_id}/director"))
            .await
    }

    pub async fn board_queue(&self, board_id: i64) -> Result<QueueSummary, String> {
        self.get_json(&format!("/api/boards/{board_id}/queue"))
            .await
    }

    pub async fn usage(&self) -> Result<UsageResponse, String> {
        self.get_json("/api/usage").await
    }

    /// Fetches `GET /api/insights?hours=N`, scoped to the given board IDs.
    /// An empty slice asks for the server-wide report.
    pub async fn insights(
        &self,
        board_ids: &[i64],
        hours: i64,
    ) -> Result<InsightsResponse, String> {
        let mut path = format!("/api/insights?hours={hours}");
        match board_ids {
            [] => {}
            [id] => path.push_str(&format!("&board_id={id}")),
            ids => {
                let list = ids.iter().map(i64::to_string).collect::<Vec<_>>().join(",");
                path.push_str(&format!("&board_ids={list}"));
            }
        }
        self.get_json(&path).await
    }

    pub async fn start_director(&self, board_id: i64) -> Result<DirectorStatus, String> {
        self.post_empty_json(&format!("/api/boards/{board_id}/director/start"))
            .await
    }

    pub async fn stop_director(&self, board_id: i64) -> Result<DirectorStatus, String> {
        self.post_empty_json(&format!("/api/boards/{board_id}/director/stop"))
            .await
    }

    /// Fetches `GET /api/pause`: the server-wide pause switch.
    pub async fn pause_state(&self) -> Result<PauseState, String> {
        self.get_json("/api/pause").await
    }

    /// Sets `PUT /api/pause`: pauses or resumes everything.
    pub async fn set_paused(&self, paused: bool) -> Result<PauseState, String> {
        self.send_json(
            reqwest::Method::PUT,
            "/api/pause",
            &serde_json::json!({ "paused": paused }),
        )
        .await
    }

    pub async fn set_director_agent(
        &self,
        board_id: i64,
        agent: &str,
    ) -> Result<DirectorStatus, String> {
        self.send_json(
            reqwest::Method::POST,
            &format!("/api/boards/{board_id}/director/agent"),
            &serde_json::json!({ "agent": agent }),
        )
        .await
    }

    pub async fn patch_director_settings(
        &self,
        board_id: i64,
        patch: &DirectorSettingsPatch,
    ) -> Result<DirectorStatus, String> {
        self.send_json(
            reqwest::Method::PATCH,
            &format!("/api/boards/{board_id}/director/limits"),
            patch,
        )
        .await
    }

    pub async fn director_brief(&self, board_id: i64) -> Result<DirectorBrief, String> {
        self.get_json(&format!("/api/boards/{board_id}/director/brief"))
            .await
    }

    pub async fn put_director_brief(
        &self,
        board_id: i64,
        text: &str,
    ) -> Result<DirectorBrief, String> {
        self.send_json(
            reqwest::Method::PUT,
            &format!("/api/boards/{board_id}/director/brief"),
            &serde_json::json!({ "text": text }),
        )
        .await
    }

    /// Types a message into a running staff agent:
    /// `POST /api/boards/{id}/staff/{name}/send`.
    pub async fn send_staff(&self, board_id: i64, name: &str, text: &str) -> Result<(), String> {
        #[derive(Serialize)]
        struct Body<'a> {
            text: &'a str,
        }
        let path = staff_send_path(board_id, name);
        let resp = self
            .http
            .post(self.url(&path))
            .json(&Body { text })
            .send()
            .await
            .map_err(|e| format!("POST {path}: {e}"))?;
        if resp.status().is_success() {
            Ok(())
        } else {
            let status = resp.status();
            let body = resp.text().await.unwrap_or_default();
            Err(format!("HTTP {status}: {body}"))
        }
    }

    /// Reads a staff agent's rendered screen, distinguishing a running agent
    /// from the server's `409` not-running and `404` unknown-staff answers.
    pub async fn staff_screen(
        &self,
        board_id: i64,
        name: &str,
        lines: usize,
    ) -> Result<StaffScreen, String> {
        let path = format!("{}?lines={lines}", staff_screen_path(board_id, name));
        let resp = self
            .http
            .get(self.url(&path))
            .send()
            .await
            .map_err(|e| format!("GET {path}: {e}"))?;
        if resp.status() == reqwest::StatusCode::CONFLICT {
            return Ok(StaffScreen::NotRunning);
        }
        if resp.status() == reqwest::StatusCode::NOT_FOUND {
            return Ok(StaffScreen::NotFound);
        }
        let status = resp.status();
        let text = resp
            .text()
            .await
            .map_err(|e| format!("read screen {path}: {e}"))?;
        if !status.is_success() {
            return Err(format!("HTTP {status}: {text}"));
        }
        Ok(StaffScreen::Running(text))
    }

    /// Reads a staff agent's recent conversation turns:
    /// `GET /api/boards/{id}/staff/{name}/log?n=<count>`.
    #[allow(dead_code)]
    pub async fn staff_log(
        &self,
        board_id: i64,
        name: &str,
        n: usize,
    ) -> Result<Vec<Turn>, String> {
        self.get_json(&format!("{}?n={n}", staff_log_path(board_id, name)))
            .await
    }

    pub async fn inbox(&self, board_id: i64) -> Result<Vec<InboxItem>, String> {
        let resp = self
            .http
            .get(self.url(&format!("/api/boards/{board_id}/inbox")))
            .send()
            .await
            .map_err(|e| format!("inbox request: {e}"))?;
        if resp.status() == reqwest::StatusCode::NOT_FOUND {
            return Ok(Vec::new());
        }
        Self::parse_json(resp).await
    }

    pub async fn answer_question(
        &self,
        board_id: i64,
        slug: &str,
        text: &str,
    ) -> Result<(), String> {
        #[derive(Serialize)]
        struct Body<'a> {
            text: &'a str,
        }
        let resp = self
            .http
            .post(self.url(&format!("/api/boards/{board_id}/files/{slug}/answer")))
            .json(&Body { text })
            .send()
            .await
            .map_err(|e| format!("answer question: {e}"))?;
        if resp.status().is_success() {
            Ok(())
        } else {
            let status = resp.status();
            let body = resp.text().await.unwrap_or_default();
            Err(format!("HTTP {status}: {body}"))
        }
    }

    pub async fn get_file_ticket(
        &self,
        board_id: i64,
        slug: &str,
    ) -> Result<Option<FileTicket>, String> {
        if slug.is_empty() {
            return Ok(None);
        }
        let resp = self
            .http
            .get(self.url(&format!("/api/boards/{board_id}/files/{slug}")))
            .send()
            .await
            .map_err(|e| format!("get file ticket: {e}"))?;
        if resp.status() == reqwest::StatusCode::NOT_FOUND {
            return Ok(None);
        }
        Self::parse_json(resp).await.map(Some)
    }

    /// Replaces a file ticket's labels:
    /// `POST /api/boards/{id}/files/{slug}/labels`.
    pub async fn set_file_labels(
        &self,
        board_id: i64,
        slug: &str,
        labels: &[String],
    ) -> Result<FileTicket, String> {
        #[derive(Serialize)]
        struct Body<'a> {
            labels: &'a [String],
        }
        let resp = self
            .http
            .post(self.url(&format!("/api/boards/{board_id}/files/{slug}/labels")))
            .json(&Body { labels })
            .send()
            .await
            .map_err(|e| format!("set labels: {e}"))?;
        Self::parse_json(resp).await
    }

    /// Fetches attachment `n`'s image bytes:
    /// `GET /api/boards/{id}/files/{slug}/attachments/{n}`.
    pub async fn attachment_bytes(
        &self,
        board_id: i64,
        slug: &str,
        n: usize,
    ) -> Result<Vec<u8>, String> {
        let path = format!("/api/boards/{board_id}/files/{slug}/attachments/{n}");
        let resp = self
            .http
            .get(self.url(&path))
            .send()
            .await
            .map_err(|e| format!("GET {path}: {e}"))?;
        let status = resp.status();
        if !status.is_success() {
            return Err(format!("HTTP {status}"));
        }
        resp.bytes()
            .await
            .map(|b| b.to_vec())
            .map_err(|e| format!("read attachment: {e}"))
    }

    /// Creates (or returns) the ticket's session. Only the ticket pane's
    /// explicit Start Session button calls this; opening a ticket never does.
    pub async fn ensure_session(&self, ticket_id: i64) -> Result<Session, String> {
        self.post_empty_json(&format!("/api/tickets/{ticket_id}/session"))
            .await
    }

    pub async fn start_session(&self, session_id: i64) -> Result<Session, String> {
        self.post_empty_json(&format!("/api/sessions/{session_id}/start"))
            .await
    }

    pub async fn board_progress(&self, board_id: i64) -> Result<Vec<ProgressStill>, String> {
        let resp = self
            .http
            .get(self.url(&format!("/api/boards/{board_id}/progress")))
            .send()
            .await
            .map_err(|e| format!("board progress: {e}"))?;
        if resp.status() == reqwest::StatusCode::NOT_FOUND {
            return Ok(Vec::new());
        }
        Self::parse_json(resp).await
    }

    pub async fn list_labs(&self, board_id: i64) -> Result<Vec<Lab>, String> {
        let resp = self
            .http
            .get(self.url(&format!("/api/boards/{board_id}/labs")))
            .send()
            .await
            .map_err(|e| format!("list labs: {e}"))?;
        if resp.status() == reqwest::StatusCode::NOT_FOUND {
            return Ok(Vec::new());
        }
        Self::parse_json(resp).await
    }

    pub async fn list_research(&self, board_id: i64) -> Result<Vec<ResearchReportSummary>, String> {
        let resp = self
            .http
            .get(self.url(&format!("/api/boards/{board_id}/research")))
            .send()
            .await
            .map_err(|e| format!("list research: {e}"))?;
        if resp.status() == reqwest::StatusCode::NOT_FOUND {
            return Ok(Vec::new());
        }
        Self::parse_json(resp).await
    }

    pub async fn research_report(
        &self,
        board_id: i64,
        slug: &str,
    ) -> Result<ResearchReport, String> {
        let encoded: String = url::form_urlencoded::byte_serialize(slug.as_bytes()).collect();
        self.get_json(&format!("/api/boards/{board_id}/research/{encoded}"))
            .await
    }

    pub async fn list_board_jobs(&self, board_id: i64) -> Result<Vec<Job>, String> {
        let resp = self
            .http
            .get(self.url(&format!("/api/jobs?board_id={board_id}&limit=50")))
            .send()
            .await
            .map_err(|e| format!("list jobs: {e}"))?;
        if resp.status() == reqwest::StatusCode::NOT_FOUND {
            return Ok(Vec::new());
        }
        Self::parse_json(resp).await
    }

    pub async fn list_ticket_jobs(&self, ticket_id: i64) -> Result<Vec<Job>, String> {
        let resp = self
            .http
            .get(self.url(&format!("/api/jobs?ticket_id={ticket_id}&limit=50")))
            .send()
            .await
            .map_err(|e| format!("list ticket jobs: {e}"))?;
        if resp.status() == reqwest::StatusCode::NOT_FOUND {
            return Ok(Vec::new());
        }
        Self::parse_json(resp).await
    }

    pub async fn session_diff(&self, session_id: i64) -> Result<SessionDiff, String> {
        let resp = self
            .http
            .get(self.url(&format!("/api/sessions/{session_id}/diff")))
            .send()
            .await
            .map_err(|e| format!("session diff: {e}"))?;
        if resp.status() == reqwest::StatusCode::NOT_FOUND {
            return Ok(SessionDiff::default());
        }
        Self::parse_json(resp).await
    }

    pub async fn list_task_runs(&self, session_id: i64) -> Result<Vec<TaskRun>, String> {
        let resp = self
            .http
            .get(self.url(&format!("/api/sessions/{session_id}/task-runs")))
            .send()
            .await
            .map_err(|e| format!("list task runs: {e}"))?;
        if resp.status() == reqwest::StatusCode::NOT_FOUND {
            return Ok(Vec::new());
        }
        Self::parse_json(resp).await
    }

    pub async fn pr_detail(&self, session_id: i64) -> Result<Option<PRDetail>, String> {
        let resp = self
            .http
            .get(self.url(&format!("/api/sessions/{session_id}/pr-detail")))
            .send()
            .await
            .map_err(|e| format!("pr detail: {e}"))?;
        if matches!(
            resp.status(),
            reqwest::StatusCode::NOT_FOUND
                | reqwest::StatusCode::BAD_REQUEST
                | reqwest::StatusCode::BAD_GATEWAY
        ) {
            return Ok(None);
        }
        Self::parse_json(resp).await.map(Some)
    }

    pub async fn run_lab(
        &self,
        board_id: i64,
        lab_name: &str,
        values: &serde_json::Map<String, serde_json::Value>,
        session_id: Option<i64>,
    ) -> Result<Job, String> {
        #[derive(Serialize)]
        struct Body<'a> {
            values: &'a serde_json::Map<String, serde_json::Value>,
            #[serde(skip_serializing_if = "Option::is_none")]
            session_id: Option<i64>,
        }
        let encoded_name: String =
            url::form_urlencoded::byte_serialize(lab_name.as_bytes()).collect();
        let resp = self
            .http
            .post(self.url(&format!("/api/boards/{board_id}/labs/{encoded_name}/run")))
            .json(&Body { values, session_id })
            .send()
            .await
            .map_err(|e| format!("run lab: {e}"))?;
        Self::parse_json(resp).await
    }

    pub async fn fetch_bytes(&self, path: &str) -> Result<Vec<u8>, String> {
        let resp = self
            .http
            .get(self.url(path))
            .send()
            .await
            .map_err(|e| format!("GET {path}: {e}"))?;
        let status = resp.status();
        if !status.is_success() {
            let text = resp.text().await.unwrap_or_default();
            return Err(format!("HTTP {status}: {text}"));
        }
        resp.bytes()
            .await
            .map(|b| b.to_vec())
            .map_err(|e| format!("read bytes {path}: {e}"))
    }

    async fn get_json<T: for<'de> Deserialize<'de>>(&self, path: &str) -> Result<T, String> {
        let resp = self
            .http
            .get(self.url(path))
            .send()
            .await
            .map_err(|e| format!("GET {path}: {e}"))?;
        Self::parse_json(resp).await
    }

    async fn post_empty_json<T: for<'de> Deserialize<'de>>(&self, path: &str) -> Result<T, String> {
        let resp = self
            .http
            .post(self.url(path))
            .send()
            .await
            .map_err(|e| format!("POST {path}: {e}"))?;
        Self::parse_json(resp).await
    }

    async fn send_json<T: for<'de> Deserialize<'de>, B: Serialize + ?Sized>(
        &self,
        method: reqwest::Method,
        path: &str,
        body: &B,
    ) -> Result<T, String> {
        let resp = self
            .http
            .request(method.clone(), self.url(path))
            .json(body)
            .send()
            .await
            .map_err(|e| format!("{method} {path}: {e}"))?;
        Self::parse_json(resp).await
    }

    async fn parse_json<T: for<'de> Deserialize<'de>>(
        resp: reqwest::Response,
    ) -> Result<T, String> {
        let status = resp.status();
        let text = resp.text().await.map_err(|e| format!("read body: {e}"))?;
        if !status.is_success() {
            return Err(format!("HTTP {status}: {text}"));
        }
        serde_json::from_str(&text).map_err(|e| format!("decode json: {e}"))
    }
}

/// Runs a reconnecting SSE loop for `GET /api/events?boards=...`.
pub async fn run_sse_stream(
    base_url: String,
    board_ids: Vec<i64>,
    tx: mpsc::UnboundedSender<SseNotification>,
) {
    if board_ids.is_empty() {
        return;
    }
    let client = match reqwest::Client::builder().build() {
        Ok(c) => c,
        Err(_) => {
            let _ = tx.send(SseNotification::Disconnected);
            return;
        }
    };
    let boards_param = board_ids
        .iter()
        .map(ToString::to_string)
        .collect::<Vec<_>>()
        .join(",");
    let url = format!(
        "{}/api/events?boards={}",
        base_url.trim_end_matches('/'),
        boards_param
    );

    loop {
        match client
            .get(&url)
            .header("Accept", "text/event-stream")
            .send()
            .await
        {
            Ok(resp) if resp.status().is_success() => {
                if tx.send(SseNotification::Connected).is_err() {
                    return;
                }
                let mut stream = resp.bytes_stream();
                let mut parser = SseParser::default();
                while let Some(chunk_res) = stream.next().await {
                    match chunk_res {
                        Ok(bytes) => {
                            let text = String::from_utf8_lossy(&bytes);
                            for msg in parser.push_chunk(&text) {
                                if msg.event == "ready" {
                                    continue;
                                }
                                if let Ok(env) =
                                    serde_json::from_str::<BoardEventEnvelope>(&msg.data)
                                {
                                    if tx.send(SseNotification::Event(env)).is_err() {
                                        return;
                                    }
                                }
                            }
                        }
                        Err(_) => {
                            let _ = tx.send(SseNotification::Disconnected);
                            break;
                        }
                    }
                }
            }
            Ok(_) | Err(_) => {
                let _ = tx.send(SseNotification::Disconnected);
            }
        }

        if tx.is_closed() {
            return;
        }
        tokio::time::sleep(Duration::from_secs(2)).await;
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn api_version_mismatch_compares_both_ways() {
        assert_eq!(ApiVersionMismatch::check(API_VERSION, API_VERSION), None);
        assert_eq!(
            ApiVersionMismatch::check(1, 2),
            Some(ApiVersionMismatch::ServerOlder {
                server: 1,
                client: 2
            })
        );
        assert_eq!(
            ApiVersionMismatch::check(3, 2),
            Some(ApiVersionMismatch::ServerNewer {
                server: 3,
                client: 2
            })
        );
    }

    #[test]
    fn api_version_message_says_what_to_do() {
        let info = ServerInfo {
            version: "v1.2.3".into(),
            commit: "abc".into(),
            api_version: 1,
        };
        let older = ApiVersionMismatch::check(1, 2).unwrap().message(&info);
        assert!(
            older.starts_with("Server is older than this app"),
            "{older}"
        );
        assert!(older.contains("deploy master"), "{older}");
        assert!(older.contains("v1.2.3"), "{older}");
        let newer = ApiVersionMismatch::check(3, 2)
            .unwrap()
            .message(&ServerInfo::default());
        assert!(newer.contains("rebuild the app"), "{newer}");
        assert!(!newer.contains("build ,"), "{newer}");
    }

    /// Serves one HTTP response on a loopback port and returns its base URL.
    fn serve_once(body: &'static str) -> String {
        use std::io::{Read, Write};
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let addr = listener.local_addr().unwrap();
        std::thread::spawn(move || {
            let (mut conn, _) = listener.accept().unwrap();
            let mut buf = [0u8; 4096];
            let _ = conn.read(&mut buf);
            let resp = format!(
                "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                body.len()
            );
            let _ = conn.write_all(resp.as_bytes());
        });
        format!("http://{addr}")
    }

    #[tokio::test]
    async fn an_older_server_without_api_version_is_reported_older() {
        // What /api/version returned before servers reported an API version.
        let base = serve_once(r#"{"version":"v0.9.0","commit":"deadbeefcafe"}"#);
        let info = ApiClient::new(base).unwrap().server_info().await.unwrap();
        assert_eq!(info.api_version, 0);
        let banner = api_version_banner(Some(&info)).unwrap();
        assert!(
            banner.starts_with("Server is older than this app"),
            "{banner}"
        );
        assert!(banner.contains("deploy master"), "{banner}");
        assert!(banner.contains("v0.9.0"), "{banner}");
    }

    #[tokio::test]
    async fn a_matching_server_is_no_mismatch() {
        let body: &'static str = Box::leak(
            format!(r#"{{"version":"dev","commit":"x","api_version":{API_VERSION}}}"#)
                .into_boxed_str(),
        );
        let info = ApiClient::new(serve_once(body))
            .unwrap()
            .server_info()
            .await
            .unwrap();
        assert_eq!(api_version_banner(Some(&info)), None);
        assert_eq!(api_version_banner(None), None);
    }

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
        assert_eq!(running.chip_label(), "● RUNNING 2/2 · READY 7");
        assert_eq!(running.compact_chip_label(), "● 2/2 · R7");
        assert_eq!(running.chip_css_class(), "queue-running");

        let running_waiting = QueueSummary {
            waiting_workers: 1,
            running_workers: 1,
            ..running.clone()
        };
        assert_eq!(
            running_waiting.chip_label(),
            "● RUNNING 1/2 · 1 WAITING · READY 7"
        );
        assert_eq!(running_waiting.compact_chip_label(), "● 1/2 · R7");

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
            "● STALLED · director not running · READY 9"
        );
        assert_eq!(stalled.compact_chip_label(), "● STALLED · R9");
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
        assert_eq!(idle.chip_label(), "○ IDLE · READY 0");
        assert_eq!(idle.compact_chip_label(), "○ IDLE · R0");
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
        assert_eq!(summary.ready_count, 1);
        assert_eq!(summary.doing_count, 2);
        assert_eq!(summary.workers.len(), 2);
        assert_eq!(summary.workers[0].board_id, 10);
        assert_eq!(summary.chip_label(), "● RUNNING 2/2 · READY 1");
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
        assert_eq!(agg.ready_count, 3);
        assert!(agg.director_running);
        assert!(agg.director_waiting);
        assert_eq!(agg.workers.len(), 2);
        assert_eq!(agg.workers[0].board_id, 30);
        assert_eq!(agg.chip_label(), "● RUNNING 2/2 · READY 3");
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
    fn usage_response_formats_chips_tooltips_and_groups() {
        let usage: UsageResponse = serde_json::from_str(
            r#"{
                "generated_at": "2026-12-16T18:00:00Z",
                "harnesses": [
                    {"id": "claude", "label": "Claude Code", "used": 0, "limit": 0,
                     "plan": {"source": "claude-cache", "weekly_percent": 92.5,
                              "weekly_resets_at": "2026-12-18T18:00:00Z",
                              "session_percent": 99, "last_seen_at": "2026-12-16T18:00:00Z"}},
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
        assert_eq!(usage.harnesses[0].chip_text(), "Claude 0/0 · 99% ses");
        assert_eq!(usage.harnesses[1].chip_text(), "agy 2/2 · 79.1% ses");
        assert_eq!(usage.harnesses[2].chip_text(), "OpenCode 1/4 · $0.42 7d");
        assert!(usage.harnesses[0].warning());
        assert!(!usage.harnesses[1].warning());
        let claude = usage.harnesses[0].tooltip();
        assert!(claude.contains("Weekly limit: 92.5%"));
        assert!(claude.contains("2026-12-18 18:00 UTC"));
        assert!(claude.contains("Last seen at 2026-12-16 18:00 UTC (claude-cache)"));
        assert!(usage.harnesses[2]
            .tooltip()
            .contains("Last 7 days: $0.42 · 1.1k tokens"));
        let agy = usage.harnesses[1].tooltip();
        assert!(agy.contains("Session limit: 79.1%"));
        assert!(agy.contains("Last 7 days: 182.0k tokens (50000 in, 9000 out)"));
        assert!(agy.contains("Last seen at 2026-12-16 16:30 UTC (agy-db)"));
        let groups = usage.worker_groups();
        assert_eq!(groups.len(), 2);
        assert_eq!(groups[0].harness, "claude");
        assert_eq!(groups[0].workers.len(), 1);
        assert_eq!(worker_duration_seconds(&usage.workers[0]), 125);
        assert_eq!(worker_duration_seconds(&usage.workers[1]), 185);
        assert_eq!(activity_label("waiting-for-input"), "waiting");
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
                "plan":{"weekly_percent":92.5,"session_percent":99}}"#,
        )
        .expect("parse claude usage");
        assert_eq!(claude.plan_percent(), Some(99.0));
        assert!((claude.usage_fraction() - 0.99).abs() < 1e-9);
        assert!(!claude.ring_dimmed());

        let weekly_only: HarnessUsage = serde_json::from_str(
            r#"{"id":"claude","used":0,"limit":0,
                "plan":{"weekly_percent":42}}"#,
        )
        .expect("parse weekly usage");
        assert!((weekly_only.usage_fraction() - 0.42).abs() < 1e-9);
        assert_eq!(weekly_only.chip_text(), "Claude 0/0 · 42% wk");
        assert_eq!(claude.chip_text(), "Claude 1/2 · 99% ses");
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
        let rings = harness_rings(Some(&usage));
        assert_eq!(
            rings.iter().map(|r| r.id).collect::<Vec<_>>(),
            vec!["claude", "agy", "opencode", "codex"]
        );
        assert!((rings[0].fraction - 0.99).abs() < 1e-9);
        assert!((rings[1].fraction - 1.0).abs() < 1e-9);
        assert!((rings[2].fraction - 0.25).abs() < 1e-9);
        assert!(rings[0].tooltip.contains("Weekly limit: 92.5%"));
        assert!(rings[0].tooltip.contains("Session limit: 99%"));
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
        assert!(monthly_fullest.tooltip().contains("Session limit: 20%"));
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
        let rings = harness_rings(Some(&usage));
        assert_eq!(rings[0].window, Some(Window::Monthly));
        assert_eq!(rings[1].window, None);
        assert_eq!(rings[2].window, Some(Window::Monthly));
        assert_eq!(rings[3].window, Some(Window::Weekly));
        assert_eq!(rings[0].window.unwrap().label(), "mo");
        assert_eq!(rings[3].window.unwrap().label(), "wk");
    }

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
        assert_eq!(q.chip_label(), "● REVIEWING 1/2 · READY 0");
        assert_eq!(q.compact_chip_label(), "● REVIEWING 1/2 · R0");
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
        assert_eq!(mixed.chip_label(), "● RUNNING 1/2 · 1 REVIEWING · READY 3");

        assert_eq!(activity_label("reviewing"), "reviewing");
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
        assert_eq!(fallback.chip_label(), "● REVIEWING 1/2 · READY 0");
    }
}
