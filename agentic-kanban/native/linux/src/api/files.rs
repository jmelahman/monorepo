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

/// Fixed server-side thumbnail width buckets (matches `internal/api/thumbs.go`).
pub const THUMB_WIDTHS: [u32; 5] = [160, 320, 640, 960, 1280];

/// Picks the smallest fixed server width bucket covering `needed_px`.
pub fn thumb_bucket(needed_px: u32) -> u32 {
    for &w in &THUMB_WIDTHS {
        if needed_px <= w {
            return w;
        }
    }
    THUMB_WIDTHS[THUMB_WIDTHS.len() - 1]
}

/// Attachment path with optional content hash (`?v=`) for immutable caching.
pub fn attachment_versioned_path(board_id: i64, slug: &str, index: usize, hash: &str) -> String {
    let base = attachment_path(board_id, slug, index);
    if hash.is_empty() {
        base
    } else {
        let encoded: String = url::form_urlencoded::byte_serialize(hash.as_bytes()).collect();
        format!("{base}?v={encoded}")
    }
}

/// Downscaled attachment thumbnail path (`?w=<bucket>[&v=<hash>]`).
pub fn attachment_thumb_path(
    board_id: i64,
    slug: &str,
    index: usize,
    needed_px: u32,
    hash: &str,
) -> String {
    let base = attachment_path(board_id, slug, index);
    let w = thumb_bucket(needed_px.max(1));
    if hash.is_empty() {
        format!("{base}?w={w}")
    } else {
        let encoded: String = url::form_urlencoded::byte_serialize(hash.as_bytes()).collect();
        format!("{base}?w={w}&v={encoded}")
    }
}
