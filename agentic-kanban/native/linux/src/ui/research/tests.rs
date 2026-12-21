use super::*;

#[test]
fn research_reports_are_sorted_newest_first_with_slug_tie_break() {
    let summary = |slug: &str, updated_at: &str| ResearchReportSummary {
        slug: slug.into(),
        title: slug.into(),
        updated_at: updated_at.into(),
        bytes: 0,
    };
    let mut reports = vec![
        summary("b", "2026-12-10T10:00:00Z"),
        summary("old", "2026-12-01T10:00:00Z"),
        summary("a", "2026-12-18T10:00:00Z"),
        summary("c", "2026-12-10T10:00:00Z"),
    ];
    super::report::sort_reports_newest_first(&mut reports);
    assert_eq!(
        reports.iter().map(|r| r.slug.as_str()).collect::<Vec<_>>(),
        ["a", "b", "c", "old"]
    );
}

#[test]
fn research_reports_order_fractional_seconds_within_one_second() {
    let summary = |slug: &str, updated_at: &str| ResearchReportSummary {
        slug: slug.into(),
        title: slug.into(),
        updated_at: updated_at.into(),
        bytes: 0,
    };
    let mut reports = vec![
        summary("early", "2026-12-18T10:00:00.100Z"),
        summary("late", "2026-12-18T10:00:00.900Z"),
        summary("whole", "2026-12-18T10:00:00Z"),
    ];
    super::report::sort_reports_newest_first(&mut reports);
    assert_eq!(
        reports.iter().map(|r| r.slug.as_str()).collect::<Vec<_>>(),
        ["late", "early", "whole"]
    );
}

#[test]
fn report_load_new_list_does_not_relabel_cached_text() {
    let active = BoardResearch {
        board_id: 42,
        board_label: "B".into(),
        summary: ResearchReportSummary {
            slug: "topic".into(),
            title: "New".into(),
            updated_at: "2026-12-18".into(),
            bytes: 999,
        },
    };
    let old = crate::api::ResearchReport {
        markdown: "old".into(),
        updated_at: "2026-12-01".into(),
        ..Default::default()
    };
    assert_eq!(
        document_header(&active, Some(&old)),
        ("topic", format_research_meta("B", "2026-12-01", 3))
    );
}

fn plain(text: &str) -> Vec<InlineSpan> {
    if text.is_empty() {
        Vec::new()
    } else {
        vec![InlineSpan::Text(text.to_string())]
    }
}

#[test]
fn strip_title_line_and_meta_formatting() {
    assert_eq!(
        strip_title_line("# Rendering approach\r\n\r\n## Question\r\nWhy?\r\n"),
        "## Question\r\nWhy?\r\n"
    );
    assert_eq!(strip_title_line("Only a title"), "");
    assert_eq!(strip_title_line("\u{feff}# Title\nBody"), "Body");
    assert_eq!(
        format_research_meta("veloverse", "2026-12-17T10:00:00Z", 2048),
        "veloverse · updated Dec 17, 2026 · 2048 bytes"
    );
    assert_eq!(format_research_meta("", "bad-date", 0), "");
    assert_eq!(
        format_research_meta("agentic-kanban", "2026-01-05", 10),
        "agentic-kanban · updated Jan 5, 2026 · 10 bytes"
    );
}

#[test]
fn parses_headings_paragraphs_and_lists() {
    let blocks = parse_markdown(
        "## Question\nWhich renderer?\n\nFirst line\nsecond line\n\n- one\n  - nested\n1. ordered\n2. second\n",
    );
    assert_eq!(
        blocks,
        vec![
            MarkdownBlock::Heading {
                level: 2,
                text: plain("Question")
            },
            MarkdownBlock::Paragraph(plain("Which renderer?")),
            MarkdownBlock::Paragraph(plain("First line second line")),
            MarkdownBlock::ListItem {
                indent: 0,
                marker: "-".to_string(),
                text: plain("one")
            },
            MarkdownBlock::ListItem {
                indent: 2,
                marker: "-".to_string(),
                text: plain("nested")
            },
            MarkdownBlock::ListItem {
                indent: 0,
                marker: "1.".to_string(),
                text: plain("ordered")
            },
            MarkdownBlock::ListItem {
                indent: 0,
                marker: "2.".to_string(),
                text: plain("second")
            },
        ]
    );
}

