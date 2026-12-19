use serde::Deserialize;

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
