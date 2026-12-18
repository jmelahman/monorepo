use super::progress::format_short_date;
use crate::api::ResearchReportSummary;
use crate::protocol::{project_boards_for, project_label};
use crate::ui::{clear_box, StudioWindow, TopView};
use gtk4::prelude::*;
use std::rc::Rc;

/// A research report summary paired with the board it belongs to.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct BoardResearch {
    pub board_id: i64,
    pub board_label: String,
    pub summary: ResearchReportSummary,
}

/// One research topic in the left-hand list.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ResearchListItemKey {
    pub board_id: i64,
    pub slug: String,
    pub title: String,
    pub board_label: String,
    pub selected: bool,
}

/// A simple block from the markdown report body.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum MarkdownBlock {
    Heading {
        level: u8,
        text: String,
    },
    Paragraph(String),
    ListItem {
        indent: usize,
        marker: String,
        text: String,
    },
    Code(String),
    Quote(String),
    Rule,
}

/// Formats a report's metadata line on the document header.
pub fn format_research_meta(board_label: &str, updated_at: &str, bytes: i64) -> String {
    let date = format_short_date(updated_at);
    let mut parts = Vec::new();
    if !board_label.trim().is_empty() {
        parts.push(board_label.trim().to_string());
    }
    if !date.is_empty() {
        parts.push(format!("updated {date}"));
    }
    if bytes > 0 {
        parts.push(format!("{bytes} bytes"));
    }
    parts.join(" · ")
}

/// Drops the report's first line (its title) so the document view doesn't
/// repeat the header it already renders.
pub fn strip_title_line(markdown: &str) -> &str {
    let text = markdown.strip_prefix('\u{feff}').unwrap_or(markdown);
    match text.find('\n') {
        Some(i) => text[i + 1..].trim_start_matches(['\r', '\n']),
        None => "",
    }
}

fn fence_marker(trimmed: &str) -> Option<&'static str> {
    ["```", "~~~"]
        .into_iter()
        .find(|marker| trimmed.starts_with(marker))
}

fn heading_line(line: &str) -> Option<(u8, String)> {
    let trimmed = line.trim_start();
    let hashes = trimmed.chars().take_while(|c| *c == '#').count();
    if hashes == 0 || hashes > 6 {
        return None;
    }
    let rest = &trimmed[hashes..];
    if !rest.is_empty() && !rest.starts_with([' ', '\t']) {
        return None;
    }
    let text = rest.trim().trim_end_matches('#').trim().to_string();
    Some((hashes as u8, text))
}

fn is_rule(trimmed: &str) -> bool {
    let mut marker = None;
    let mut count = 0;
    for ch in trimmed.chars() {
        if ch.is_whitespace() {
            continue;
        }
        if !matches!(ch, '-' | '*' | '_') {
            return false;
        }
        match marker {
            None => marker = Some(ch),
            Some(m) if m != ch => return false,
            Some(_) => {}
        }
        count += 1;
    }
    count >= 3
}

fn parse_list_item(line: &str) -> Option<(usize, String, String)> {
    let indent: usize = line
        .chars()
        .take_while(|c| *c == ' ' || *c == '\t')
        .map(|c| if c == '\t' { 4 } else { 1 })
        .sum();
    let rest = line.trim_start_matches([' ', '\t']);
    for bullet in ["-", "*", "+"] {
        if let Some(after) = rest.strip_prefix(bullet) {
            if after.starts_with([' ', '\t']) {
                return Some((indent, bullet.to_string(), after.trim_start().to_string()));
            }
        }
    }
    let digits = rest.chars().take_while(|c| c.is_ascii_digit()).count();
    if digits > 0 {
        let after_digits = &rest[digits..];
        for sep in [". ", ") "] {
            if let Some(text) = after_digits.strip_prefix(sep) {
                return Some((
                    indent,
                    format!("{}.", &rest[..digits]),
                    text.trim_start().to_string(),
                ));
            }
        }
    }
    None
}

