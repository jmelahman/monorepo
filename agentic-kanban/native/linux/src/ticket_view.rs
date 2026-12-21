//! Pure helpers for the ticket pane: what its header, Agent line and Info
//! tab say, kept apart from GTK so they can be unit tested.

use crate::api::{
    FileAttachment, FileNote, Job, PRDetail, Session, TaskRun, TicketProgress, TicketWait,
    TicketWorkerProgress,
};

/// Session statuses whose sandbox is up, so its agent and shell sockets can
/// be attached to.
pub fn session_is_live(status: &str) -> bool {
    matches!(status, "working" | "idle" | "awaiting_perm")
}

/// Whether the Agent tab attaches to a session's agent: its sandbox is up
/// and its agent hasn't exited. `user_started` (the user just pressed Start
/// Session) lets the socket relaunch an exited agent.
pub fn agent_attachable(status: &str, activity: &str, user_started: bool) -> bool {
    session_is_live(status) && (user_started || activity != "exited")
}

/// The mono tag above the ticket title: `project · lane · column`, leaving
/// out any part that is empty.
pub fn header_tag(project: &str, lane: &str, column: &str) -> String {
    [project, lane, column]
        .iter()
        .map(|s| s.trim())
        .filter(|s| !s.is_empty())
        .collect::<Vec<_>>()
        .join(" · ")
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ProgressChip {
    pub text: String,
    pub tooltip: String,
    pub tone: AgentTone,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum AgentTone {
    Waiting,
    Attention,
    Review,
    Working,
    Error,
    Neutral,
}

impl AgentTone {
    /// CSS class of a progress chip in this tone.
    pub fn progress_class(self) -> &'static str {
        match self {
            Self::Waiting => "progress-waiting",
            Self::Attention => "progress-attention",
            Self::Review => "progress-review",
            Self::Working => "progress-working",
            Self::Error => "progress-error",
            Self::Neutral => "progress-neutral",
        }
    }

    /// CSS class of a sidebar status flag in this tone.
    pub fn flag_class(self) -> &'static str {
        match self {
            Self::Waiting => "ticket-flag-waiting",
            Self::Attention => "ticket-flag-attention",
            Self::Review => "ticket-flag-review",
            Self::Working => "ticket-flag-working",
            Self::Error => "ticket-flag-stalled",
            Self::Neutral => "ticket-flag-session",
        }
    }
}

pub const PROGRESS_CLASSES: [&str; 6] = [
    "progress-waiting",
    "progress-attention",
    "progress-review",
    "progress-working",
    "progress-error",
    "progress-neutral",
];

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct AgentState {
    pub label: &'static str,
    pub tone: AgentTone,
    /// A sentence saying why, for tooltips and the session panel.
    pub reason: String,
}

#[derive(Debug, Clone, Copy, Default)]
pub struct AgentStateSession<'a> {
    pub status: &'a str,
    pub activity: &'a str,
    pub exit_code: Option<i64>,
}

impl<'a> From<&'a Session> for AgentStateSession<'a> {
    fn from(s: &'a Session) -> Self {
        Self {
            status: &s.status,
            activity: &s.activity,
            exit_code: s.agent_exit_code,
        }
    }
}

/// The one place a ticket's agent state is worded and coloured. It is the same
/// mapping as `agentState` in web/src/components/studio/agentState.ts and must
/// use the same labels.
pub fn agent_state(
    column: &str,
    session: Option<AgentStateSession>,
    wait: Option<&TicketWait>,
    needs_answer: bool,
) -> Option<AgentState> {
    use AgentTone::*;
    fn state(label: &'static str, tone: AgentTone, reason: impl Into<String>) -> AgentState {
        AgentState {
            label,
            tone,
            reason: reason.into(),
        }
    }
    if needs_answer {
        return Some(state("waiting on you", Waiting, "Needs your answer."));
    }

    let col = column.trim().to_ascii_lowercase();
    let s = session.unwrap_or_default();
    let status = s.status.trim();
    let activity = s.activity.trim();
    let wait_kind = wait.map(|w| w.kind.trim()).unwrap_or("");

    let reviewing = || state("reviewing", Working, "Auto-review is running.");
    let working = || state("working", Working, "Its agent is working.");
    let permission = || {
        state(
            "waiting for permission",
            Attention,
            "Its agent is waiting for permission.",
        )
    };

    if status == "reviewing" || activity == "reviewing" {
        return Some(reviewing());
    }
    match wait_kind {
        "auto-review" => return Some(reviewing()),
        "worker-fixing" => {
            return Some(state(
                "fixing review findings",
                Working,
                "Its agent is fixing review findings.",
            ))
        }
        "limited" => {
            return Some(state("limited", Attention, "Its agent hit a usage limit."));
        }
        "landing-blocked" => {
            let reason = wait
                .map(|w| w.reason.as_str())
                .filter(|r| !r.is_empty())
                .unwrap_or("unknown");
            return Some(state(
                "landing blocked",
                Attention,
                format!("Landing is blocked: {reason}"),
            ));
        }
        _ => {}
    }
    if let Some(code) = s.exit_code.filter(|&c| c != 0) {
        let how = if code < 0 {
            "was killed by a signal".to_string()
        } else {
            format!("exited with code {code}")
        };
        return Some(state("crashed", Error, format!("Its agent {how}.")));
    }
    if status == "error" {
        return Some(state("error", Error, "Its session failed."));
    }
    match activity {
        "working" => return Some(working()),
        "prompt-blocked" => return Some(permission()),
        "" => match status {
            "working" => return Some(working()),
            "starting" => return Some(state("starting", Working, "Its agent is starting.")),
            "awaiting_perm" => return Some(permission()),
            _ => {}
        },
        _ => {}
    }

    // Nothing is running: what that means depends on where the ticket is.
    let exited = activity == "exited" && status != "stopped";
    match col.as_str() {
        "review" | "in review" => {
            return Some(state(
                "ready for review",
                Review,
                if exited {
                    "Its agent exited normally; the ticket is ready for review."
                } else {
                    "The ticket is ready for review."
                },
            ))
        }
        "done" => return session.map(|_| state("done", Neutral, "The ticket is done.")),
        _ => {}
    }
    if exited {
        return Some(state("exited", Error, "Its agent exited."));
    }
    if col == "blocked" {
        return Some(state("blocked", Error, "The ticket is blocked."));
    }

    let waiting = || {
        state(
            "waiting for input",
            Attention,
            "Its agent is waiting for input.",
        )
    };
    let idle = || state("idle", Neutral, "Its agent is idle.");
    if activity == "waiting-for-input" {
        return Some(waiting());
    }
    if status == "idle" {
        return Some(idle());
    }
    match wait_kind {
        "worker-running" => Some(working()),
        "worker-idle" => Some(idle()),
        "waiting-input" => Some(waiting()),
        "waiting-permission" => Some(permission()),
        "waiting-director" => Some(state(
            "ready for review",
            Review,
            "The ticket is waiting for the director.",
        )),
        "stale" => Some(state(
            "no agent",
            Neutral,
            "No agent is running for this ticket.",
        )),
        _ => None,
    }
}

