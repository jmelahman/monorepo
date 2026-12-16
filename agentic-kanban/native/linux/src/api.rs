use crate::protocol::{BoardEventEnvelope, BoardGrouping, SseParser};
use futures_util::StreamExt;
use serde::{Deserialize, Serialize};
use std::time::Duration;
use tokio::sync::mpsc;

/// The HTTP API version this app was built for. Bump it with `APIVersion` in
/// `internal/api/apiversion.go`; a Go test fails until they agree. See
/// `docs/guide/api-versions.md`.
pub const API_VERSION: u32 = 1;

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
    pub session_id: i64,
    #[serde(default)]
    pub ticket_id: i64,
    #[serde(default)]
    pub slug: String,
    #[serde(default)]
    pub title: String,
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
    pub director_paused: bool,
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
                if self.waiting_workers > 0 {
                    format!(
                        "● RUNNING {}/{} · {} WAITING · READY {}",
                        self.running_workers, slots, self.waiting_workers, self.ready_count
                    )
                } else {
                    format!(
                        "● RUNNING {}/{} · READY {}",
                        self.running_workers, slots, self.ready_count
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
            "Queue: {} ({}/{} running, {} waiting, {} ready)",
            state,
            self.running_workers,
            self.slots.max(1),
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
        } else if self.director_paused {
            "paused"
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

#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct DirectorStatus {
    #[serde(default)]
    pub enabled: bool,
    #[serde(default)]
    pub paused: bool,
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

#[derive(Debug, Clone, Deserialize, PartialEq, Eq)]
pub struct InboxItem {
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

    pub async fn board_state(&self, board_id: i64) -> Result<BoardState, String> {
        self.get_json(&format!("/api/boards/{board_id}/state"))
            .await
    }

    pub async fn director_status(&self, board_id: i64) -> Result<DirectorStatus, String> {
        self.get_json(&format!("/api/boards/{board_id}/director"))
            .await
    }

    pub async fn board_queue(&self, board_id: i64) -> Result<QueueSummary, String> {
        self.get_json(&format!("/api/boards/{board_id}/queue"))
            .await
    }

    pub async fn start_director(&self, board_id: i64) -> Result<DirectorStatus, String> {
        self.post_empty_json(&format!("/api/boards/{board_id}/director/start"))
            .await
    }

    pub async fn stop_director(
        &self,
        board_id: i64,
        pause: bool,
    ) -> Result<DirectorStatus, String> {
        let suffix = if pause { "?pause=true" } else { "" };
        self.post_empty_json(&format!("/api/boards/{board_id}/director/stop{suffix}"))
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
        let minimal: DirectorStatus = serde_json::from_str(r#"{"running":true,"paused":false}"#)
            .expect("parse minimal director status");
        assert!(minimal.running);
        assert!(!minimal.paused);
        assert_eq!(minimal.agent_label(), "agy");
        assert!(minimal.workers.is_empty());

        let blank_agent: DirectorStatus =
            serde_json::from_str(r#"{"running":false,"paused":true,"agent":"  "}"#)
                .expect("parse blank agent");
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
                "paused": false,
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
        assert_eq!(stalled.chip_css_class(), "queue-stalled-critical");

        let stalled_worker = QueueSummary {
            state: "stalled".to_string(),
            reason: "fix-auth waiting at prompt (3m)".to_string(),
            running_workers: 1,
            waiting_workers: 1,
            ready_count: 2,
            stalled_session: Some(QueueWorker {
                session_id: 5,
                ticket_id: 42,
                slug: "fix-auth".to_string(),
                title: "Fix auth".to_string(),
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
        assert_eq!(idle.chip_css_class(), "queue-idle");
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
}
