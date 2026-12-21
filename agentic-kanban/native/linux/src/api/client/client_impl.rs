use crate::api::*;
use serde::{Deserialize, Serialize};
use std::time::Duration;

/// Builds the JSON payload for `POST /api/boards/{id}/tickets`, omitting an
/// empty description.
pub fn create_ticket_payload(column_id: i64, title: &str, body: &str) -> serde_json::Value {
    let mut payload = serde_json::json!({
        "column_id": column_id,
        "title": title,
    });
    let body = body.trim();
    if !body.is_empty() {
        payload["body"] = serde_json::Value::String(body.to_string());
    }
    payload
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
            report_gate: super::report::new_report_gate(),
        })
    }

    pub fn base_url(&self) -> &str {
        &self.base_url
    }

    pub(super) fn url(&self, path: &str) -> String {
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
        body: &str,
    ) -> Result<Ticket, String> {
        self.send_json(
            reqwest::Method::POST,
            &format!("/api/boards/{board_id}/tickets"),
            &create_ticket_payload(column_id, title, body),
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

    pub async fn worker_models(&self, session_id: i64) -> Result<WorkerModels, String> {
        self.get_json(&format!("/api/sessions/{session_id}/worker-models"))
            .await
    }

    pub async fn usage(&self) -> Result<UsageResponse, String> {
        self.get_json("/api/usage").await
    }

    /// Fetches `GET /api/insights?hours=N`, scoped to the given board IDs.
    /// An empty slice asks for the server-wide report. `None` means the server
    /// is still preparing the first report for this scope and window.
    pub async fn insights(
        &self,
        board_ids: &[i64],
        hours: i64,
    ) -> Result<Option<InsightsResponse>, String> {
        let mut path = format!("/api/insights?hours={hours}");
        match board_ids {
            [] => {}
            [id] => path.push_str(&format!("&board_id={id}")),
            ids => {
                let list = ids.iter().map(i64::to_string).collect::<Vec<_>>().join(",");
                path.push_str(&format!("&board_ids={list}"));
            }
        }
        let resp = self
            .http
            .get(self.url(&path))
            .send()
            .await
            .map_err(|e| format!("GET {path}: {e}"))?;
        let status = resp.status();
        let text = resp.text().await.map_err(|e| format!("read body: {e}"))?;
        parse_insights(status.as_u16(), &text)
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

    /// Answers a ticket's question. False means the answer was saved but no
    /// director was told.
    pub async fn answer_question(
        &self,
        board_id: i64,
        slug: &str,
        text: &str,
    ) -> Result<bool, String> {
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
            #[derive(Deserialize)]
            struct Answer {
                director_notified: Option<bool>,
            }
            let saved: Answer = Self::parse_json(resp).await?;
            Ok(saved.director_notified != Some(false))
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

    /// Removes a ticket's attachment `n` and the server's stored copy of its
    /// file: `DELETE /api/boards/{id}/files/{slug}/attachments/{n}`.
    pub async fn delete_attachment(
        &self,
        board_id: i64,
        slug: &str,
        n: usize,
    ) -> Result<FileTicket, String> {
        let path = attachment_path(board_id, slug, n);
        let resp = self
            .http
            .delete(self.url(&path))
            .send()
            .await
            .map_err(|e| format!("DELETE {path}: {e}"))?;
        Self::parse_json(resp).await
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