#[test]
fn parses_code_fences_quotes_and_rules() {
    let blocks = parse_markdown(
        "```rust\nfn main() {\n    ## not a heading\n}\n```\n\n> quoted\n> more\n\n---\n~~~\nunclosed\n",
    );
    assert_eq!(
        blocks,
        vec![
            MarkdownBlock::Code("fn main() {\n    ## not a heading\n}".to_string()),
            MarkdownBlock::Quote(plain("quoted")),
            MarkdownBlock::Quote(plain("more")),
            MarkdownBlock::Rule,
            MarkdownBlock::Code("unclosed".to_string()),
        ]
    );
}

#[test]
fn heading_needs_space_and_inline_code_becomes_a_span() {
    let blocks = parse_markdown("#hashtag\n***\n####### too deep\nplain `code`");
    assert_eq!(
        blocks,
        vec![
            MarkdownBlock::Paragraph(plain("#hashtag")),
            MarkdownBlock::Rule,
            MarkdownBlock::Paragraph(vec![
                InlineSpan::Text("####### too deep plain ".to_string()),
                InlineSpan::Code("code".to_string()),
            ]),
        ]
    );
}

#[test]
fn inline_tokenizer_handles_code_spans_and_escapes() {
    assert_eq!(
        parse_inline_spans("plain `code` end"),
        vec![
            InlineSpan::Text("plain ".to_string()),
            InlineSpan::Code("code".to_string()),
            InlineSpan::Text(" end".to_string()),
        ]
    );
    assert_eq!(
        parse_inline_spans("``a ` b``"),
        vec![InlineSpan::Code("a ` b".to_string())]
    );
    assert_eq!(
        parse_inline_spans("a ` spaced ` b"),
        vec![
            InlineSpan::Text("a ".to_string()),
            InlineSpan::Code("spaced".to_string()),
            InlineSpan::Text(" b".to_string()),
        ]
    );
    assert_eq!(
        parse_inline_spans("escaped \\`tick\\`"),
        vec![InlineSpan::Text("escaped `tick`".to_string())]
    );
    assert_eq!(
        parse_inline_spans("unmatched `tick"),
        vec![InlineSpan::Text("unmatched `tick".to_string())]
    );
    assert_eq!(parse_inline_spans(""), Vec::new());
    assert_eq!(
        parse_inline_spans("`<b>`"),
        vec![InlineSpan::Code("<b>".to_string())]
    );
}

#[test]
fn markup_escapes_text_and_inline_code() {
    assert_eq!(
        escape_pango_markup("a < b & c > \"d\""),
        "a &lt; b &amp; c &gt; &quot;d&quot;"
    );
    let spans = parse_inline_spans("a < b & `x < y`");
    assert_eq!(
        inline_spans_markup(&spans),
        "a &lt; b &amp; <span font_family=\"monospace\" foreground=\"#e4e4e7\" background=\"#161616\">x &lt; y</span>"
    );
    let unmatched = parse_inline_spans("a ` b < c");
    assert_eq!(inline_spans_markup(&unmatched), "a ` b &lt; c");
}

#[test]
fn parses_gfm_pipe_tables_with_alignment_and_ragged_rows() {
    let blocks = parse_markdown(
        "| Name | Code | Notes |\n| :--- | :---: | ---: |\n| alpha | `a | b` | x \\| y |\n| beta |\n| gamma | `d` | e | extra |\n",
    );
    assert_eq!(
        blocks,
        vec![MarkdownBlock::Table {
            alignments: vec![Align::Left, Align::Center, Align::Right],
            headers: vec![plain("Name"), plain("Code"), plain("Notes")],
            rows: vec![
                vec![
                    plain("alpha"),
                    vec![InlineSpan::Code("a | b".to_string())],
                    plain("x | y"),
                ],
                vec![plain("beta"), Vec::new(), Vec::new()],
                vec![
                    plain("gamma"),
                    vec![InlineSpan::Code("d".to_string())],
                    plain("e"),
                ],
            ],
        }]
    );
}