fn progress_session_active(status: &str) -> bool {
    matches!(
        status.trim(),
        "working" | "reviewing" | "idle" | "awaiting_perm" | "starting"
    )
}

/// What a chip has room for after the state's label.
fn state_detail(
    label: &str,
    now: i64,
    wait: Option<&TicketWait>,
    worker: Option<&TicketWorkerProgress>,
) -> String {
    match label {
        "working" => {
            let since = wait
                .filter(|w| w.kind.trim() == "worker-running")
                .and_then(|w| w.since)
                .filter(|&s| s > 0)
                .or_else(|| worker.and_then(|w| w.started_at).filter(|&s| s > 0));
            since.map_or_else(String::new, |s| {
                format!(" {}", format_duration_secs(now - s))
            })
        }
        "idle" => worker
            .and_then(|w| w.idle_seconds)
            .filter(|&s| s > 0)
            .map_or_else(String::new, |s| format!(" {}", format_duration_secs(s))),
        "limited" => wait
            .and_then(|w| w.until)
            .filter(|&t| t > 0)
            .or_else(|| worker.and_then(|w| w.limited_until))
            .filter(|&t| t > now)
            .map_or_else(String::new, |t| format!(" until {}", format_clock_time(t))),
        "reviewing" => wait
            .and_then(|w| w.round)
            .filter(|&r| r > 0)
            .map_or_else(String::new, |r| format!(" · round {r}")),
        "landing blocked" => format!(
            ": {}",
            wait.map(|w| w.reason.as_str())
                .filter(|r| !r.is_empty())
                .unwrap_or("unknown")
        ),
        _ => String::new(),
    }
}

/// Compact progress chip for a ticket card or ticket header: the shared agent
/// state, with Doing time, auto-review round and harness/model in the tooltip.
/// `session` overlays live status, activity and harness from the board's
/// session stream, matching the web client's `ticketProgressChip`.
pub fn ticket_progress_chip(
    progress: Option<&TicketProgress>,
    session: Option<&Session>,
    column: &str,
    needs_answer: bool,
    now: i64,
) -> Option<ProgressChip> {
    let mut worker = progress.and_then(|p| p.worker.clone());
    if let Some(sess) = session {
        if !progress_session_active(&sess.status) {
            worker = None;
        } else {
            let mut merged = worker.unwrap_or_default();
            merged.session_id = sess.id;
            merged.status = sess.status.clone();
            let activity = sess.activity.trim();
            if !activity.is_empty() {
                merged.activity = activity.to_string();
            }
            if let Some(harness) = sess
                .harness
                .as_deref()
                .map(str::trim)
                .filter(|s| !s.is_empty())
            {
                merged.harness = harness.to_string();
            }
            if let Some(model) = sess
                .model
                .as_deref()
                .map(str::trim)
                .filter(|s| !s.is_empty())
            {
                merged.model = model.to_string();
            }
            if sess.started_at.is_some() {
                merged.started_at = sess.started_at;
            }
            worker = Some(merged);
        }
    }

    let wait = progress.and_then(|p| p.wait.as_ref());
    let shown = match (session, worker.as_ref()) {
        (Some(sess), w) => {
            let mut from = AgentStateSession::from(sess);
            if let Some(w) = w {
                from.activity = &w.activity;
            }
            Some(from)
        }
        (None, Some(w)) => Some(AgentStateSession {
            status: &w.status,
            activity: &w.activity,
            exit_code: None,
        }),
        (None, None) => None,
    };
    let state = agent_state(column, shown, wait, needs_answer);
    let label = state.as_ref().map(|s| {
        format!(
            "{}{}",
            s.label,
            state_detail(s.label, now, wait, worker.as_ref())
        )
    });

    let mut parts: Vec<String> = Vec::new();
    let mut lines: Vec<String> = Vec::new();
    if let Some(since) = progress.map(|p| p.doing_since).filter(|&t| t > 0) {
        let elapsed = format_duration_secs(now - since);
        parts.push(format!("Doing {elapsed}"));
        lines.push(format!("In Doing for {elapsed}"));
    }
    if let Some(round) = progress.map(|p| p.review_round).filter(|&r| r > 0) {
        parts.push(format!("review r{round}"));
        lines.push(format!("Auto-review: round {round}"));
    }
    if let Some(w) = worker.as_ref() {
        let harness_model = [w.harness.trim(), w.model.trim()]
            .into_iter()
            .filter(|s| !s.is_empty())
            .collect::<Vec<_>>()
            .join(" · ");
        if !harness_model.is_empty() {
            lines.push(format!("Harness: {harness_model}"));
        }
        if let Some(started) = w.started_at.filter(|&t| t > 0) {
            lines.push(format!(
                "Started: {} ({} ago)",
                format_clock_datetime(started),
                format_duration_secs(now - started)
            ));
        }
        if let Some(last) = w.last_output_at.filter(|&t| t > 0) {
            lines.push(format!(
                "Last activity: {} ago",
                format_duration_secs(now - last)
            ));
        } else if let Some(idle) = w.idle_seconds.filter(|&s| s > 0) {
            lines.push(format!("Idle: {}", format_duration_secs(idle)));
        }
        if let Some(until) = w.limited_until.filter(|&t| t > now) {
            lines.push(format!(
                "Rate limited: resets at {} ({})",
                format_clock_datetime(until),
                format_duration_secs(until - now)
            ));
        }
    }
    if let (Some(state), Some(label)) = (state.as_ref(), label.as_ref()) {
        lines.insert(0, state.reason.clone());
        parts.push(label.clone());
    }
    if parts.is_empty() {
        return None;
    }
    let text = match (wait, label) {
        (Some(_), Some(label)) => label,
        _ => parts.join(" · "),
    };
    Some(ProgressChip {
        text,
        tooltip: lines.join("\n"),
        tone: state.map_or(AgentTone::Neutral, |s| s.tone),
    })
}