/// Parses a small, robust subset of markdown into display blocks. Unknown
/// syntax becomes paragraphs; unclosed code fences still render as code.
pub fn parse_markdown(markdown: &str) -> Vec<MarkdownBlock> {
    let lines: Vec<&str> = markdown.lines().collect();
    let mut blocks = Vec::new();
    let mut paragraph: Vec<String> = Vec::new();
    let mut i = 0;
    while i < lines.len() {
        let line = lines[i];
        let trimmed = line.trim();
        if let Some(fence) = fence_marker(trimmed) {
            if !paragraph.is_empty() {
                blocks.push(MarkdownBlock::Paragraph(paragraph.join(" ")));
                paragraph.clear();
            }
            i += 1;
            let mut code_lines = Vec::new();
            while i < lines.len() {
                if lines[i].trim_start().starts_with(fence) {
                    i += 1;
                    break;
                }
                code_lines.push(lines[i]);
                i += 1;
            }
            blocks.push(MarkdownBlock::Code(code_lines.join("\n")));
            continue;
        }
        if trimmed.is_empty() {
            if !paragraph.is_empty() {
                blocks.push(MarkdownBlock::Paragraph(paragraph.join(" ")));
                paragraph.clear();
            }
            i += 1;
            continue;
        }
        if let Some((level, text)) = heading_line(line) {
            if !paragraph.is_empty() {
                blocks.push(MarkdownBlock::Paragraph(paragraph.join(" ")));
                paragraph.clear();
            }
            blocks.push(MarkdownBlock::Heading { level, text });
            i += 1;
            continue;
        }
        if is_rule(trimmed) {
            if !paragraph.is_empty() {
                blocks.push(MarkdownBlock::Paragraph(paragraph.join(" ")));
                paragraph.clear();
            }
            blocks.push(MarkdownBlock::Rule);
            i += 1;
            continue;
        }
        if let Some((indent, marker, text)) = parse_list_item(line) {
            if !paragraph.is_empty() {
                blocks.push(MarkdownBlock::Paragraph(paragraph.join(" ")));
                paragraph.clear();
            }
            blocks.push(MarkdownBlock::ListItem {
                indent,
                marker,
                text,
            });
            i += 1;
            continue;
        }
        if let Some(quote) = trimmed.strip_prefix('>') {
            if !paragraph.is_empty() {
                blocks.push(MarkdownBlock::Paragraph(paragraph.join(" ")));
                paragraph.clear();
            }
            blocks.push(MarkdownBlock::Quote(
                quote.trim_start_matches('>').trim().to_string(),
            ));
            i += 1;
            continue;
        }
        paragraph.push(trimmed.to_string());
        i += 1;
    }
    if !paragraph.is_empty() {
        blocks.push(MarkdownBlock::Paragraph(paragraph.join(" ")));
    }
    blocks
}

pub struct ResearchWidgets {
    pub root: gtk4::Stack,
    pub report_list_box: gtk4::Box,
    pub title_label: gtk4::Label,
    pub meta_label: gtk4::Label,
    pub body_box: gtk4::Box,
}