#[test]
fn parses_table_alignments_and_rejects_malformed_delimiters() {
    assert_eq!(
        parse_delimiter_row("| :--- | :---: | ---: | --- |"),
        Some(vec![Align::Left, Align::Center, Align::Right, Align::None])
    );
    assert_eq!(
        parse_delimiter_row("| - | :- |"),
        Some(vec![Align::None, Align::Left])
    );
    assert_eq!(parse_delimiter_row("| --- | nope |"), None);
    assert_eq!(parse_delimiter_row("| : | --- |"), None);
    assert_eq!(parse_delimiter_row("no pipes"), None);
    assert_eq!(parse_delimiter_row("| :: |"), None);
}

#[test]
fn malformed_delimiter_rows_degrade_to_paragraphs() {
    let blocks = parse_markdown("| a | b |\n| --- | nope |\n| 1 | 2 |\n");
    assert_eq!(
        blocks,
        vec![MarkdownBlock::Paragraph(parse_inline_spans(
            "| a | b | | --- | nope | | 1 | 2 |"
        ))]
    );
}

#[test]
fn table_detection_does_not_preempt_other_block_starters() {
    let blocks = parse_markdown("## A | B\n| --- | --- |\n\n- C | D\n| --- | --- |\n");
    assert_eq!(
        blocks,
        vec![
            MarkdownBlock::Heading {
                level: 2,
                text: plain("A | B"),
            },
            MarkdownBlock::Paragraph(plain("| --- | --- |")),
            MarkdownBlock::ListItem {
                indent: 0,
                marker: "-".to_string(),
                text: plain("C | D"),
            },
            MarkdownBlock::Paragraph(plain("| --- | --- |")),
        ]
    );
}

#[test]
fn table_interrupts_paragraph_and_ends_at_blank_line() {
    let blocks = parse_markdown("before\n| a | b |\n| - | - |\n| 1 | 2 |\n\nafter\n");
    assert_eq!(
        blocks,
        vec![
            MarkdownBlock::Paragraph(plain("before")),
            MarkdownBlock::Table {
                alignments: vec![Align::None, Align::None],
                headers: vec![plain("a"), plain("b")],
                rows: vec![vec![plain("1"), plain("2")]],
            },
            MarkdownBlock::Paragraph(plain("after")),
        ]
    );
}

fn bold(text: &str) -> InlineSpan {
    InlineSpan::Bold(plain(text))
}

fn italic(text: &str) -> InlineSpan {
    InlineSpan::Italic(plain(text))
}

fn link(text: &str, url: &str) -> InlineSpan {
    InlineSpan::Link {
        text: plain(text),
        url: url.to_string(),
    }
}

#[test]
fn inline_tokenizer_parses_bold_italic_and_snake_case() {
    assert_eq!(
        parse_inline_spans("**bold** and *italic* and _under_ but snake_case_name"),
        vec![
            bold("bold"),
            InlineSpan::Text(" and ".to_string()),
            italic("italic"),
            InlineSpan::Text(" and ".to_string()),
            italic("under"),
            InlineSpan::Text(" but snake_case_name".to_string()),
        ]
    );
    assert_eq!(
        parse_inline_spans("2 * 3 * 4 and **unclosed"),
        vec![InlineSpan::Text("2 * 3 * 4 and **unclosed".to_string())]
    );
}

