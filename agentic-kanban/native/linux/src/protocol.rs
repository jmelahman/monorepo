use serde::{Deserialize, Serialize};
use url::Url;

/// Builds a WebSocket URL (`ws://` or `wss://`) from a server HTTP base URL and path.
pub fn ws_url(server_base: &str, path: &str) -> Result<String, String> {
    let mut parsed = Url::parse(server_base).map_err(|e| format!("invalid server URL: {e}"))?;
    let ws_scheme = match parsed.scheme() {
        "http" => "ws",
        "https" => "wss",
        other => return Err(format!("unsupported scheme for websocket: {other}")),
    };
    parsed
        .set_scheme(ws_scheme)
        .map_err(|_| "failed to set websocket scheme".to_string())?;
    let clean_base = parsed.as_str().trim_end_matches('/');
    let clean_path = if path.starts_with('/') {
        path.to_string()
    } else {
        format!("/{path}")
    };
    Ok(format!("{clean_base}{clean_path}"))
}

/// Computes the `Origin` header required by the server's `CheckSameOrigin` WebSocket guard.
pub fn origin_header(server_base: &str) -> Result<String, String> {
    let parsed = Url::parse(server_base).map_err(|e| format!("invalid server URL: {e}"))?;
    let host = parsed
        .host_str()
        .ok_or_else(|| "server URL missing host".to_string())?;
    match parsed.port() {
        Some(port) => Ok(format!("{}://{host}:{port}", parsed.scheme())),
        None => Ok(format!("{}://{host}", parsed.scheme())),
    }
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq, Eq)]
pub struct PtyResizeMessage {
    #[serde(rename = "type")]
    pub kind: String,
    pub cols: u16,
    pub rows: u16,
}

