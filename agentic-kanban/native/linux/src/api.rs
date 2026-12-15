use crate::protocol::{BoardEventEnvelope, BoardGrouping, SseParser};
use futures_util::StreamExt;
use serde::{Deserialize, Serialize};
use std::time::Duration;
use tokio::sync::mpsc;

#[derive(Debug, Clone, Deserialize)]
pub struct Board {
    pub id: i64,
    pub name: String,
    #[serde(default)]
    pub slug: String,
    #[serde(default)]
    pub repo_path: String,
    #[serde(default)]
    pub mount_path: String,
    #[serde(default)]
    pub project_dir: String,
    #[serde(default)]
    pub base_branch: String,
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
    pub board_id: i64,
    pub name: String,
    #[serde(default)]
    pub position: i64,
}

#[derive(Debug, Clone, Deserialize)]
pub struct Ticket {
    pub id: i64,
    pub board_id: i64,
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
    pub harness: Option<String>,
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
}

#[derive(Debug, Clone, Deserialize)]
pub struct DirectorStatus {
    pub board_id: i64,
    #[serde(default)]
    pub enabled: bool,
    #[serde(default)]
    pub paused: bool,
    #[serde(default)]
    pub running: bool,
    #[serde(default)]
    pub agent: Option<String>,
    #[serde(default)]
    pub brief: bool,
    #[serde(default)]
    pub workers: Vec<DirectorWorker>,
    #[serde(default)]
    pub jobs: Vec<DirectorJob>,
}

#[derive(Debug, Clone, Deserialize)]
pub struct DirectorWorker {
    pub session_id: i64,
    #[serde(default)]
    pub slug: String,
    #[serde(default)]
    pub title: String,
    #[serde(default)]
    pub status: String,
}

#[derive(Debug, Clone, Deserialize)]
pub struct DirectorJob {
    pub id: i64,
    #[serde(default)]
    pub name: Option<String>,
    #[serde(default)]
    pub command: String,
    #[serde(default)]
    pub state: String,
}

#[derive(Debug, Clone, Deserialize)]
pub struct InboxItem {
    pub slug: String,
    pub title: String,
    #[serde(default)]
    pub column: String,
    pub question: String,
    #[serde(default)]
    pub options: Vec<String>,
    #[serde(default)]
    pub recommended: Option<String>,
    #[serde(default)]
    pub asked: String,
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

#[derive(Debug, Clone, Deserialize)]
pub struct FileTicket {
    pub slug: String,
    #[serde(default)]
    pub title: String,
    #[serde(default)]
    pub column: String,
    #[serde(default)]
    pub body: Option<String>,
    #[serde(default)]
    pub notes: Vec<FileNote>,
}

#[derive(Debug, Clone)]
pub enum SseNotification {
    Connected,
    Event(BoardEventEnvelope),
    Disconnected(String),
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

    pub async fn list_boards(&self) -> Result<Vec<Board>, String> {
        self.get_json("/api/boards").await
    }

    pub async fn board_state(&self, board_id: i64) -> Result<BoardState, String> {
        self.get_json(&format!("/api/boards/{board_id}/state")).await
    }

    pub async fn director_status(&self, board_id: i64) -> Result<DirectorStatus, String> {
        self.get_json(&format!("/api/boards/{board_id}/director"))
            .await
    }

    pub async fn start_director(&self, board_id: i64) -> Result<DirectorStatus, String> {
        self.post_empty_json(&format!("/api/boards/{board_id}/director/start"))
            .await
    }

    pub async fn stop_director(&self, board_id: i64, pause: bool) -> Result<DirectorStatus, String> {
        let suffix = if pause { "?pause=true" } else { "" };
        self.post_empty_json(&format!("/api/boards/{board_id}/director/stop{suffix}"))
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

    pub async fn ensure_session(&self, ticket_id: i64) -> Result<Session, String> {
        self.post_empty_json(&format!("/api/tickets/{ticket_id}/session"))
            .await
    }

    pub async fn start_session(&self, session_id: i64) -> Result<Session, String> {
        self.post_empty_json(&format!("/api/sessions/{session_id}/start"))
            .await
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

    async fn parse_json<T: for<'de> Deserialize<'de>>(resp: reqwest::Response) -> Result<T, String> {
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
        Err(e) => {
            let _ = tx.send(SseNotification::Disconnected(format!("http client: {e}")));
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
                        Err(e) => {
                            let _ = tx.send(SseNotification::Disconnected(e.to_string()));
                            break;
                        }
                    }
                }
            }
            Ok(resp) => {
                let _ = tx.send(SseNotification::Disconnected(format!(
                    "SSE HTTP {}",
                    resp.status()
                )));
            }
            Err(e) => {
                let _ = tx.send(SseNotification::Disconnected(e.to_string()));
            }
        }

        if tx.is_closed() {
            return;
        }
        tokio::time::sleep(Duration::from_secs(2)).await;
    }
}