#[test]
fn inline_tokenizer_parses_links_and_bare_urls() {
    let spans = parse_inline_spans(
        "See [**GTK** and `code`](https://docs.gtk.org/a?b=1&c=2), <https://gnome.org>, and https://example.com/path_(x).",
    );
    assert_eq!(
        spans,
        vec![
            InlineSpan::Text("See ".to_string()),
            InlineSpan::Link {
                text: vec![
                    bold("GTK"),
                    InlineSpan::Text(" and ".to_string()),
                    InlineSpan::Code("code".to_string()),
                ],
                url: "https://docs.gtk.org/a?b=1&c=2".to_string(),
            },
            InlineSpan::Text(", ".to_string()),
            link("https://gnome.org", "https://gnome.org"),
            InlineSpan::Text(", and ".to_string()),
            link(
                "https://example.com/path_(x)",
                "https://example.com/path_(x)"
            ),
            InlineSpan::Text(".".to_string()),
        ]
    );
}

#[test]
fn inline_links_only_accept_browser_schemes() {
    assert_eq!(
        parse_inline_spans("[safe](https://example.com) [bad](javascript:alert(1))"),
        vec![
            link("safe", "https://example.com"),
            InlineSpan::Text(" [bad](javascript:alert(1))".to_string()),
        ]
    );
    assert!(is_supported_link("https://example.com"));
    assert!(is_supported_link("http://example.com"));
    assert!(is_supported_link("mailto:user@example.com"));
    assert!(!is_supported_link("javascript:alert(1)"));
    assert!(!is_supported_link("file:///etc/passwd"));
}

#[test]
fn nested_inline_markdown_and_markup_escape_attributes() {
    let spans =
        parse_inline_spans("**bold `code` and *italic*** and [x & y](https://e.test/?a=1&b=2)");
    assert_eq!(
        spans,
        vec![
            InlineSpan::Bold(vec![
                InlineSpan::Text("bold ".to_string()),
                InlineSpan::Code("code".to_string()),
                InlineSpan::Text(" and ".to_string()),
                italic("italic"),
            ]),
            InlineSpan::Text(" and ".to_string()),
            InlineSpan::Link {
                text: vec![InlineSpan::Text("x & y".to_string())],
                url: "https://e.test/?a=1&b=2".to_string(),
            },
        ]
    );
    assert_eq!(
        inline_spans_markup(&spans),
        "<b>bold <span font_family=\"monospace\" foreground=\"#e4e4e7\" background=\"#161616\">code</span> and <i>italic</i></b> and <a href=\"https://e.test/?a=1&amp;b=2\" class=\"research-link\">x &amp; y</a>"
    );
}

#[test]
fn nested_emphasis_balances_bold_and_italic_runs() {
    assert_eq!(
        parse_inline_spans("*italic with **bold** text*"),
        vec![InlineSpan::Italic(vec![
            InlineSpan::Text("italic with ".to_string()),
            bold("bold"),
            InlineSpan::Text(" text".to_string()),
        ])]
    );
    assert_eq!(
        parse_inline_spans("_italic __bold__ text_"),
        vec![InlineSpan::Italic(vec![
            InlineSpan::Text("italic ".to_string()),
            bold("bold"),
            InlineSpan::Text(" text".to_string()),
        ])]
    );
    assert_eq!(
        parse_inline_spans("**bold *italic* text**"),
        vec![InlineSpan::Bold(vec![
            InlineSpan::Text("bold ".to_string()),
            italic("italic"),
            InlineSpan::Text(" text".to_string()),
        ])]
    );
    assert_eq!(
        parse_inline_spans("**bold***italic*"),
        vec![bold("bold"), italic("italic")]
    );
    assert_eq!(
        parse_inline_spans("***both***"),
        vec![InlineSpan::Bold(vec![italic("both")])]
    );
}