/// The line above the Agent terminal: `driver · worktree`.
pub fn agent_line(driver: Option<&str>, worktree: &str) -> String {
    let driver = driver
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .unwrap_or("agent");
    let worktree = worktree.trim();
    if worktree.is_empty() {
        driver.to_string()
    } else {
        format!("{driver} · {}", tilde_home(worktree))
    }
}

fn tilde_home(path: &str) -> String {
    match std::env::var("HOME") {
        Ok(home) if !home.is_empty() && home != "/" => match path.strip_prefix(&home) {
            Some(rest) if rest.is_empty() || rest.starts_with('/') => format!("~{rest}"),
            _ => path.to_string(),
        },
        _ => path.to_string(),
    }
}

/// The Info tab's Status: an open question first, then the agent state, then
/// the column.
pub fn status_text(
    question: Option<&str>,
    column: &str,
    session: Option<AgentStateSession>,
    wait: Option<&TicketWait>,
    cleaned_up: bool,
) -> String {
    if let Some(q) = question.map(str::trim).filter(|q| !q.is_empty()) {
        return format!("Waiting on you: {q}");
    }
    let label = if cleaned_up {
        "cleaned up"
    } else {
        match agent_state(column, session, wait, false) {
            Some(state) => state.label,
            None if session.is_some() => "no agent running",
            None => "no session",
        }
    };
    let mut chars = label.chars();
    let agent: String = chars
        .next()
        .map(|c| c.to_uppercase().collect::<String>() + chars.as_str())
        .unwrap_or_default();
    let column = column.trim();
    if column.is_empty() {
        agent
    } else if column.to_lowercase() == label {
        column.to_string()
    } else {
        format!("{agent} · {column}")
    }
}

/// The Info tab's What changed: the latest `n` notes, newest first.
pub fn latest_notes(notes: &[FileNote], n: usize) -> Vec<&FileNote> {
    notes
        .iter()
        .rev()
        .filter(|note| !note.text.trim().is_empty())
        .take(n)
        .collect()
}

/// Shortens a note's RFC 3339 timestamp to `YYYY-MM-DD HH:MM`.
pub fn short_time(at: &str) -> String {
    let at = at.trim();
    if at.len() >= 16 && at.as_bytes().get(10) == Some(&b'T') {
        format!("{} {}", &at[..10], &at[11..16])
    } else {
        at.to_string()
    }
}

/// One still: its attachment index (for the attachments route) and label.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Still {
    pub index: usize,
    pub label: String,
}

/// The two stills the Info tab flips between: B is the latest, A the one
/// before it (the previous group's latest, or the same group's second).
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct StillPair {
    pub a: Option<Still>,
    pub b: Option<Still>,
}

fn is_still(att: &FileAttachment) -> bool {
    let kind = att.kind.trim();
    if !(kind.is_empty() || kind.eq_ignore_ascii_case("still")) {
        return false;
    }
    let lower = att.path.to_ascii_lowercase();
    [".png", ".jpg", ".jpeg", ".webp", ".gif"]
        .iter()
        .any(|ext| lower.ends_with(ext))
}

fn still_label(att: &FileAttachment) -> String {
    let caption = att.caption.trim();
    let name = if caption.is_empty() {
        att.path.rsplit(['/', '\\']).next().unwrap_or(&att.path)
    } else {
        caption
    };
    let group = att.group.trim();
    if group.is_empty() || group == name {
        name.to_string()
    } else {
        format!("{group} · {name}")
    }
}

/// Picks the A/B stills like the web client's StillsSection: stills are
/// grouped by `group`, groups ordered by their newest still. Attachments
/// are appended as they are added, so a higher index is newer.
pub fn pick_stills(attachments: &[FileAttachment]) -> StillPair {
    // (group, newest-first indices), ordered by first appearance.
    let mut groups: Vec<(&str, Vec<usize>)> = Vec::new();
    for (i, att) in attachments.iter().enumerate() {
        if !is_still(att) {
            continue;
        }
        let g = att.group.trim();
        match groups.iter_mut().find(|(name, _)| *name == g) {
            Some((_, items)) => items.insert(0, i),
            None => groups.push((g, vec![i])),
        }
    }
    groups.sort_by_key(|(_, items)| std::cmp::Reverse(items[0]));
    let mk = |i: usize| Still {
        index: i,
        label: still_label(&attachments[i]),
    };
    let b = groups.first().map(|(_, items)| items[0]);
    let a = groups
        .get(1)
        .map(|(_, items)| items[0])
        .or_else(|| groups.first().and_then(|(_, items)| items.get(1).copied()));
    StillPair {
        a: a.map(mk),
        b: b.map(mk),
    }
}

/// Kind of a line inside a parsed unified diff file section.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum DiffLineKind {
    Hunk,
    Add,
    Del,
    Context,
    Meta,
}

/// One displayable line inside a parsed unified diff file section.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct DiffLine {
    pub kind: DiffLineKind,
    pub text: String,
}

/// One file's diff section: header path, +/- counts, and colored hunk lines.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct DiffFile {
    pub path: String,
    pub additions: usize,
    pub deletions: usize,
    pub lines: Vec<DiffLine>,
}

fn strip_diff_prefix(raw: &str) -> &str {
    let trimmed = raw.trim().trim_matches('"');
    trimmed
        .strip_prefix("a/")
        .or_else(|| trimmed.strip_prefix("b/"))
        .unwrap_or(trimmed)
}

fn parse_git_diff_header_path(line: &str) -> Option<String> {
    let rest = line.strip_prefix("diff --git ")?;
    // Standard format: `a/<old> b/<new>`. Split on ` b/` from the right so
    // paths without spaces (and most paths with spaces) resolve cleanly.
    if let Some((_, right)) = rest.rsplit_once(" b/") {
        return Some(right.trim_matches('"').to_string());
    }
    rest.split_whitespace()
        .last()
        .map(|s| strip_diff_prefix(s).to_string())
}

