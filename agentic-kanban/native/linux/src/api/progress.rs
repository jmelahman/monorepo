use serde::Deserialize;

#[derive(Debug, Clone, Deserialize, PartialEq, Eq, Hash)]
pub struct ProgressStill {
    pub slug: String,
    pub title: String,
    pub index: usize,
    pub caption: String,
    #[serde(default)]
    pub group: String,
    #[serde(default)]
    pub added: String,
    #[serde(default)]
    pub width: Option<u32>,
    #[serde(default)]
    pub height: Option<u32>,
    #[serde(default)]
    pub hash: String,
    #[serde(default)]
    pub media: String,
}

impl ProgressStill {
    pub fn is_video(&self) -> bool {
        self.media == "video"
    }
}