#[test]
fn inline_markdown_works_in_lists_quotes_and_table_cells() {
    let blocks = parse_markdown(
        "- **bold** [doc](https://docs.gtk.org) https://example.com.\n\n> *quoted* `code`\n\n| A | B |\n| - | - |\n| **cell** | [link](https://e.test) |\n",
    );
    assert_eq!(
        blocks,
        vec![
            MarkdownBlock::ListItem {
                indent: 0,
                marker: "-".to_string(),
                text: vec![
                    bold("bold"),
                    InlineSpan::Text(" ".to_string()),
                    link("doc", "https://docs.gtk.org"),
                    InlineSpan::Text(" ".to_string()),
                    link("https://example.com", "https://example.com"),
                    InlineSpan::Text(".".to_string()),
                ],
            },
            MarkdownBlock::Quote(vec![
                italic("quoted"),
                InlineSpan::Text(" ".to_string()),
                InlineSpan::Code("code".to_string()),
            ]),
            MarkdownBlock::Table {
                alignments: vec![Align::None, Align::None],
                headers: vec![plain("A"), plain("B")],
                rows: vec![vec![
                    vec![bold("cell")],
                    vec![link("link", "https://e.test")],
                ]],
            },
        ]
    );
}

fn research_target() -> HandoffTarget {
    HandoffTarget {
        board_id: 30,
        name: "researcher".to_string(),
    }
}

#[test]
fn offline_project_director_preserves_question_and_offers_retry() {
    let target = research_target();
    let mut draft = HandoffDraft {
        text: "research the next milestone".to_string(),
        sending: false,
        error: None,
        target: None,
    };
    let request = draft.begin(target.clone()).unwrap();
    assert_eq!(request.text, "research the next milestone");
    assert_eq!(request.target, target);
    assert!(!draft.finish(Err("HTTP 409 Conflict: staff not running".to_string())));
    assert_eq!(draft.text, "research the next milestone");
    assert!(draft.can_retry());
    assert!(draft.can_retry_for(30, "researcher"));
    assert!(!draft.can_retry_for(31, "researcher"));
    assert!(!draft.can_retry_for(30, "scout"));
    assert!(draft.error.as_deref().is_some_and(|e| e.contains("409")));
    // Retrying sends the same preserved text to the original target.
    let retry = draft.begin(target.clone()).unwrap();
    assert_eq!(retry.text, "research the next milestone");
    assert_eq!(retry.target, target);
}

#[test]
fn retry_after_failure_keeps_typed_whitespace_until_ack() {
    let target = research_target();
    let mut draft = HandoffDraft {
        text: "  research the next milestone  ".to_string(),
        sending: false,
        error: None,
        target: None,
    };
    let first = draft.begin(target.clone()).unwrap();
    assert_eq!(first.text, "research the next milestone");
    assert!(!draft.finish(Err("HTTP 409".to_string())));
    assert_eq!(draft.text, "  research the next milestone  ");
    let retry = draft.begin(target).unwrap();
    assert_eq!(retry.text, "research the next milestone");
    assert!(draft.finish(Ok(())));
    assert!(draft.text.is_empty());
    assert!(draft.target.is_none());
}

#[test]
fn successful_handoff_clears_question_and_refreshes_reports() {
    let target = research_target();
    let mut draft = HandoffDraft {
        text: "research the next milestone".to_string(),
        sending: false,
        error: None,
        target: None,
    };
    assert!(draft.begin(target.clone()).is_some());
    let refresh_reports = draft.finish(Ok(()));
    assert!(refresh_reports);
    assert!(draft.text.is_empty());
    assert!(!draft.can_retry());
    assert!(draft.error.is_none());
    assert!(draft.target.is_none());
    assert_eq!(draft.begin(target), None);
}

#[test]
fn availability_text_identifies_running_and_offline_staff() {
    assert_eq!(
        staff_availability_text(StaffProbe::Running),
        "Available · running"
    );
    assert_eq!(
        staff_availability_text(StaffProbe::NotRunning),
        "Offline · staff not running"
    );
    assert_eq!(
        staff_availability_text(StaffProbe::NotFound),
        "Not configured on this project"
    );
    assert_eq!(
        staff_availability_text(StaffProbe::Unavailable),
        "Could not check availability"
    );
}