/// Parses a unified diff (`git diff --no-color -M`) into per-file sections
/// with addition/deletion counts and classified hunk lines.
pub fn parse_unified_diff(patch: &str) -> Vec<DiffFile> {
    let mut files: Vec<DiffFile> = Vec::new();
    let mut current: Option<DiffFile> = None;
    let mut in_hunk = false;
    let mut rename_from: Option<String> = None;

    let flush = |files: &mut Vec<DiffFile>, cur: &mut Option<DiffFile>| {
        if let Some(f) = cur.take() {
            files.push(f);
        }
    };

    for raw_line in patch.lines() {
        let line = raw_line.strip_suffix('\r').unwrap_or(raw_line);

        if line.starts_with("diff --git ") {
            flush(&mut files, &mut current);
            in_hunk = false;
            rename_from = None;
            let path = parse_git_diff_header_path(line).unwrap_or_else(|| line.to_string());
            current = Some(DiffFile {
                path,
                additions: 0,
                deletions: 0,
                lines: Vec::new(),
            });
            continue;
        }

        if let Some(from) = line.strip_prefix("rename from ") {
            rename_from = Some(from.trim().to_string());
            continue;
        }
        if let Some(to) = line.strip_prefix("rename to ") {
            if let Some(file) = current.as_mut() {
                let to = to.trim();
                file.path = match rename_from.take() {
                    Some(from) if !from.is_empty() && from != to => format!("{from} → {to}"),
                    _ => to.to_string(),
                };
            }
            continue;
        }

        if line.starts_with("--- ") {
            if current.is_none() {
                let path = strip_diff_prefix(line.trim_start_matches("--- "));
                current = Some(DiffFile {
                    path: path.to_string(),
                    additions: 0,
                    deletions: 0,
                    lines: Vec::new(),
                });
            }
            in_hunk = false;
            continue;
        }
        if let Some(rest) = line.strip_prefix("+++ ") {
            if let Some(file) = current.as_mut() {
                let p = strip_diff_prefix(rest);
                if p != "/dev/null" && !p.is_empty() && !file.path.contains('→') {
                    file.path = p.to_string();
                }
            }
            in_hunk = false;
            continue;
        }

        if line.starts_with("@@ ") {
            in_hunk = true;
            if let Some(file) = current.as_mut() {
                file.lines.push(DiffLine {
                    kind: DiffLineKind::Hunk,
                    text: line.to_string(),
                });
            }
            continue;
        }

        if in_hunk {
            if let Some(file) = current.as_mut() {
                if line.starts_with('+') {
                    file.additions += 1;
                    file.lines.push(DiffLine {
                        kind: DiffLineKind::Add,
                        text: line.to_string(),
                    });
                } else if line.starts_with('-') {
                    file.deletions += 1;
                    file.lines.push(DiffLine {
                        kind: DiffLineKind::Del,
                        text: line.to_string(),
                    });
                } else if line.starts_with('\\') {
                    file.lines.push(DiffLine {
                        kind: DiffLineKind::Meta,
                        text: line.to_string(),
                    });
                } else {
                    file.lines.push(DiffLine {
                        kind: DiffLineKind::Context,
                        text: line.to_string(),
                    });
                }
            }
            continue;
        }

        if line.starts_with("Binary files ") || line == "GIT binary patch" {
            if let Some(file) = current.as_mut() {
                file.lines.push(DiffLine {
                    kind: DiffLineKind::Meta,
                    text: line.to_string(),
                });
            }
        }
    }

    flush(&mut files, &mut current);
    files
}

/// Visual tone for a Tasks tab row's state/duration badge.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum TaskStateTone {
    Running,
    Passed,
    Failed,
    Queued,
    Neutral,
}

/// One row in the ticket pane's Tasks tab.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct TaskRow {
    pub title: String,
    pub meta: String,
    pub tone: TaskStateTone,
    sort_bucket: u8,
    sort_ts: i64,
}

fn format_local_clock(ts: i64, format: &str) -> String {
    gtk4::glib::DateTime::from_unix_local(ts)
        .ok()
        .and_then(|t| t.format(format).ok())
        .map(|s| s.to_string())
        .unwrap_or_default()
}

/// Formats a Unix-seconds timestamp as local 24-hour `HH:MM`.
fn format_clock_time(ts: i64) -> String {
    format_local_clock(ts, "%H:%M")
}

/// Formats a Unix-seconds timestamp as local `YYYY-MM-DD HH:MM` for tooltips.
fn format_clock_datetime(ts: i64) -> String {
    format_local_clock(ts, "%Y-%m-%d %H:%M")
}

/// Formats a non-negative duration in seconds concisely (`38 s`, `4 min`, `1 h 12 m`).
pub fn format_duration_secs(secs: i64) -> String {
    let secs = secs.max(0);
    if secs < 60 {
        format!("{secs} s")
    } else if secs < 3600 {
        format!("{} min", secs / 60)
    } else {
        let hours = secs / 3600;
        let mins = (secs % 3600) / 60;
        if mins == 0 {
            format!("{hours} h")
        } else {
            format!("{hours} h {mins} m")
        }
    }
}

/// Parses an RFC 3339 timestamp (`YYYY-MM-DDTHH:MM:SS[.frac](Z|+HH:MM|-HH:MM)`)
/// into Unix epoch seconds without external date crates.
pub fn parse_rfc3339_unix(ts: &str) -> Option<i64> {
    parse_rfc3339_parts(ts).map(|(secs, _)| secs)
}

/// Parses an RFC 3339 timestamp into Unix epoch nanoseconds so fractional
/// seconds keep their ordering beyond whole-second resolution.
pub fn parse_rfc3339_unix_nanos(ts: &str) -> Option<i128> {
    parse_rfc3339_parts(ts)
        .map(|(secs, nanos)| i128::from(secs) * 1_000_000_000 + i128::from(nanos))
}

fn parse_rfc3339_parts(ts: &str) -> Option<(i64, u32)> {
    let s = ts.trim();
    if s.len() < 20 {
        return None;
    }
    let bytes = s.as_bytes();
    if bytes.get(4) != Some(&b'-')
        || bytes.get(7) != Some(&b'-')
        || !matches!(bytes.get(10), Some(b'T' | b't' | b' '))
        || bytes.get(13) != Some(&b':')
        || bytes.get(16) != Some(&b':')
    {
        return None;
    }
    let year: i64 = s.get(0..4)?.parse().ok()?;
    let month: i64 = s.get(5..7)?.parse().ok()?;
    let day: i64 = s.get(8..10)?.parse().ok()?;
    let hour: i64 = s.get(11..13)?.parse().ok()?;
    let min: i64 = s.get(14..16)?.parse().ok()?;
    let sec: i64 = s.get(17..19)?.parse().ok()?;
    if !(1..=12).contains(&month)
        || !(1..=31).contains(&day)
        || !(0..=23).contains(&hour)
        || !(0..=59).contains(&min)
        || !(0..=60).contains(&sec)
    {
        return None;
    }

    // Keep the optional fractional seconds (`.123456`) as nanoseconds while
    // advancing past every fractional digit.
    let mut rest = s.get(19..)?;
    let mut nanos = 0u32;
    if let Some(after_dot) = rest.strip_prefix('.') {
        let digits = after_dot.bytes().take_while(|b| b.is_ascii_digit()).count();
        for (i, b) in after_dot.bytes().take(digits.min(9)).enumerate() {
            nanos += u32::from(b - b'0') * 10u32.pow(8 - i as u32);
        }
        rest = after_dot.get(digits..)?;
    }

    let offset_secs: i64 = if rest.eq_ignore_ascii_case("Z") {
        0
    } else if rest.len() == 6 && matches!(rest.as_bytes().first(), Some(b'+' | b'-')) {
        if rest.as_bytes().get(3) != Some(&b':') {
            return None;
        }
        let sign = if rest.starts_with('-') { -1 } else { 1 };
        let oh: i64 = rest.get(1..3)?.parse().ok()?;
        let om: i64 = rest.get(4..6)?.parse().ok()?;
        sign * (oh * 3600 + om * 60)
    } else {
        return None;
    };

    // Howard Hinnant's civil-to-days algorithm (epoch 1970-01-01).
    let y = if month <= 2 { year - 1 } else { year };
    let era = y.div_euclid(400);
    let yoe = y - era * 400;
    let m_adj = if month > 2 { month - 3 } else { month + 9 };
    let doy = (153 * m_adj + 2) / 5 + day - 1;
    let doe = yoe * 365 + yoe / 4 - yoe / 100 + doy;
    let days = era * 146_097 + doe - 719_468;

    Some((
        days * 86_400 + hour * 3600 + min * 60 + sec - offset_secs,
        nanos,
    ))
}