/// Serializes a PTY resize control frame matching `internal/session/pty.go`.
pub fn resize_message(cols: u16, rows: u16) -> String {
    let msg = PtyResizeMessage {
        kind: "resize".to_string(),
        cols: cols.max(1),
        rows: rows.max(1),
    };
    serde_json::to_string(&msg)
        .unwrap_or_else(|_| r#"{"type":"resize","cols":80,"rows":24}"#.to_string())
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct SseMessage {
    pub event: String,
    pub data: String,
}

#[derive(Debug, Clone, Deserialize, PartialEq)]
pub struct BoardEventEnvelope {
    #[serde(rename = "type")]
    pub event_type: String,
    #[serde(default)]
    pub board_id: i64,
    #[serde(default)]
    pub data: serde_json::Value,
}

/// Incremental Server-Sent Events (SSE) parser.
#[derive(Debug, Default)]
pub struct SseParser {
    buf: String,
    current_event: String,
    current_data: Vec<String>,
}

impl SseParser {
    pub fn push_chunk(&mut self, chunk: &str) -> Vec<SseMessage> {
        self.buf.push_str(chunk);
        let mut out = Vec::new();
        while let Some(pos) = self.buf.find('\n') {
            let mut line = self.buf[..pos].to_string();
            self.buf.drain(..=pos);
            if line.ends_with('\r') {
                line.pop();
            }
            if line.is_empty() {
                if !self.current_data.is_empty() || !self.current_event.is_empty() {
                    let event = if self.current_event.is_empty() {
                        "message".to_string()
                    } else {
                        std::mem::take(&mut self.current_event)
                    };
                    let data = std::mem::take(&mut self.current_data).join("\n");
                    out.push(SseMessage { event, data });
                }
                continue;
            }
            if line.starts_with(':') {
                continue;
            }
            if let Some(rest) = line.strip_prefix("event:") {
                self.current_event = rest.trim().to_string();
            } else if let Some(rest) = line.strip_prefix("data:") {
                let val = rest.strip_prefix(' ').unwrap_or(rest);
                self.current_data.push(val.to_string());
            }
        }
        out
    }
}

/// Minimal board metadata trait/struct helpers for director & project grouping,
/// matching `web/src/components/studioHelpers.ts`.
pub trait BoardGrouping {
    fn id(&self) -> i64;
    fn name(&self) -> &str;
    fn repo_path(&self) -> &str;
    fn project_dir(&self) -> &str;
    fn staff(&self) -> &[String];
}

/// Returns the boards that run a director: each repo's root board, or each board
/// of a repo that has no root board.
pub fn director_boards<T: BoardGrouping + Clone>(boards: &[T]) -> Vec<T> {
    let with_repo: Vec<&T> = boards
        .iter()
        .filter(|b| !b.repo_path().is_empty())
        .collect();
    with_repo
        .iter()
        .filter(|b| {
            b.project_dir().is_empty()
                || !with_repo
                    .iter()
                    .any(|o| o.repo_path() == b.repo_path() && o.project_dir().is_empty())
        })
        .map(|b| (*b).clone())
        .collect()
}

/// Picks the director board automatically: a repo-root board, else the first board.
pub fn pick_director_board<T: BoardGrouping + Clone>(directors: &[T]) -> Option<T> {
    directors
        .iter()
        .find(|b| b.project_dir().is_empty())
        .or_else(|| directors.first())
        .cloned()
}

/// Returns the boards shown in the overview for the active director:
/// its child project boards when the director is a monorepo root with project sub-boards,
/// or all boards in its repo / all boards.
pub fn project_boards_for<T: BoardGrouping + Clone>(boards: &[T], director: Option<&T>) -> Vec<T> {
    if let Some(dir) = director {
        if dir.project_dir().is_empty() && !dir.repo_path().is_empty() {
            let in_repo: Vec<T> = boards
                .iter()
                .filter(|b| b.repo_path() == dir.repo_path())
                .cloned()
                .collect();
            let children: Vec<T> = in_repo
                .iter()
                .filter(|b| !b.project_dir().is_empty())
                .cloned()
                .collect();
            if !children.is_empty() {
                return children;
            }
            if !in_repo.is_empty() {
                return in_repo;
            }
        }
    }
    boards.to_vec()
}

pub fn project_label<T: BoardGrouping>(board: &T, director: Option<&T>) -> String {
    if let Some(dir) = director {
        if dir.project_dir().is_empty() && !board.project_dir().is_empty() {
            return board.project_dir().to_string();
        }
    }
    board.name().to_string()
}

/// Returns the board whose staff agents are reachable for the active project.
/// A selected project uses its own staff even when the repo-root director has
/// none; without a project filter, fall back to the director's staff, then to
/// the first project that configures staff. Director routing stays on the
/// director board and is deliberately not changed here.
pub fn staff_board<T: BoardGrouping + Clone>(
    boards: &[T],
    director: Option<&T>,
    selected_project: Option<i64>,
) -> Option<T> {
    if let Some(id) = selected_project {
        return boards
            .iter()
            .find(|b| b.id() == id)
            .cloned()
            .or_else(|| director.cloned());
    }
    if let Some(dir) = director.filter(|b| !b.staff().is_empty()) {
        return Some(dir.clone());
    }
    project_boards_for(boards, director)
        .into_iter()
        .find(|b| !b.staff().is_empty())
        .or_else(|| director.cloned())
        .or_else(|| boards.first().cloned())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn ws_url_converts_scheme_and_joins_path() {
        assert_eq!(
            ws_url("http://127.0.0.1:7474", "/ws/boards/3/director").unwrap(),
            "ws://127.0.0.1:7474/ws/boards/3/director"
        );
        assert_eq!(
            ws_url(
                "https://amber.snapper-pride.ts.net:8443/",
                "ws/sessions/9/pty"
            )
            .unwrap(),
            "wss://amber.snapper-pride.ts.net:8443/ws/sessions/9/pty"
        );
    }

    #[test]
    fn origin_header_matches_server_host_and_port() {
        assert_eq!(
            origin_header("http://127.0.0.1:7474/some/path").unwrap(),
            "http://127.0.0.1:7474"
        );
        assert_eq!(
            origin_header("https://amber.snapper-pride.ts.net:8443").unwrap(),
            "https://amber.snapper-pride.ts.net:8443"
        );
        assert_eq!(
            origin_header("https://kanban.example.com").unwrap(),
            "https://kanban.example.com"
        );
    }

    #[test]
    fn resize_message_formats_json_and_clamps_minimum() {
        assert_eq!(
            resize_message(120, 40),
            r#"{"type":"resize","cols":120,"rows":40}"#
        );
        assert_eq!(
            resize_message(0, 0),
            r#"{"type":"resize","cols":1,"rows":1}"#
        );
    }

    #[test]
    fn sse_parser_handles_split_chunks_and_events() {
        let mut parser = SseParser::default();
        assert!(parser.push_chunk("event: ready\n").is_empty());
        let msgs = parser.push_chunk("data: {}\n\nevent: ticket_updated\ndata: {\"type\":\"ticket_updated\",\"board_id\":7,\"data\":{}}\n\n");
        assert_eq!(msgs.len(), 2);
        assert_eq!(msgs[0].event, "ready");
        assert_eq!(msgs[0].data, "{}");
        assert_eq!(msgs[1].event, "ticket_updated");
        let env: BoardEventEnvelope = serde_json::from_str(&msgs[1].data).unwrap();
        assert_eq!(env.event_type, "ticket_updated");
        assert_eq!(env.board_id, 7);
    }

    #[derive(Clone, Debug)]
    struct TestBoard {
        id: i64,
        name: String,
        repo_path: String,
        project_dir: String,
        staff: Vec<String>,
    }

    impl BoardGrouping for TestBoard {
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
        fn staff(&self) -> &[String] {
            &self.staff
        }
    }

    #[test]
    fn board_grouping_matches_studio_helpers() {
        let boards = vec![
            TestBoard {
                id: 1,
                name: "Monorepo".into(),
                repo_path: "/repo".into(),
                project_dir: "".into(),
                staff: Vec::new(),
            },
            TestBoard {
                id: 2,
                name: "Kanban".into(),
                repo_path: "/repo".into(),
                project_dir: "agentic-kanban".into(),
                staff: Vec::new(),
            },
            TestBoard {
                id: 3,
                name: "Veloverse".into(),
                repo_path: "/repo".into(),
                project_dir: "veloverse".into(),
                staff: Vec::new(),
            },
        ];
        let dirs = director_boards(&boards);
        assert_eq!(dirs.len(), 1);
        assert_eq!(dirs[0].id, 1);

        let picked = pick_director_board(&dirs).unwrap();
        assert_eq!(picked.id, 1);

        let projects = project_boards_for(&boards, Some(&picked));
        assert_eq!(projects.len(), 2);
        assert_eq!(project_label(&projects[0], Some(&picked)), "agentic-kanban");
    }

    #[test]
    fn staff_board_follows_selected_project_and_keeps_director_separate() {
        let root = TestBoard {
            id: 27,
            name: "Monorepo".into(),
            repo_path: "/repo".into(),
            project_dir: "".into(),
            staff: Vec::new(),
        };
        let project = TestBoard {
            id: 30,
            name: "Kanban".into(),
            repo_path: "/repo".into(),
            project_dir: "agentic-kanban".into(),
            staff: vec!["researcher".into(), "scout".into(), "sre".into()],
        };
        let bare = TestBoard {
            id: 31,
            name: "Bare".into(),
            repo_path: "/repo".into(),
            project_dir: "bare".into(),
            staff: Vec::new(),
        };
        let boards = vec![root.clone(), project.clone(), bare.clone()];

        let selected = staff_board(&boards, Some(&root), Some(30)).unwrap();
        assert_eq!(selected.id, 30);
        assert_eq!(selected.staff.len(), 3);
        // Director selection keeps using the repo-root board.
        let dirs = director_boards(&boards);
        let picked = pick_director_board(&dirs).unwrap();
        assert_eq!(picked.id, 27);

        // All projects with no root staff still reach the project's staff.
        let all = staff_board(&boards, Some(&root), None).unwrap();
        assert_eq!(all.id, 30);

        // An explicitly selected project without staff does not borrow root/other staff.
        let bare_selected = staff_board(&boards, Some(&root), Some(31)).unwrap();
        assert_eq!(bare_selected.id, 31);
        assert!(bare_selected.staff.is_empty());
    }
}