/// Serves one HTTP response per entry and returns each request's raw text.
fn serve_responses(
    responses: Vec<(&'static str, &'static str)>,
) -> (String, std::sync::mpsc::Receiver<String>) {
    use std::io::{Read, Write};
    let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
    let addr = listener.local_addr().unwrap();
    let (tx, rx) = std::sync::mpsc::channel();
    std::thread::spawn(move || {
        for (status, body) in responses {
            let (mut conn, _) = listener.accept().unwrap();
            let mut request = Vec::new();
            let mut buf = [0u8; 4096];
            loop {
                let n = conn.read(&mut buf).unwrap_or(0);
                if n == 0 {
                    break;
                }
                request.extend_from_slice(&buf[..n]);
                let text = String::from_utf8_lossy(&request);
                if let Some(end) = text.find("\r\n\r\n") {
                    let header = &text[..end];
                    let len = header
                        .lines()
                        .find_map(|line| {
                            let (k, v) = line.split_once(':')?;
                            k.eq_ignore_ascii_case("content-length")
                                .then(|| v.trim().parse::<usize>().ok())
                                .flatten()
                        })
                        .unwrap_or(0);
                    if request.len() >= end + 4 + len {
                        break;
                    }
                }
            }
            let _ = tx.send(String::from_utf8_lossy(&request).to_string());
            let resp = format!(
                "HTTP/1.1 {status}\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
                body.len()
            );
            let _ = conn.write_all(resp.as_bytes());
        }
    });
    (format!("http://{addr}"), rx)
}

#[tokio::test]
async fn offline_project_director_reports_offline_and_retries_after_failure() {
    let (base, requests) = serve_responses(vec![
        ("409 Conflict", "not running"),
        ("409 Conflict", "staff not running"),
        ("204 No Content", ""),
    ]);
    let api = crate::api::ApiClient::new(base).unwrap();
    assert_eq!(
        api.staff_screen(30, "researcher", 1).await.unwrap(),
        crate::api::StaffScreen::NotRunning
    );
    let target = research_target();
    let mut draft = HandoffDraft {
        text: "research offline workflow".to_string(),
        sending: false,
        error: None,
        target: None,
    };
    let request = draft.begin(target.clone()).unwrap();
    let result = api
        .send_staff(request.target.board_id, &request.target.name, &request.text)
        .await;
    assert!(result.is_err());
    assert!(!draft.finish(result));
    assert_eq!(draft.text, "research offline workflow");
    assert!(draft.can_retry_for(30, "researcher"));
    let retry = draft.begin(target).unwrap();
    let result = api
        .send_staff(retry.target.board_id, &retry.target.name, &retry.text)
        .await;
    assert!(result.is_ok());
    assert!(draft.finish(result));
    assert!(draft.text.is_empty());
    let screen = requests.recv().unwrap();
    let failed = requests.recv().unwrap();
    let retried = requests.recv().unwrap();
    assert!(screen.starts_with("GET /api/boards/30/staff/researcher/screen"));
    assert!(failed.starts_with("POST /api/boards/30/staff/researcher/send"));
    assert!(retried.starts_with("POST /api/boards/30/staff/researcher/send"));
    assert!(retried.contains("research offline workflow"));
}

#[tokio::test]
async fn successful_research_handoff_sends_to_project_board_and_refreshes() {
    let (base, requests) = serve_responses(vec![("204 No Content", "")]);
    let api = crate::api::ApiClient::new(base).unwrap();
    let mut draft = HandoffDraft {
        text: "research delivery refresh".to_string(),
        sending: false,
        error: None,
        target: None,
    };
    let sent = draft.begin(research_target()).unwrap();
    let result = api
        .send_staff(sent.target.board_id, &sent.target.name, &sent.text)
        .await;
    assert!(result.is_ok());
    assert!(draft.finish(result));
    assert!(draft.text.is_empty());
    let request = requests.recv().unwrap();
    assert!(request.starts_with("POST /api/boards/30/staff/researcher/send"));
    assert!(request.contains("\"text\":\"research delivery refresh\""));
}