pub fn build_research_page() -> ResearchWidgets {
    let root = gtk4::Stack::builder()
        .transition_type(gtk4::StackTransitionType::None)
        .hhomogeneous(false)
        .vhomogeneous(false)
        .hexpand(true)
        .vexpand(true)
        .css_classes(["pane-research"])
        .build();

    let empty_outer = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .halign(gtk4::Align::Center)
        .valign(gtk4::Align::Center)
        .hexpand(true)
        .vexpand(true)
        .spacing(12)
        .width_request(560)
        .css_classes(["studio-empty-state"])
        .build();

    let empty_heading = gtk4::Label::builder()
        .label("No research yet")
        .css_classes(["placeholder-heading"])
        .halign(gtk4::Align::Start)
        .build();

    let empty_desc = gtk4::Label::builder()
        .label("Ask the researcher staff agent to research a topic. Reports are markdown files in the project's .board/research/<slug>.md.")
        .css_classes(["text-dim", "mono"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .max_width_chars(68)
        .build();

    empty_outer.append(&empty_heading);
    empty_outer.append(&empty_desc);

    let content = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(28)
        .hexpand(true)
        .vexpand(true)
        .css_classes(["research-content"])
        .build();

    let sidebar = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(12)
        .width_request(240)
        .vexpand(true)
        .build();

    let sidebar_heading = gtk4::Label::builder()
        .label("RESEARCH")
        .css_classes(["section-label"])
        .halign(gtk4::Align::Start)
        .build();

    let report_list_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(0)
        .css_classes(["research-list"])
        .build();

    sidebar.append(&sidebar_heading);
    sidebar.append(&report_list_box);

    let document = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(14)
        .hexpand(true)
        .valign(gtk4::Align::Start)
        .css_classes(["research-document"])
        .build();

    let title_label = gtk4::Label::builder()
        .label("")
        .css_classes(["screen-title", "research-title"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .selectable(true)
        .build();

    let meta_label = gtk4::Label::builder()
        .label("")
        .css_classes(["mono", "text-dim", "research-meta"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .build();

    let body_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(10)
        .hexpand(true)
        .build();

    document.append(&title_label);
    document.append(&meta_label);
    document.append(&body_box);

    let scroll = gtk4::ScrolledWindow::builder()
        .hexpand(true)
        .vexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::Never)
        .child(&document)
        .build();

    content.append(&sidebar);
    content.append(&scroll);

    root.add_named(&empty_outer, Some("empty"));
    root.add_named(&content, Some("content"));
    root.set_visible_child_name("empty");

    ResearchWidgets {
        root,
        report_list_box,
        title_label,
        meta_label,
        body_box,
    }
}

fn text_label(text: &str, classes: &[&str]) -> gtk4::Label {
    gtk4::Label::builder()
        .label(text)
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .wrap_mode(gtk4::pango::WrapMode::WordChar)
        .selectable(true)
        .css_classes(classes.to_vec())
        .build()
}

fn append_markdown_block(body: &gtk4::Box, block: &MarkdownBlock) {
    match block {
        MarkdownBlock::Heading { level, text } => {
            let size = match level {
                1 => "research-h1",
                2 => "research-h2",
                3 => "research-h3",
                _ => "research-h4",
            };
            body.append(&text_label(text, &[size]));
        }
        MarkdownBlock::Paragraph(text) => {
            body.append(&text_label(text, &["research-paragraph"]));
        }
        MarkdownBlock::ListItem {
            indent,
            marker,
            text,
        } => {
            let label = text_label(&format!("{marker} {text}"), &["research-list-item"]);
            if *indent > 0 {
                label.set_margin_start((indent * 12).min(96) as i32);
            }
            body.append(&label);
        }
        MarkdownBlock::Code(code) => {
            let label = text_label(code, &["mono", "research-code"]);
            label.set_wrap_mode(gtk4::pango::WrapMode::WordChar);
            body.append(&label);
        }
        MarkdownBlock::Quote(text) => {
            body.append(&text_label(text, &["research-quote"]));
        }
        MarkdownBlock::Rule => {
            let rule = gtk4::Box::builder()
                .orientation(gtk4::Orientation::Horizontal)
                .hexpand(true)
                .height_request(1)
                .css_classes(["research-rule"])
                .build();
            body.append(&rule);
        }
    }
}

impl StudioWindow {
    /// Returns all research reports visible under the current project filter.
    pub(super) fn visible_research(&self) -> Vec<BoardResearch> {
        let st = self.state.borrow();
        let projects = project_boards_for(&st.boards, st.director_board.as_ref());
        let mut out = Vec::new();
        for b in projects {
            if let Some(fid) = st.selected_project_filter {
                if b.id != fid {
                    continue;
                }
            }
            let board_label = project_label(&b, st.director_board.as_ref());
            if let Some(reports) = st.research_by_board.get(&b.id) {
                for summary in reports {
                    out.push(BoardResearch {
                        board_id: b.id,
                        board_label: board_label.clone(),
                        summary: summary.clone(),
                    });
                }
            }
        }
        out
    }

    pub(super) fn render_research_page(self: &Rc<Self>) {
        if self.state.borrow().top_view != TopView::Research {
            return;
        }
        let reports = self.visible_research();
        if reports.is_empty() {
            self.research.root.set_visible_child_name("empty");
            *self.last_rendered_research_list.borrow_mut() = None;
            *self.last_rendered_research_doc.borrow_mut() = None;
            return;
        }
        self.research.root.set_visible_child_name("content");

        let active_key = {
            let mut st = self.state.borrow_mut();
            let chosen = st
                .research_selected
                .clone()
                .filter(|(bid, slug)| {
                    reports
                        .iter()
                        .any(|br| br.board_id == *bid && br.summary.slug == *slug)
                })
                .unwrap_or_else(|| (reports[0].board_id, reports[0].summary.slug.clone()));
            st.research_selected = Some(chosen.clone());
            chosen
        };

        let multi_board = {
            let first = reports[0].board_id;
            reports.iter().any(|br| br.board_id != first)
        };
        let list_key: (bool, Vec<ResearchListItemKey>) = (
            multi_board,
            reports
                .iter()
                .map(|br| {
                    let title = if br.summary.title.trim().is_empty() {
                        br.summary.slug.clone()
                    } else {
                        br.summary.title.clone()
                    };
                    ResearchListItemKey {
                        board_id: br.board_id,
                        slug: br.summary.slug.clone(),
                        title,
                        board_label: br.board_label.clone(),
                        selected: (br.board_id, br.summary.slug.as_str())
                            == (active_key.0, active_key.1.as_str()),
                    }
                })
                .collect(),
        );
        if self.last_rendered_research_list.borrow().as_ref() != Some(&list_key) {
            *self.last_rendered_research_list.borrow_mut() = Some(list_key.clone());
            clear_box(&self.research.report_list_box);
            for item in &list_key.1 {
                let item_box = gtk4::Box::builder()
                    .orientation(gtk4::Orientation::Vertical)
                    .spacing(2)
                    .build();
                item_box.append(
                    &gtk4::Label::builder()
                        .label(&item.title)
                        .halign(gtk4::Align::Start)
                        .xalign(0.0)
                        .ellipsize(gtk4::pango::EllipsizeMode::End)
                        .build(),
                );
                if multi_board {
                    item_box.append(
                        &gtk4::Label::builder()
                            .label(&item.board_label)
                            .css_classes(["mono-tag"])
                            .halign(gtk4::Align::Start)
                            .xalign(0.0)
                            .ellipsize(gtk4::pango::EllipsizeMode::End)
                            .build(),
                    );
                }
                let btn = gtk4::Button::builder()
                    .child(&item_box)
                    .css_classes(if item.selected {
                        vec!["research-item", "research-item-selected"]
                    } else {
                        vec!["research-item"]
                    })
                    .build();
                let weak = Rc::downgrade(self);
                let target_key = (item.board_id, item.slug.clone());
                btn.connect_clicked(move |_| {
                    if let Some(s) = weak.upgrade() {
                        s.select_research_report(target_key.clone());
                    }
                });
                self.research.report_list_box.append(&btn);
            }
        }

        let active = reports
            .iter()
            .find(|br| br.board_id == active_key.0 && br.summary.slug == active_key.1)
            .unwrap_or(&reports[0]);
        let (report, report_error) = {
            let st = self.state.borrow();
            (
                st.research_reports.get(&active_key).cloned(),
                st.research_report_errors.get(&active_key).cloned(),
            )
        };
        let title = report
            .as_ref()
            .map(|r| r.title.trim())
            .filter(|t| !t.is_empty())
            .or_else(|| {
                let t = active.summary.title.trim();
                (!t.is_empty()).then_some(t)
            })
            .unwrap_or(active.summary.slug.as_str());
        self.research.title_label.set_text(title);
        self.research.meta_label.set_text(&format_research_meta(
            &active.board_label,
            &active.summary.updated_at,
            active.summary.bytes,
        ));

        let doc_key = (
            active_key.0,
            active_key.1.clone(),
            report.clone(),
            report_error.clone(),
        );
        if self.last_rendered_research_doc.borrow().as_ref() != Some(&doc_key) {
            *self.last_rendered_research_doc.borrow_mut() = Some(doc_key);
            clear_box(&self.research.body_box);
            if let Some(report) = &report {
                let body = strip_title_line(&report.markdown);
                let blocks = parse_markdown(body);
                if blocks.is_empty() {
                    self.research.body_box.append(&text_label(
                        "This report has no content yet.",
                        &["research-paragraph"],
                    ));
                } else {
                    for block in &blocks {
                        append_markdown_block(&self.research.body_box, block);
                    }
                }
            } else if let Some(err) = &report_error {
                self.research.body_box.append(&text_label(
                    &format!("Could not load this report: {err}"),
                    &["mono", "text-error"],
                ));
            } else {
                self.research
                    .body_box
                    .append(&text_label("Loading report…", &["mono", "text-dim"]));
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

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
                    text: "Question".to_string()
                },
                MarkdownBlock::Paragraph("Which renderer?".to_string()),
                MarkdownBlock::Paragraph("First line second line".to_string()),
                MarkdownBlock::ListItem {
                    indent: 0,
                    marker: "-".to_string(),
                    text: "one".to_string()
                },
                MarkdownBlock::ListItem {
                    indent: 2,
                    marker: "-".to_string(),
                    text: "nested".to_string()
                },
                MarkdownBlock::ListItem {
                    indent: 0,
                    marker: "1.".to_string(),
                    text: "ordered".to_string()
                },
                MarkdownBlock::ListItem {
                    indent: 0,
                    marker: "2.".to_string(),
                    text: "second".to_string()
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
                MarkdownBlock::Quote("quoted".to_string()),
                MarkdownBlock::Quote("more".to_string()),
                MarkdownBlock::Rule,
                MarkdownBlock::Code("unclosed".to_string()),
            ]
        );
    }

    #[test]
    fn heading_needs_space_and_unknown_syntax_is_a_paragraph() {
        let blocks = parse_markdown("#hashtag\n***\n####### too deep\nplain `code`");
        assert_eq!(
            blocks,
            vec![
                MarkdownBlock::Paragraph("#hashtag".to_string()),
                MarkdownBlock::Rule,
                MarkdownBlock::Paragraph("####### too deep plain `code`".to_string()),
            ]
        );
    }
}
