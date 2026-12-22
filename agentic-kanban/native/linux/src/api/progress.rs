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
}
