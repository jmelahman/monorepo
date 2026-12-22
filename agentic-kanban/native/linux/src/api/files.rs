use serde::Deserialize;

#[derive(Debug, Clone, Deserialize, PartialEq, Eq)]
pub struct InboxItem {
    /// A slug is only unique within a board, so the two name the ticket.
    pub board_id: i64,
    /// The server-built label naming the board in the inbox.
    #[serde(default)]
    pub project_label: String,
    pub slug: String,
    pub title: String,
    pub question: String,
    #[serde(default)]
    pub options: Vec<String>,
    #[serde(default)]
    pub recommended: Option<String>,
    /// When it was asked, which tells a re-asked question from the last one.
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

pub fn attachment_path(board_id: i64, slug: &str, index: usize) -> String {
    let encoded: String = url::form_urlencoded::byte_serialize(slug.as_bytes()).collect();
    format!("/api/boards/{board_id}/files/{encoded}/attachments/{index}")
}