fn job_title(job: &Job) -> String {
    let base = if !job.name.trim().is_empty() {
        job.name.trim()
    } else {
        job.command.trim()
    };
    let resource = job.resource.trim();
    if resource.is_empty()
        || base
            .to_ascii_lowercase()
            .starts_with(&resource.to_ascii_lowercase())
    {
        if base.is_empty() {
            format!("Job #{}", job.id)
        } else {
            base.to_string()
        }
    } else if base.is_empty() {
        resource.to_string()
    } else {
        format!("{resource}: {base}")
    }
}

/// Combines a ticket's jobs, session task runs, and PR checks into display
/// rows ordered with active items first, then newest finished items.
pub fn build_task_rows(
    jobs: &[Job],
    task_runs: &[TaskRun],
    pr_detail: Option<&PRDetail>,
    now_unix: i64,
) -> Vec<TaskRow> {
    let mut rows = Vec::new();

    for job in jobs {
        let title = job_title(job);
        let (state_label, tone, bucket) = match job.state.as_str() {
            "running" if job.stalled => ("stalled", TaskStateTone::Failed, 0),
            "running" => ("running", TaskStateTone::Running, 0),
            "queued" => ("queued", TaskStateTone::Queued, 1),
            "succeeded" => ("done", TaskStateTone::Passed, 2),
            "failed" => ("failed", TaskStateTone::Failed, 2),
            "timed_out" => ("timed out", TaskStateTone::Failed, 2),
            "canceled" => ("canceled", TaskStateTone::Neutral, 2),
            other => (
                if other.is_empty() { "unknown" } else { other },
                TaskStateTone::Neutral,
                2,
            ),
        };
        let started = job.started_at.as_deref().and_then(parse_rfc3339_unix);
        let finished = job.finished_at.as_deref().and_then(parse_rfc3339_unix);
        let created = parse_rfc3339_unix(&job.created_at).unwrap_or(0);
        let meta = if let Some(s) = started {
            let end = finished.unwrap_or(now_unix);
            format!("{state_label} · {}", format_duration_secs(end - s))
        } else if job.state == "queued" {
            match job.position.filter(|&p| p > 0) {
                Some(pos) => format!("queued · #{pos}"),
                None => "queued".to_string(),
            }
        } else {
            state_label.to_string()
        };
        let sort_ts = finished.or(started).unwrap_or(created);
        rows.push(TaskRow {
            title,
            meta,
            tone,
            sort_bucket: bucket,
            sort_ts,
        });
    }

    for run in task_runs {
        let title = if !run.task_label.trim().is_empty() {
            run.task_label.trim().to_string()
        } else if !run.command.trim().is_empty() {
            run.command.trim().to_string()
        } else {
            format!("Task #{}", run.id)
        };
        let (state_label, tone, bucket) = match run.status.as_str() {
            "running" => ("running", TaskStateTone::Running, 0),
            "exited" if run.exit_code == Some(0) => ("passed", TaskStateTone::Passed, 2),
            "exited" => ("failed", TaskStateTone::Failed, 2),
            "stopped" => ("stopped", TaskStateTone::Neutral, 2),
            other => (
                if other.is_empty() { "unknown" } else { other },
                TaskStateTone::Neutral,
                2,
            ),
        };
        let meta = if run.started_at > 0 {
            let end = run.stopped_at.unwrap_or(now_unix);
            format!(
                "{state_label} · {}",
                format_duration_secs(end - run.started_at)
            )
        } else {
            state_label.to_string()
        };
        let sort_ts = run.stopped_at.unwrap_or(run.started_at);
        rows.push(TaskRow {
            title,
            meta,
            tone,
            sort_bucket: bucket,
            sort_ts,
        });
    }

    if let Some(detail) = pr_detail {
        let c = &detail.checks;
        if c.total > 0 {
            for failing in &c.failing {
                rows.push(TaskRow {
                    title: failing.name.clone(),
                    meta: "failed".to_string(),
                    tone: TaskStateTone::Failed,
                    sort_bucket: 2,
                    sort_ts: 0,
                });
            }
            if c.failure == 0 && c.pending == 0 {
                rows.push(TaskRow {
                    title: "PR checks".to_string(),
                    meta: format!("passed · {}/{}", c.success, c.total),
                    tone: TaskStateTone::Passed,
                    sort_bucket: 2,
                    sort_ts: 0,
                });
            } else if c.pending > 0 {
                rows.push(TaskRow {
                    title: "PR checks".to_string(),
                    meta: format!("running · {}/{} passed", c.success, c.total),
                    tone: TaskStateTone::Running,
                    sort_bucket: 0,
                    sort_ts: now_unix,
                });
            }
        }
    }

    rows.sort_by(|a, b| {
        a.sort_bucket
            .cmp(&b.sort_bucket)
            .then_with(|| b.sort_ts.cmp(&a.sort_ts))
            .then_with(|| a.title.cmp(&b.title))
    });
    rows
}

#[cfg(test)]
mod tests {
    use super::*;

    fn att(path: &str, kind: &str, group: &str, caption: &str) -> FileAttachment {
        FileAttachment {
            path: path.into(),
            kind: kind.into(),
            caption: caption.into(),
            group: group.into(),
            added: String::new(),
        }
    }

