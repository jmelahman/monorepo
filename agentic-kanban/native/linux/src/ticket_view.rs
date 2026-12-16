//! Pure helpers for the ticket pane: what its header, Agent line and Info
//! tab say, kept apart from GTK so they can be unit tested.

use crate::api::{FileAttachment, FileNote};

/// Session statuses whose sandbox is up, so its agent and shell sockets can
/// be attached to.
pub fn session_is_live(status: &str) -> bool {
    matches!(status, "working" | "idle" | "awaiting_perm")
}

/// The mono tag above the ticket title: `project · lane · column`, leaving
/// out any part that is empty.
pub fn header_tag(project: &str, lane: &str, column: &str) -> String {
    [project, lane, column]
        .iter()
        .map(|s| s.trim())
        .filter(|s| !s.is_empty())
        .collect::<Vec<_>>()
        .join(" · ")
}

/// The line above the Agent terminal: `driver · worktree`.
pub fn agent_line(driver: Option<&str>, worktree: &str) -> String {
    let driver = driver
        .map(str::trim)
        .filter(|s| !s.is_empty())
        .unwrap_or("agent");
    let worktree = worktree.trim();
    if worktree.is_empty() {
        driver.to_string()
    } else {
        format!("{driver} · {}", tilde_home(worktree))
    }
}

fn tilde_home(path: &str) -> String {
    match std::env::var("HOME") {
        Ok(home) if !home.is_empty() && home != "/" => match path.strip_prefix(&home) {
            Some(rest) if rest.is_empty() || rest.starts_with('/') => format!("~{rest}"),
            _ => path.to_string(),
        },
        _ => path.to_string(),
    }
}

/// The Info tab's Status: an open question first, then what the agent is
/// doing, then the column.
pub fn status_text(question: Option<&str>, session_status: Option<&str>, column: &str) -> String {
    if let Some(q) = question.map(str::trim).filter(|q| !q.is_empty()) {
        return format!("Waiting on you: {q}");
    }
    let agent = match session_status.unwrap_or("") {
        "working" => "Agent working",
        "awaiting_perm" => "Agent waiting for permission",
        "idle" => "Agent idle",
        "" => "No session",
        _ => "No agent running",
    };
    let column = column.trim();
    if column.is_empty() {
        agent.to_string()
    } else {
        format!("{agent} · {column}")
    }
}

/// The Info tab's What changed: the latest `n` notes, newest first.
pub fn latest_notes(notes: &[FileNote], n: usize) -> Vec<&FileNote> {
    notes
        .iter()
        .rev()
        .filter(|note| !note.text.trim().is_empty())
        .take(n)
        .collect()
}

/// Shortens a note's RFC 3339 timestamp to `YYYY-MM-DD HH:MM`.
pub fn short_time(at: &str) -> String {
    let at = at.trim();
    if at.len() >= 16 && at.as_bytes().get(10) == Some(&b'T') {
        format!("{} {}", &at[..10], &at[11..16])
    } else {
        at.to_string()
    }
}

/// One still: its attachment index (for the attachments route) and label.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Still {
    pub index: usize,
    pub label: String,
}

/// The two stills the Info tab flips between: B is the latest, A the one
/// before it (the previous group's latest, or the same group's second).
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct StillPair {
    pub a: Option<Still>,
    pub b: Option<Still>,
}

fn is_still(att: &FileAttachment) -> bool {
    let kind = att.kind.trim();
    if !(kind.is_empty() || kind.eq_ignore_ascii_case("still")) {
        return false;
    }
    let lower = att.path.to_ascii_lowercase();
    [".png", ".jpg", ".jpeg", ".webp", ".gif"]
        .iter()
        .any(|ext| lower.ends_with(ext))
}

fn still_label(att: &FileAttachment) -> String {
    let caption = att.caption.trim();
    let name = if caption.is_empty() {
        att.path.rsplit(['/', '\\']).next().unwrap_or(&att.path)
    } else {
        caption
    };
    let group = att.group.trim();
    if group.is_empty() || group == name {
        name.to_string()
    } else {
        format!("{group} · {name}")
    }
}

