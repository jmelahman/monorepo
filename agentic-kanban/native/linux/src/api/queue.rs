use super::{BoardState, DirectorStatus};
use crate::ticket_view::parse_rfc3339_unix;
use serde::Deserialize;
use std::time::{SystemTime, UNIX_EPOCH};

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
    /// The ticket's column, so a worker is worded the way its ticket is.
    #[serde(default)]
    pub column: String,
    #[serde(default)]
    pub idle_seconds: i64,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct HarnessSlot {
    #[serde(default)]
    pub usage_status: String,
    #[serde(default)]
    pub limited_until: Option<String>,
    /// The limit on this harness's workers across all boards, when one is set.
    #[serde(default)]
    pub global_limit: Option<i64>,
}

pub(crate) fn now_unix() -> i64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map_or(0, |d| d.as_secs() as i64)
}

/// Formats a positive remaining duration as e.g. `29h 3m` or `4d 2h`.
/// Use hours for the last two days, so e.g. 29h 3m stays precise.
pub(crate) fn format_countdown(seconds: i64) -> String {
    let minutes = seconds.max(0) / 60;
    let hours = minutes / 60;
    match (hours, minutes % 60) {
        (h, _) if h >= 48 && h % 24 > 0 => format!("{}d {}h", h / 24, h % 24),
        (h, _) if h >= 48 => format!("{}d", h / 24),
        (0, 0) => "<1m".to_string(),
        (0, m) => format!("{m}m"),
        (h, 0) => format!("{h}h"),
        (h, m) => format!("{h}h {m}m"),
    }
}

impl HarnessSlot {
    fn tooltip_status(&self, now: i64) -> String {
        // Older servers may only supply the timestamp in usage_status.
        let legacy = self
            .usage_status
            .strip_prefix("limited until ")
            .and_then(|status| status.rsplit_once(" ("))
            .and_then(|(reset, window)| Some((reset, window.strip_suffix(')')?)));
        let reset = self
            .limited_until
            .as_deref()
            .or(legacy.map(|(reset, _)| reset));
        let Some(reset) = reset else {
            return self.usage_status.clone();
        };
        let window = legacy.map_or_else(String::new, |(_, window)| format!(" ({window})"));
        let Some(reset) = parse_rfc3339_unix(reset) else {
            return format!("limited{window}");
        };
        if reset <= now {
            return String::new();
        }
        let duration = format_countdown(reset - now);
        format!("limited · resets in {duration}{window}")
    }
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct QueueSummary {
    #[serde(default)]
    pub harness_slots: std::collections::BTreeMap<String, HarnessSlot>,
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
    /// The limit on workers across all boards, when one is set.
    #[serde(default)]
    pub global_limit: Option<i64>,
    /// The board's queue: the top of Backlog that isn't waiting on a
    /// question, or Ready on a board that still has one. `None` from a server
    /// that predates it; read it through `queued()`.
    #[serde(default)]
    pub queued_count: Option<i64>,
    #[serde(default)]
    pub queue_column: String,
    /// The queued count under its old name, still sent for older clients.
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
    /// How many tickets wait in the board's queue.
    pub fn queued(&self) -> i64 {
        self.queued_count.unwrap_or(self.ready_count)
    }

    /// Whether the user limits workers, or any harness, across all boards.
    fn globally_limited(&self) -> bool {
        self.global_limit.is_some()
            || self
                .harness_slots
                .values()
                .any(|s| s.global_limit.is_some())
    }

    pub fn chip_label(&self) -> String {
        let slots = self.slots.max(0);
        match self.state.as_str() {
            "running" => {
                let reviewing = self.reviewing_workers.max(0);
                if self.running_workers == 0 && reviewing > 0 {
                    return format!(
                        "● REVIEWING {}/{} · QUEUED {}",
                        reviewing,
                        slots,
                        self.queued()
                    );
                }
                let review_part = if reviewing > 0 {
                    format!(" · {reviewing} REVIEWING")
                } else {
                    String::new()
                };
                if self.waiting_workers > 0 {
                    format!(
                        "● RUNNING {}/{}{} · {} WAITING · QUEUED {}",
                        self.running_workers,
                        slots,
                        review_part,
                        self.waiting_workers,
                        self.queued()
                    )
                } else {
                    format!(
                        "● RUNNING {}/{}{} · QUEUED {}",
                        self.running_workers,
                        slots,
                        review_part,
                        self.queued()
                    )
                }
            }
            "stalled" => {
                if !self.reason.is_empty() {
                    format!("● STALLED · {} · QUEUED {}", self.reason, self.queued())
                } else {
                    format!(
                        "● STALLED {}/{} · QUEUED {}",
                        self.running_workers,
                        slots,
                        self.queued()
                    )
                }
            }
            _ => format!("○ IDLE · QUEUED {}", self.queued()),
        }
    }

    pub fn compact_chip_label(&self) -> String {
        let slots = self.slots.max(0);
        match self.state.as_str() {
            "running" => {
                let reviewing = self.reviewing_workers.max(0);
                if self.running_workers == 0 && reviewing > 0 {
                    format!("● REVIEWING {}/{} · Q{}", reviewing, slots, self.queued())
                } else {
                    format!("● {}/{} · Q{}", self.running_workers, slots, self.queued())
                }
            }
            "stalled" => format!("● STALLED · Q{}", self.queued()),
            _ => format!("○ IDLE · Q{}", self.queued()),
        }
    }

    pub fn chip_css_class(&self) -> &'static str {
        match self.state.as_str() {
            "running" => "queue-running",
            "stalled" => {
                if self.running_workers == 0 && self.queued() > 0 {
                    "queue-stalled-critical"
                } else {
                    "queue-stalled"
                }
            }
            _ => "queue-idle",
        }
    }

