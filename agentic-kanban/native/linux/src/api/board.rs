use crate::protocol::BoardGrouping;
use serde::Deserialize;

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

#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct TicketWorkerProgress {
    #[serde(default)]
    pub session_id: i64,
    #[serde(default)]
    pub status: String,
    #[serde(default)]
    pub activity: String,
    #[serde(default)]
    pub harness: String,
    #[serde(default)]
    pub model: String,
    #[serde(default)]
    pub started_at: Option<i64>,
    #[serde(default)]
    pub last_output_at: Option<i64>,
    #[serde(default)]
    pub idle_seconds: Option<i64>,
    #[serde(default)]
    pub limited_until: Option<i64>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct TicketWait {
    #[serde(default)]
    pub kind: String,
    #[serde(default)]
    pub since: Option<i64>,
    #[serde(default)]
    pub until: Option<i64>,
    #[serde(default)]
    pub round: Option<i64>,
    #[serde(default)]
    pub reason: String,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
pub struct TicketProgress {
    #[serde(default)]
    pub doing_since: i64,
    #[serde(default)]
    pub review_round: i64,
    #[serde(default)]
    pub worker: Option<TicketWorkerProgress>,
    #[serde(default)]
    pub wait: Option<TicketWait>,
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
    #[serde(default)]
    pub progress: Option<TicketProgress>,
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
    pub model: Option<String>,
    #[serde(default)]
    pub started_at: Option<i64>,
    #[serde(default)]
    pub pr_number: Option<i64>,
    /// How the session's agent exited on its own; unset while one runs or
    /// when the server closed it. Non-zero is a crash.
    #[serde(default)]
    pub agent_exit_code: Option<i64>,
    #[serde(default)]
    pub worktree_cleaned_at: Option<i64>,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq, Eq)]
#[serde(default)]
pub struct WorkerModels {
    pub harness: String,
    pub requested_model: Option<String>,
    pub observed_models: Vec<String>,
}

impl WorkerModels {
    pub fn observed_text(&self) -> String {
        match self.observed_models.len() {
            0 => "Not observed".into(),
            1 => self.observed_models[0].clone(),
            _ => format!("{} (mixed)", self.observed_models.join(", ")),
        }
    }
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