/// Picks the A/B stills like the web client's StillsSection: stills are
/// grouped by `group`, groups ordered by their newest still. Attachments
/// are appended as they are added, so a higher index is newer.
pub fn pick_stills(attachments: &[FileAttachment]) -> StillPair {
    // (group, newest-first indices), ordered by first appearance.
    let mut groups: Vec<(&str, Vec<usize>)> = Vec::new();
    for (i, att) in attachments.iter().enumerate() {
        if !is_still(att) {
            continue;
        }
        let g = att.group.trim();
        match groups.iter_mut().find(|(name, _)| *name == g) {
            Some((_, items)) => items.insert(0, i),
            None => groups.push((g, vec![i])),
        }
    }
    groups.sort_by_key(|(_, items)| std::cmp::Reverse(items[0]));
    let mk = |i: usize| Still {
        index: i,
        label: still_label(&attachments[i]),
    };
    let b = groups.first().map(|(_, items)| items[0]);
    let a = groups
        .get(1)
        .map(|(_, items)| items[0])
        .or_else(|| groups.first().and_then(|(_, items)| items.get(1).copied()));
    StillPair {
        a: a.map(mk),
        b: b.map(mk),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn att(path: &str, kind: &str, group: &str, caption: &str) -> FileAttachment {
        FileAttachment {
            path: path.into(),
            kind: kind.into(),
            caption: caption.into(),
            group: group.into(),
            added: String::new(),
        }
    }

    fn note(at: &str, text: &str) -> FileNote {
        FileNote {
            at: at.into(),
            author: "worker".into(),
            text: text.into(),
        }
    }

    #[test]
    fn header_tag_skips_empty_parts() {
        assert_eq!(
            header_tag("agentic-kanban", "Studio", "Doing"),
            "agentic-kanban · Studio · Doing"
        );
        assert_eq!(header_tag("veloverse", "", "Review"), "veloverse · Review");
    }

    #[test]
    fn agent_line_names_driver_and_worktree() {
        assert_eq!(
            agent_line(Some("claude"), "/srv/wt/x"),
            "claude · /srv/wt/x"
        );
        assert_eq!(agent_line(None, ""), "agent");
        assert_eq!(agent_line(Some("  "), "/srv/wt/y"), "agent · /srv/wt/y");
    }

    #[test]
    fn status_puts_open_question_first() {
        assert_eq!(
            status_text(Some("Pick A or B?"), Some("working"), "Doing"),
            "Waiting on you: Pick A or B?"
        );
        assert_eq!(
            status_text(None, Some("working"), "Doing"),
            "Agent working · Doing"
        );
        assert_eq!(
            status_text(None, Some("stopped"), "Done"),
            "No agent running · Done"
        );
        assert_eq!(status_text(Some(" "), None, ""), "No session");
    }

    #[test]
    fn latest_notes_are_newest_first_and_skip_blank() {
        let notes = vec![note("1", "first"), note("2", "second"), note("3", " ")];
        let got: Vec<&str> = latest_notes(&notes, 2)
            .iter()
            .map(|n| n.text.as_str())
            .collect();
        assert_eq!(got, vec!["second", "first"]);
    }

    #[test]
    fn short_time_trims_rfc3339() {
        assert_eq!(short_time("2026-12-16T02:17:44.1Z"), "2026-12-16 02:17");
        assert_eq!(short_time("yesterday"), "yesterday");
    }

    #[test]
    fn pick_stills_pairs_latest_group_with_previous() {
        let atts = vec![
            att("/s/a1.png", "still", "rust", ""),
            att("/s/log.txt", "log", "", ""),
            att("/s/b1.png", "still", "fog", "Fog bank"),
            att("/s/clip.png", "video", "", ""),
        ];
        let pair = pick_stills(&atts);
        assert_eq!(
            pair.b,
            Some(Still {
                index: 2,
                label: "fog · Fog bank".into()
            })
        );
        assert_eq!(
            pair.a,
            Some(Still {
                index: 0,
                label: "rust · a1.png".into()
            })
        );
    }

    #[test]
    fn pick_stills_uses_one_groups_last_two() {
        let atts = vec![
            att("/s/one.jpg", "", "", ""),
            att("/s/two.webp", "", "", ""),
        ];
        let pair = pick_stills(&atts);
        assert_eq!(pair.b.map(|s| s.index), Some(1));
        assert_eq!(pair.a.map(|s| s.index), Some(0));
    }

    #[test]
    fn pick_stills_empty_without_images() {
        let atts = vec![att("/s/notes.md", "", "", "")];
        assert_eq!(pick_stills(&atts), StillPair::default());
    }

    #[test]
    fn only_live_sessions_attach() {
        assert!(session_is_live("idle"));
        assert!(!session_is_live("stopped"));
        assert!(!session_is_live(""));
    }
}