    pub fn chip_tooltip(&self) -> String {
        self.chip_tooltip_at(now_unix())
    }

    pub(super) fn chip_tooltip_at(&self, now: i64) -> String {
        let mut lines = Vec::new();
        let state = if self.state.is_empty() {
            "idle"
        } else {
            self.state.as_str()
        };
        lines.push(format!(
            "Queue: {} ({}/{} running, {} reviewing, {} waiting, {} queued)",
            state,
            self.running_workers,
            self.slots.max(0),
            self.reviewing_workers,
            self.waiting_workers,
            self.queued()
        ));
        if !self.reason.is_empty() {
            lines.push(format!("Reason: {}", self.reason));
        }
        for (id, slot) in &self.harness_slots {
            let status = slot.tooltip_status(now);
            if !status.is_empty() {
                lines.push(format!("{id}: {status}"));
            }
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
        let mut queued = 0i64;
        let mut doing_count = 0i64;
        let mut workers = Vec::new();
        let mut stalled_session: Option<QueueWorker> = None;
        let mut stalled_reason = String::new();

        for s in summaries {
            running_workers += s.running_workers;
            waiting_workers += s.waiting_workers;
            reviewing_workers += s.reviewing_workers;
            active_workers += s.active_workers;
            queued += s.queued();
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
        // A limit across all boards can forbid slots the board's own cap still
        // has. The server leaves those out of each board's slots.
        let slots = if summaries.iter().any(QueueSummary::globally_limited) {
            let free = summaries.iter().map(|s| s.slots - s.active_workers).max();
            slots.min(active_workers + free.unwrap_or(0).max(0))
        } else {
            slots
        };
        let director_running = director_status
            .map(|d| d.running)
            .unwrap_or_else(|| summaries.iter().any(|s| s.director_running));
        let paused = summaries.iter().any(|s| s.paused);
        let director_waiting = summaries.iter().any(|s| s.director_waiting);

        // The server's rule (internal/api/queue.go), over all the boards: a
        // queue is stalled only when a slot is free and nothing is running.
        let stalled =
            queued > 0 && active_workers < slots && running_workers == 0 && reviewing_workers == 0;
        if !stalled {
            stalled_session = None;
        }
        let (state, reason) = if stalled && stalled_session.is_some() {
            ("stalled".to_string(), stalled_reason)
        } else if stalled {
            let reason = if paused {
                "paused".to_string()
            } else if !director_running {
                "director not running".to_string()
            } else if !director_waiting {
                "director not waiting on events".to_string()
            } else if active_workers == 0 {
                format!("{queued} queued, 0/{slots} slots used")
            } else {
                format!(
                    "{queued} queued, {}/{slots} slots free",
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
            harness_slots: summaries
                .iter()
                .flat_map(|s| s.harness_slots.clone())
                .collect(),
            board_id,
            state,
            reason,
            running_workers,
            waiting_workers,
            reviewing_workers,
            active_workers,
            slots,
            global_limit: summaries.iter().find_map(|s| s.global_limit),
            queued_count: Some(queued),
            queue_column: String::new(),
            ready_count: queued,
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
        let mut queued = 0i64;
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
                    queued += 1;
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
                        column: ticket
                            .and_then(|t| bs.columns.iter().find(|c| c.id == t.column_id))
                            .map(|c| c.name.clone())
                            .unwrap_or_default(),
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

        let (state, reason) = if queued > 0
            && active_workers < slots
            && running_workers == 0
            && reviewing_workers == 0
            && director_status.is_some()
            && !director_running
        {
            ("stalled".to_string(), "director not running".to_string())
        } else if active_workers > 0 {
            ("running".to_string(), String::new())
        } else {
            ("idle".to_string(), String::new())
        };

        QueueSummary {
            harness_slots: Default::default(),
            board_id,
            state,
            reason,
            running_workers,
            waiting_workers,
            reviewing_workers,
            active_workers,
            slots,
            global_limit: None,
            queued_count: Some(queued),
            queue_column: String::new(),
            ready_count: queued,
            doing_count,
            director_running,
            paused: false,
            director_waiting: false,
            stalled_session: None,
            workers,
        }
    }
}
