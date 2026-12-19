use super::DirectorWorker;
use serde::{Deserialize, Serialize};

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