    fn note(at: &str, text: &str) -> FileNote {
        FileNote {
            at: at.into(),
            author: "worker".into(),
            text: text.into(),
        }
    }

    #[test]
    fn header_tag_skips_empty_parts() {
        assert_eq!(
            header_tag("agentic-kanban", "Studio", "Doing"),
            "agentic-kanban · Studio · Doing"
        );
        assert_eq!(header_tag("veloverse", "", "Review"), "veloverse · Review");
    }

    #[test]
    fn agent_line_names_driver_and_worktree() {
        assert_eq!(
            agent_line(Some("claude"), "/srv/wt/x"),
            "claude · /srv/wt/x"
        );
        assert_eq!(agent_line(None, ""), "agent");
        assert_eq!(agent_line(Some("  "), "/srv/wt/y"), "agent · /srv/wt/y");
    }

    fn agent(status: &'static str, activity: &'static str) -> AgentStateSession<'static> {
        AgentStateSession {
            status,
            activity,
            exit_code: None,
        }
    }

    fn wait(kind: &str) -> TicketWait {
        TicketWait {
            kind: kind.into(),
            ..Default::default()
        }
    }

    // The same table as web/tests/unit/ticketPane.test.ts.
    #[test]
    fn agent_state_maps_every_state_to_the_web_labels() {
        use AgentTone::*;
        let idle = Some(agent("idle", ""));
        let waiting = Some(agent("idle", "waiting-for-input"));
        let exited = |code| {
            Some(AgentStateSession {
                exit_code: code,
                ..agent("idle", "exited")
            })
        };
        let cases = [
            ("", idle, "", true, Some(("waiting on you", Waiting))),
            (
                "",
                Some(agent("working", "working")),
                "",
                false,
                Some(("working", Working)),
            ),
            (
                "",
                Some(agent("starting", "")),
                "",
                false,
                Some(("starting", Working)),
            ),
            (
                "",
                Some(agent("reviewing", "")),
                "",
                false,
                Some(("reviewing", Working)),
            ),
            ("", idle, "auto-review", false, Some(("reviewing", Working))),
            (
                "",
                None,
                "worker-fixing",
                false,
                Some(("fixing review findings", Working)),
            ),
            ("", waiting, "limited", false, Some(("limited", Attention))),
            (
                "",
                None,
                "landing-blocked",
                false,
                Some(("landing blocked", Attention)),
            ),
            (
                "",
                Some(agent("working", "prompt-blocked")),
                "",
                false,
                Some(("waiting for permission", Attention)),
            ),
            (
                "Doing",
                waiting,
                "",
                false,
                Some(("waiting for input", Attention)),
            ),
            (
                "Review",
                waiting,
                "",
                false,
                Some(("ready for review", Review)),
            ),
            ("Done", waiting, "", false, Some(("done", Neutral))),
            (
                "Review",
                exited(Some(0)),
                "",
                false,
                Some(("ready for review", Review)),
            ),
            ("Done", exited(Some(0)), "", false, Some(("done", Neutral))),
            (
                "Review",
                Some(agent("stopped", "")),
                "",
                false,
                Some(("ready for review", Review)),
            ),
            (
                "Review",
                exited(Some(2)),
                "",
                false,
                Some(("crashed", Error)),
            ),
            (
                "Done",
                exited(Some(-1)),
                "",
                false,
                Some(("crashed", Error)),
            ),
            ("Doing", exited(None), "", false, Some(("exited", Error))),
            (
                "Review",
                Some(agent("error", "")),
                "",
                false,
                Some(("error", Error)),
            ),
            ("Doing", idle, "", false, Some(("idle", Neutral))),
            (
                "Review",
                None,
                "",
                false,
                Some(("ready for review", Review)),
            ),
            ("Doing", None, "stale", false, Some(("no agent", Neutral))),
            ("Blocked", None, "", false, Some(("blocked", Error))),
            ("Backlog", None, "", false, None),
            ("Done", None, "", false, None),
        ];
        for (i, (column, session, kind, needs_answer, want)) in cases.into_iter().enumerate() {
            let w = (!kind.is_empty()).then(|| wait(kind));
            let got = agent_state(column, session, w.as_ref(), needs_answer);
            assert_eq!(got.map(|s| (s.label, s.tone)), want, "case {i}");
        }
    }

    #[test]
    fn status_puts_open_question_first() {
        let working = Some(agent("working", "working"));
        assert_eq!(
            status_text(Some("Pick A or B?"), "Doing", working, None, false),
            "Waiting on you: Pick A or B?"
        );
        assert_eq!(
            status_text(None, "Doing", working, None, false),
            "Working · Doing"
        );
        assert_eq!(
            status_text(None, "Review", Some(agent("idle", "exited")), None, false),
            "Ready for review · Review"
        );
        assert_eq!(
            status_text(None, "Done", Some(agent("stopped", "")), None, false),
            "Done"
        );
        assert_eq!(
            status_text(Some(" "), "Ready", None, None, false),
            "No session · Ready"
        );
        assert_eq!(
            status_text(None, "Done", working, None, true),
            "Cleaned up · Done"
        );
    }

    #[test]
    fn latest_notes_are_newest_first_and_skip_blank() {
        let notes = vec![note("1", "first"), note("2", "second"), note("3", " ")];
        let got: Vec<&str> = latest_notes(&notes, 2)
            .iter()
            .map(|n| n.text.as_str())
            .collect();
        assert_eq!(got, vec!["second", "first"]);
    }

    #[test]
    fn short_time_trims_rfc3339() {
        assert_eq!(short_time("2026-12-16T02:17:44.1Z"), "2026-12-16 02:17");
        assert_eq!(short_time("yesterday"), "yesterday");
    }

    #[test]
    fn pick_stills_pairs_latest_group_with_previous() {
        let atts = vec![
            att("/s/a1.png", "still", "rust", ""),
            att("/s/log.txt", "log", "", ""),
            att("/s/b1.png", "still", "fog", "Fog bank"),
            att("/s/clip.png", "video", "", ""),
        ];
        let pair = pick_stills(&atts);
        assert_eq!(
            pair.b,
            Some(Still {
                index: 2,
                label: "fog · Fog bank".into()
            })
        );
        assert_eq!(
            pair.a,
            Some(Still {
                index: 0,
                label: "rust · a1.png".into()
            })
        );
    }

    #[test]
    fn pick_stills_uses_one_groups_last_two() {
        let atts = vec![
            att("/s/one.jpg", "", "", ""),
            att("/s/two.webp", "", "", ""),
        ];
        let pair = pick_stills(&atts);
        assert_eq!(pair.b.map(|s| s.index), Some(1));
        assert_eq!(pair.a.map(|s| s.index), Some(0));
    }

    #[test]
    fn pick_stills_empty_without_images() {
        let atts = vec![att("/s/notes.md", "", "", "")];
        assert_eq!(pick_stills(&atts), StillPair::default());
    }

    #[test]
    fn only_live_sessions_attach() {
        assert!(session_is_live("idle"));
        assert!(!session_is_live("stopped"));
        assert!(!session_is_live(""));
    }

    #[test]
    fn parse_unified_diff_counts_files_and_lines() {
        let patch = "\
diff --git a/scripts/oc_climb.py b/scripts/oc_climb.py
index 1111111..2222222 100644
--- a/scripts/oc_climb.py
+++ b/scripts/oc_climb.py
@@ -88,4 +88,6 @@ def rail_material(look):
     base = look.get(\"rail_steel\", STEEL)
-    rough = 0.35
+    rough = 0.35 + 0.3 * look[\"rust\"]
+    streaks = rain_streaks(scale=0.8)
+    base = darken(base)
     return Material(base, rough)
diff --git a/old.txt b/new.txt
similarity index 100%
rename from old.txt
rename to new.txt
diff --git a/bin.png b/bin.png
Binary files a/bin.png and b/bin.png differ
";
        let files = parse_unified_diff(patch);
        assert_eq!(files.len(), 3);
        assert_eq!(files[0].path, "scripts/oc_climb.py");
        assert_eq!(files[0].additions, 3);
        assert_eq!(files[0].deletions, 1);
        assert_eq!(files[0].lines[0].kind, DiffLineKind::Hunk);
        assert_eq!(files[0].lines[2].kind, DiffLineKind::Del);
        assert_eq!(files[0].lines[3].kind, DiffLineKind::Add);
        assert_eq!(files[1].path, "old.txt → new.txt");
        assert_eq!(files[1].additions, 0);
        assert_eq!(files[2].path, "bin.png");
        assert_eq!(files[2].lines.len(), 1);
        assert_eq!(files[2].lines[0].kind, DiffLineKind::Meta);
    }

    #[test]
    fn parse_unified_diff_empty_patch() {
        assert!(parse_unified_diff("").is_empty());
        assert!(parse_unified_diff("   \n").is_empty());
    }

    #[test]
    fn duration_formatting_matches_studio_style() {
        assert_eq!(format_duration_secs(-5), "0 s");
        assert_eq!(format_duration_secs(38), "38 s");
        assert_eq!(format_duration_secs(240), "4 min");
        assert_eq!(format_duration_secs(1860), "31 min");
        assert_eq!(format_duration_secs(3600), "1 h");
        assert_eq!(format_duration_secs(4320), "1 h 12 m");
    }

    #[test]
    fn agent_attachable_skips_an_exited_agent_unless_started() {
        assert!(agent_attachable("idle", "", false));
        assert!(!agent_attachable("idle", "exited", false));
        assert!(agent_attachable("idle", "exited", true));
        assert!(!agent_attachable("stopped", "", true));
    }

    #[test]
    fn rfc3339_parser_handles_utc_and_offsets() {
        assert_eq!(parse_rfc3339_unix("1970-01-01T00:00:00Z"), Some(0));
        assert_eq!(
            parse_rfc3339_unix("2026-12-16T02:17:44.123Z"),
            parse_rfc3339_unix("2026-12-15T20:17:44-06:00")
        );
        assert_eq!(parse_rfc3339_unix("not-a-time"), None);
    }

    #[test]
    fn rfc3339_parser_preserves_fractional_seconds() {
        assert_eq!(
            parse_rfc3339_unix_nanos("1970-01-01T00:00:00.000000001Z"),
            Some(1)
        );
        assert!(
            parse_rfc3339_unix_nanos("2026-12-16T02:17:44.2Z")
                > parse_rfc3339_unix_nanos("2026-12-16T02:17:44.19Z")
        );
        assert_eq!(
            parse_rfc3339_unix_nanos("2026-12-16T02:17:44.123456789Z"),
            parse_rfc3339_unix_nanos("2026-12-15T20:17:44.123456789-06:00")
        );
    }

    #[test]
    fn build_task_rows_orders_active_first_and_formats_durations() {
        let now = parse_rfc3339_unix("2026-12-16T03:00:00Z").unwrap_or(0);
        let jobs = vec![
            Job {
                id: 1,
                name: "build-level, dress stage".into(),
                board_id: 1,
                ticket_id: Some(10),
                session_id: 2,
                resource: "Unreal".into(),
                command: "ue build".into(),
                dir: String::new(),
                artifacts: vec![],
                outputs: vec![],
                state: "succeeded".into(),
                exit_code: Some(0),
                error: String::new(),
                stalled: false,
                position: None,
                created_at: "2026-12-16T02:00:00Z".into(),
                started_at: Some("2026-12-16T02:00:00Z".into()),
                finished_at: Some("2026-12-16T02:31:00Z".into()),
            },
            Job {
                id: 2,
                name: "look, 2 variants".into(),
                board_id: 1,
                ticket_id: Some(10),
                session_id: 2,
                resource: "Unreal".into(),
                command: "ue look".into(),
                dir: String::new(),
                artifacts: vec![],
                outputs: vec![],
                state: "running".into(),
                exit_code: None,
                error: String::new(),
                stalled: false,
                position: None,
                created_at: "2026-12-16T02:56:00Z".into(),
                started_at: Some("2026-12-16T02:56:00Z".into()),
                finished_at: None,
            },
        ];
        let runs = vec![TaskRun {
            id: 5,
            session_id: 2,
            task_label: "Lint and tests".into(),
            command: "go test ./...".into(),
            status: "exited".into(),
            exit_code: Some(0),
            started_at: now - 100,
            stopped_at: Some(now - 62),
        }];
        let rows = build_task_rows(&jobs, &runs, None, now);
        assert_eq!(rows.len(), 3);
        assert_eq!(rows[0].title, "Unreal: look, 2 variants");
        assert_eq!(rows[0].meta, "running · 4 min");
        assert_eq!(rows[0].tone, TaskStateTone::Running);
        assert_eq!(rows[1].title, "Lint and tests");
        assert_eq!(rows[1].meta, "passed · 38 s");
        assert_eq!(rows[1].tone, TaskStateTone::Passed);
        assert_eq!(rows[2].title, "Unreal: build-level, dress stage");
        assert_eq!(rows[2].meta, "done · 31 min");
        assert_eq!(rows[2].tone, TaskStateTone::Passed);
    }

    #[test]
    fn progress_chip_formats_waiting_phrase_and_tooltip() {
        use crate::api::{TicketProgress, TicketWait, TicketWorkerProgress};

        let progress = TicketProgress {
            doing_since: 1_000,
            review_round: 2,
            wait: Some(TicketWait {
                kind: "worker-running".into(),
                since: Some(1_300),
                ..Default::default()
            }),
            worker: Some(TicketWorkerProgress {
                session_id: 7,
                status: "working".into(),
                activity: "working".into(),
                harness: "codex".into(),
                model: "gpt-5.2-codex".into(),
                started_at: Some(1_300),
                last_output_at: Some(2_500),
                idle_seconds: None,
                limited_until: Some(4_000),
            }),
        };
        let chip = ticket_progress_chip(Some(&progress), None, "Doing", false, 2_560)
            .expect("progress chip");
        assert_eq!(chip.text, "working 21 min");
        assert_eq!(chip.tone, AgentTone::Working);
        assert!(chip.tooltip.starts_with("Its agent is working."));
        assert!(chip.tooltip.contains("In Doing for 26 min"));
        assert!(chip.tooltip.contains("Auto-review: round 2"));
        assert!(chip.tooltip.contains("Harness: codex · gpt-5.2-codex"));
        assert!(chip.tooltip.contains(&format!(
            "Started: {} (21 min ago)",
            format_clock_datetime(1_300)
        )));
        assert!(chip.tooltip.contains("Last activity: 1 min ago"));
        assert!(chip.tooltip.contains(&format!(
            "Rate limited: resets at {} (24 min)",
            format_clock_datetime(4_000)
        )));
        assert_eq!(format_clock_time(4_000).len(), 5);
        assert_eq!(format_clock_datetime(4_000).len(), 16);
    }

    #[test]
    fn progress_chip_overlays_live_session_and_drops_stopped_worker() {
        use crate::api::{TicketProgress, TicketWorkerProgress};

        let mut sess = Session {
            agent_exit_code: None,
            worktree_cleaned_at: None,
            id: 7,
            ticket_id: 5,
            worktree_path: String::new(),
            branch_name: String::new(),
            status: "stopped".into(),
            activity: "exited".into(),
            harness: Some("claude".into()),
            model: None,
            started_at: None,
            pr_number: None,
        };
        let progress = TicketProgress {
            doing_since: 0,
            review_round: 1,
            wait: None,
            worker: Some(TicketWorkerProgress {
                session_id: 7,
                status: "working".into(),
                activity: "working".into(),
                ..Default::default()
            }),
        };
        let chip =
            ticket_progress_chip(Some(&progress), Some(&sess), "Doing", false, 2_000).unwrap();
        assert_eq!(chip.text, "review r1");
        assert_eq!(chip.tone, AgentTone::Neutral);

        sess.status = "working".into();
        sess.activity = "working".into();
        sess.harness = Some("agy".into());
        sess.model = Some("gemini".into());
        sess.started_at = Some(1_000);
        let chip = ticket_progress_chip(None, Some(&sess), "Doing", false, 2_000).unwrap();
        assert_eq!(chip.text, "working 16 min");
        assert_eq!(chip.tone, AgentTone::Working);
        assert!(chip.tooltip.contains("Harness: agy · gemini"));
        assert!(chip.tooltip.contains(&format!(
            "Started: {} (16 min ago)",
            format_clock_datetime(1_000)
        )));
    }

    #[test]
    fn progress_chip_maps_blocked_waiting_and_empty() {
        use crate::api::{TicketProgress, TicketWorkerProgress};

        let blocked = TicketProgress {
            worker: Some(TicketWorkerProgress {
                session_id: 1,
                status: "awaiting_perm".into(),
                activity: "prompt-blocked".into(),
                ..Default::default()
            }),
            ..Default::default()
        };
        let chip = ticket_progress_chip(Some(&blocked), None, "Doing", false, 100).unwrap();
        assert_eq!(chip.text, "waiting for permission");
        assert_eq!(chip.tone, AgentTone::Attention);
        assert_eq!(chip.tooltip, "Its agent is waiting for permission.");

        let idle = TicketProgress {
            worker: Some(TicketWorkerProgress {
                session_id: 2,
                status: "idle".into(),
                idle_seconds: Some(300),
                ..Default::default()
            }),
            ..Default::default()
        };
        let chip = ticket_progress_chip(Some(&idle), None, "Doing", false, 100).unwrap();
        assert_eq!(chip.text, "idle 5 min");
        assert_eq!(chip.tone, AgentTone::Neutral);

        assert_eq!(ticket_progress_chip(None, None, "Doing", false, 100), None);
        assert_eq!(
            ticket_progress_chip(Some(&TicketProgress::default()), None, "Doing", false, 100),
            None
        );
    }

    #[test]
    fn progress_chip_adds_detail_to_wait_states() {
        use crate::api::{TicketProgress, TicketWait, TicketWorkerProgress};

        let limited_until = 2_000 + 44 * 60;
        let limited_text = format!("limited until {}", format_clock_time(limited_until));
        let cases: [(&str, &str, &str, Option<i64>); 6] = [
            ("auto-review", "reviewing · round 2", "", None),
            ("limited", &limited_text, "", Some(limited_until)),
            (
                "landing-blocked",
                "landing blocked: needs director review",
                "needs director review",
                None,
            ),
            ("waiting-director", "ready for review", "", None),
            ("stale", "no agent", "", None),
            ("worker-running", "working", "", None),
        ];
        for (kind, text, reason, until) in cases {
            let progress = TicketProgress {
                wait: Some(TicketWait {
                    kind: kind.into(),
                    round: (kind == "auto-review").then_some(2),
                    until,
                    reason: reason.into(),
                    ..Default::default()
                }),
                ..Default::default()
            };
            let chip = ticket_progress_chip(Some(&progress), None, "Doing", false, 2_000).unwrap();
            assert_eq!(chip.text, text);
        }
        let limited_worker = TicketProgress {
            wait: Some(TicketWait {
                kind: "limited".into(),
                ..Default::default()
            }),
            worker: Some(TicketWorkerProgress {
                limited_until: Some(4_000),
                ..Default::default()
            }),
            ..Default::default()
        };
        assert_eq!(
            ticket_progress_chip(Some(&limited_worker), None, "Doing", false, 2_000)
                .unwrap()
                .text,
            format!("limited until {}", format_clock_time(4_000))
        );
    }
}
