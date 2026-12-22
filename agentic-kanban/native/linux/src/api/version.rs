use serde::Deserialize;

/// The HTTP API version this app was built for. Bump it with `APIVersion` in
/// `internal/api/apiversion.go`; a Go test fails until they agree. See
/// `docs/guide/api-versions.md`.
pub const API_VERSION: u32 = 11;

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
