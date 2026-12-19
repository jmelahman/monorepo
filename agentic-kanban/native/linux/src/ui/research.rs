use super::progress::format_short_date;
use crate::api::ResearchReportSummary;
use crate::protocol::{project_boards_for, project_label};
use crate::ui::director::StaffProbe;
use crate::ui::{clear_box, StudioWindow, TopView};
use gtk4::prelude::*;
use gtk4::{gio, glib};
use std::rc::Rc;

/// Narrow, collapsible report-list column beside the document.
pub const RESEARCH_SIDEBAR_WIDTH: i32 = 240;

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

/// The board and staff agent an unsent question is meant for. Keeping the
/// target with the draft prevents Retry from silently redirecting a failed
/// question to a different project or agent after the selection changes.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct HandoffTarget {
    pub board_id: i64,
    pub name: String,
}

/// One in-flight send: the exact target and trimmed question text.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct HandoffRequest {
    pub target: HandoffTarget,
    pub text: String,
}

/// Draft state for asking the selected project's staff a question.
/// Text stays in the draft until the server acknowledges delivery.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct HandoffDraft {
    pub text: String,
    pub sending: bool,
    pub error: Option<String>,
    pub target: Option<HandoffTarget>,
}

impl HandoffDraft {
    /// Starts a delivery if the draft is non-empty and nothing is in flight.
    pub fn begin(&mut self, target: HandoffTarget) -> Option<HandoffRequest> {
        if self.sending {
            return None;
        }
        let text = self.text.trim().to_string();
        if text.is_empty() {
            return None;
        }
        self.sending = true;
        self.error = None;
        self.target = Some(target.clone());
        Some(HandoffRequest { target, text })
    }

    /// Applies the server result. Returns whether delivery succeeded, which
    /// tells the page to refresh the report list. Failures keep the draft and
    /// its target for retry.
    pub fn finish(&mut self, result: Result<(), String>) -> bool {
        self.sending = false;
        match result {
            Ok(()) => {
                self.text.clear();
                self.error = None;
                self.target = None;
                true
            }
            Err(err) => {
                self.error = Some(if err.trim().is_empty() {
                    "Could not deliver the question.".to_string()
                } else {
                    err
                });
                false
            }
        }
    }

    pub fn can_retry(&self) -> bool {
        self.error.is_some()
            && !self.sending
            && !self.text.trim().is_empty()
            && self.target.is_some()
    }

    /// Retry is offered only for the target currently shown in the composer;
    /// the preserved text stays visible if the user switches projects/staff.
    pub fn can_retry_for(&self, board_id: i64, name: &str) -> bool {
        self.can_retry()
            && self
                .target
                .as_ref()
                .is_some_and(|target| target.board_id == board_id && target.name == name)
    }
}

/// Human-readable availability for the selected project staff agent.
pub fn staff_availability_text(probe: StaffProbe) -> &'static str {
    match probe {
        StaffProbe::Unchecked => "Availability unknown",
        StaffProbe::Checking => "Checking availability…",
        StaffProbe::Running => "Available · running",
        StaffProbe::NotRunning => "Offline · staff not running",
        StaffProbe::NotFound => "Not configured on this project",
        StaffProbe::Unavailable => "Could not check availability",
    }
}

/// An inline run of text, code, emphasis, or a link.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum InlineSpan {
    Text(String),
    Code(String),
    Bold(Vec<InlineSpan>),
    Italic(Vec<InlineSpan>),
    Link { text: Vec<InlineSpan>, url: String },
}

/// Column alignment from a GFM table's delimiter row.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Align {
    Left,
    Center,
    Right,
    None,
}

/// A simple block from the markdown report body.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum MarkdownBlock {
    Heading {
        level: u8,
        text: Vec<InlineSpan>,
    },
    Paragraph(Vec<InlineSpan>),
    ListItem {
        indent: usize,
        marker: String,
        text: Vec<InlineSpan>,
    },
    Code(String),
    Quote(Vec<InlineSpan>),
    Rule,
    Table {
        alignments: Vec<Align>,
        headers: Vec<Vec<InlineSpan>>,
        rows: Vec<Vec<Vec<InlineSpan>>>,
    },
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

fn find_closing_backticks(text: &str, count: usize) -> Option<usize> {
    let mut chars = text.char_indices().peekable();
    while let Some((idx, ch)) = chars.next() {
        if ch != '`' {
            continue;
        }
        let mut run = 1;
        while let Some(&(_, '`')) = chars.peek() {
            chars.next();
            run += 1;
        }
        if run == count {
            return Some(idx);
        }
    }
    None
}

fn normalize_code_span(content: &str) -> String {
    let normalized = content.replace(['\r', '\n'], " ");
    if normalized.len() >= 2
        && normalized.starts_with(' ')
        && normalized.ends_with(' ')
        && normalized.chars().any(|ch| ch != ' ')
    {
        normalized[1..normalized.len() - 1].to_string()
    } else {
        normalized
    }
}

fn flush_inline_text(spans: &mut Vec<InlineSpan>, text_buf: &mut String) {
    if !text_buf.is_empty() {
        spans.push(InlineSpan::Text(std::mem::take(text_buf)));
    }
}

fn is_escapable_markdown(ch: char) -> bool {
    matches!(
        ch,
        '\\' | '`'
            | '*'
            | '_'
            | '['
            | ']'
            | '('
            | ')'
            | '#'
            | '+'
            | '-'
            | '.'
            | '!'
            | '<'
            | '>'
            | '|'
    )
}

fn previous_char(text: &str, i: usize) -> Option<char> {
    text[..i].chars().next_back()
}

fn next_char(text: &str) -> Option<char> {
    text.chars().next()
}

fn is_supported_link(url: &str) -> bool {
    let lower = url.to_ascii_lowercase();
    lower.starts_with("http://") || lower.starts_with("https://") || lower.starts_with("mailto:")
}

/// Splits text into plain text, code, bold, italic and link spans. Unmatched
/// markers stay literal text; backslash-escaped punctuation is plain text.
pub fn parse_inline_spans(text: &str) -> Vec<InlineSpan> {
    parse_inline_with(text, true)
}

fn parse_inline_with(text: &str, allow_links: bool) -> Vec<InlineSpan> {
    let mut spans = Vec::new();
    let mut text_buf = String::new();
    let mut i = 0;
    while i < text.len() {
        let rest = &text[i..];
        let Some(ch) = rest.chars().next() else {
            break;
        };
        if ch == '\\' {
            let after = &rest[1..];
            match after.chars().next() {
                Some(next) if is_escapable_markdown(next) => {
                    text_buf.push(next);
                    i += 1 + next.len_utf8();
                }
                _ => {
                    text_buf.push('\\');
                    i += 1;
                }
            }
            continue;
        }
        if ch == '`' {
            let run = rest.chars().take_while(|c| *c == '`').count();
            if let Some(close) = find_closing_backticks(&rest[run..], run) {
                flush_inline_text(&mut spans, &mut text_buf);
                let content = &rest[run..run + close];
                spans.push(InlineSpan::Code(normalize_code_span(content)));
                i += run + close + run;
                continue;
            }
            for _ in 0..run {
                text_buf.push('`');
            }
            i += run;
            continue;
        }
        if allow_links && ch == '[' {
            if let Some((label, url, consumed)) = parse_markdown_link(rest) {
                if is_supported_link(&url) {
                    flush_inline_text(&mut spans, &mut text_buf);
                    spans.push(InlineSpan::Link {
                        text: parse_inline_with(label, false),
                        url,
                    });
                    i += consumed;
                    continue;
                }
            }
        }
        if allow_links && ch == '<' {
            if let Some((url, consumed)) = parse_autolink(rest) {
                flush_inline_text(&mut spans, &mut text_buf);
                let text = vec![InlineSpan::Text(url.to_string())];
                spans.push(InlineSpan::Link {
                    text,
                    url: url.to_string(),
                });
                i += consumed;
                continue;
            }
        }
        if allow_links
            && (rest.starts_with("http://") || rest.starts_with("https://"))
            && previous_char(text, i).is_none_or(|c| !c.is_alphanumeric())
        {
            let len = bare_url_len(rest);
            if len > 0 {
                let url = &rest[..len];
                if is_supported_link(url) {
                    flush_inline_text(&mut spans, &mut text_buf);
                    let text = vec![InlineSpan::Text(url.to_string())];
                    spans.push(InlineSpan::Link {
                        text,
                        url: url.to_string(),
                    });
                    i += len;
                    continue;
                }
            }
        }
        if ch == '*' || ch == '_' {
            let run = rest.chars().take_while(|c| *c == ch).count();
            let after_open = &rest[run..];
            let opens = next_char(after_open).is_some_and(|c| !c.is_whitespace())
                && (ch != '_' || previous_char(text, i).is_none_or(|c| !c.is_alphanumeric()));
            if opens {
                if let Some((span, consumed)) = parse_emphasis(rest, ch, run, allow_links) {
                    flush_inline_text(&mut spans, &mut text_buf);
                    spans.push(span);
                    i += consumed;
                    continue;
                }
            }
            for _ in 0..run {
                text_buf.push(ch);
            }
            i += run;
            continue;
        }
        text_buf.push(ch);
        i += ch.len_utf8();
    }
    flush_inline_text(&mut spans, &mut text_buf);
    spans
}

fn parse_emphasis(
    rest: &str,
    delim: char,
    run: usize,
    allow_links: bool,
) -> Option<(InlineSpan, usize)> {
    let open_len = if run >= 3 {
        3
    } else if run == 2 {
        2
    } else {
        1
    };
    // Runs of the same delimiter inside the span nest: a closing run consumes
    // complete open runs from the stack, so `*italic **bold** text*` closes
    // bold before italic. The outer delimiter is the last frame popped.
    let mut stack = vec![open_len];
    let mut i = open_len;
    while i < rest.len() {
        let here = &rest[i..];
        let ch = here.chars().next()?;
        if ch == '\\' {
            let after = &here[1..];
            i += match after.chars().next() {
                Some(next) => 1 + next.len_utf8(),
                None => 1,
            };
            continue;
        }
        if ch == '`' {
            let ticks = here.chars().take_while(|c| *c == '`').count();
            i += match find_closing_backticks(&here[ticks..], ticks) {
                Some(close) => ticks + close + ticks,
                None => ticks,
            };
            continue;
        }
        if allow_links && ch == '[' {
            if let Some((_, _, consumed)) = parse_markdown_link(here) {
                i += consumed;
                continue;
            }
        }
        if allow_links && ch == '<' {
            if let Some((_, consumed)) = parse_autolink(here) {
                i += consumed;
                continue;
            }
        }
        if ch == delim {
            let run_len = here.chars().take_while(|c| *c == delim).count();
            let prev = previous_char(rest, i);
            let next = next_char(&rest[i + run_len..]);
            let can_open = next.is_some_and(|c| !c.is_whitespace())
                && (delim != '_' || prev.is_none_or(|c| !c.is_alphanumeric()));
            let can_close = prev.is_some_and(|c| !c.is_whitespace())
                && (delim != '_' || next.is_none_or(|c| !c.is_alphanumeric()));
            let mut remaining = run_len;
            if can_close {
                while remaining > 0 {
                    let Some(&top) = stack.last() else {
                        break;
                    };
                    if remaining < top {
                        break;
                    }
                    remaining -= top;
                    stack.pop();
                    if stack.is_empty() {
                        let close_len = top;
                        let close_start = i + (run_len - remaining - close_len);
                        let inner = &rest[open_len..close_start];
                        let inner_spans = parse_inline_with(inner, allow_links);
                        let span = match open_len {
                            3 => InlineSpan::Bold(vec![InlineSpan::Italic(inner_spans)]),
                            2 => InlineSpan::Bold(inner_spans),
                            _ => InlineSpan::Italic(inner_spans),
                        };
                        return Some((span, close_start + close_len));
                    }
                }
            }
            if remaining > 0 && can_open {
                stack.push(remaining);
            }
            i += run_len;
            continue;
        }
        i += ch.len_utf8();
    }
    None
}

fn parse_markdown_link(rest: &str) -> Option<(&str, String, usize)> {
    let mut depth = 0usize;
    let mut j = 1;
    let mut close_bracket = None;
    while j < rest.len() {
        let ch = rest[j..].chars().next()?;
        if ch == '\\' {
            let after = &rest[j + 1..];
            j += match after.chars().next() {
                Some(next) => 1 + next.len_utf8(),
                None => 1,
            };
            continue;
        }
        if ch == '`' {
            let run = rest[j..].chars().take_while(|c| *c == '`').count();
            j += match find_closing_backticks(&rest[j + run..], run) {
                Some(close) => run + close + run,
                None => run,
            };
            continue;
        }
        if ch == '[' {
            depth += 1;
            j += 1;
            continue;
        }
        if ch == ']' {
            if depth == 0 {
                close_bracket = Some(j);
                break;
            }
            depth -= 1;
            j += 1;
            continue;
        }
        j += ch.len_utf8();
    }
    let cb = close_bracket?;
    if next_char(&rest[cb + 1..]) != Some('(') {
        return None;
    }
    let url_start = cb + 2;
    let mut parens = 1usize;
    let mut k = url_start;
    let mut close_paren = None;
    while k < rest.len() {
        let ch = rest[k..].chars().next()?;
        if ch == '\\' {
            let after = &rest[k + 1..];
            k += match after.chars().next() {
                Some(next) => 1 + next.len_utf8(),
                None => 1,
            };
            continue;
        }
        match ch {
            '(' => parens += 1,
            ')' => {
                parens -= 1;
                if parens == 0 {
                    close_paren = Some(k);
                    break;
                }
            }
            _ => {}
        }
        k += ch.len_utf8();
    }
    let cp = close_paren?;
    let raw = rest[url_start..cp].trim();
    let url = if raw.starts_with('<') && raw.ends_with('>') && raw.len() >= 2 {
        &raw[1..raw.len() - 1]
    } else {
        raw.split_whitespace().next().unwrap_or("")
    };
    if url.is_empty() {
        return None;
    }
    Some((&rest[1..cb], url.to_string(), cp + 1))
}

fn parse_autolink(rest: &str) -> Option<(&str, usize)> {
    if !rest.starts_with('<') {
        return None;
    }
    let end = rest.find('>')?;
    let inner = &rest[1..end];
    if inner.is_empty()
        || inner
            .chars()
            .any(|c| c.is_whitespace() || c == '<' || c == '>')
        || !is_supported_link(inner)
    {
        return None;
    }
    Some((inner, end + 1))
}

fn count_char(text: &str, target: char) -> usize {
    text.chars().filter(|c| *c == target).count()
}

fn trim_bare_url(url: &str) -> &str {
    let mut out = url;
    loop {
        let Some(last) = out.chars().next_back() else {
            return out;
        };
        let trim = match last {
            '.' | ',' | ';' | ':' | '!' | '?' | '\'' | '"' => true,
            ')' => count_char(out, ')') > count_char(out, '('),
            ']' => count_char(out, ']') > count_char(out, '['),
            '}' => count_char(out, '}') > count_char(out, '{'),
            _ => false,
        };
        if !trim {
            return out;
        }
        out = &out[..out.len() - last.len_utf8()];
    }
}

fn bare_url_len(rest: &str) -> usize {
    let end = rest
        .char_indices()
        .find(|(_, c)| c.is_whitespace() || matches!(c, '<' | '>' | '"' | '`'))
        .map(|(idx, _)| idx)
        .unwrap_or(rest.len());
    trim_bare_url(&rest[..end]).len()
}

/// XML-escapes text for safe insertion into Pango markup.
pub fn escape_pango_markup(text: &str) -> String {
    let mut out = String::with_capacity(text.len());
    for ch in text.chars() {
        match ch {
            '&' => out.push_str("&amp;"),
            '<' => out.push_str("&lt;"),
            '>' => out.push_str("&gt;"),
            '"' => out.push_str("&quot;"),
            '\'' => out.push_str("&apos;"),
            _ => out.push(ch),
        }
    }
    out
}

/// Renders inline spans as escaped Pango markup with a flat code-chip span.
pub fn inline_spans_markup(spans: &[InlineSpan]) -> String {
    let mut out = String::new();
    for span in spans {
        match span {
            InlineSpan::Text(text) => out.push_str(&escape_pango_markup(text)),
            InlineSpan::Code(code) => {
                out.push_str(
                    "<span font_family=\"monospace\" foreground=\"#e4e4e7\" background=\"#161616\">",
                );
                out.push_str(&escape_pango_markup(code));
                out.push_str("</span>");
            }
            InlineSpan::Bold(inner) => {
                out.push_str("<b>");
                out.push_str(&inline_spans_markup(inner));
                out.push_str("</b>");
            }
            InlineSpan::Italic(inner) => {
                out.push_str("<i>");
                out.push_str(&inline_spans_markup(inner));
                out.push_str("</i>");
            }
            InlineSpan::Link { text, url } => {
                out.push_str("<a href=\"");
                out.push_str(&escape_pango_markup(url));
                out.push_str("\" class=\"research-link\">");
                out.push_str(&inline_spans_markup(text));
                out.push_str("</a>");
            }
        }
    }
    out
}

/// Splits a pipe-table row into trimmed cells, respecting backslash-escaped
/// pipes, optional leading/trailing pipes, and pipes inside backtick spans.
fn split_table_cells(line: &str) -> Vec<String> {
    let trimmed = line.trim();
    if trimmed.is_empty() {
        return Vec::new();
    }
    let mut cells = Vec::new();
    let mut cell = String::new();
    let mut i = if trimmed.starts_with('|') { 1 } else { 0 };
    let mut ended_with_pipe = false;
    while i < trimmed.len() {
        let rest = &trimmed[i..];
        let Some(ch) = rest.chars().next() else {
            break;
        };
        if ch == '\\' {
            let after = &rest[1..];
            match after.chars().next() {
                Some('|') => {
                    cell.push('|');
                    ended_with_pipe = false;
                    i += 2;
                }
                Some(next) => {
                    cell.push('\\');
                    cell.push(next);
                    ended_with_pipe = false;
                    i += 1 + next.len_utf8();
                }
                None => {
                    cell.push('\\');
                    ended_with_pipe = false;
                    i += 1;
                }
            }
            continue;
        }
        if ch == '`' {
            let run = rest.chars().take_while(|c| *c == '`').count();
            if let Some(close) = find_closing_backticks(&rest[run..], run) {
                let end = run + close + run;
                cell.push_str(&rest[..end]);
                ended_with_pipe = false;
                i += end;
            } else {
                for _ in 0..run {
                    cell.push('`');
                }
                ended_with_pipe = false;
                i += run;
            }
            continue;
        }
        if ch == '|' {
            cells.push(cell.trim().to_string());
            cell.clear();
            ended_with_pipe = true;
            i += 1;
            continue;
        }
        cell.push(ch);
        ended_with_pipe = false;
        i += ch.len_utf8();
    }
    if !ended_with_pipe {
        cells.push(cell.trim().to_string());
    }
    cells
}

fn parse_delimiter_row(line: &str) -> Option<Vec<Align>> {
    if !line.contains('|') {
        return None;
    }
    let cells = split_table_cells(line);
    if cells.is_empty() {
        return None;
    }
    let mut alignments = Vec::with_capacity(cells.len());
    for cell in cells {
        let cell = cell.trim();
        let (starts_colon, rest) = match cell.strip_prefix(':') {
            Some(rest) => (true, rest),
            None => (false, cell),
        };
        let (ends_colon, dashes) = match rest.strip_suffix(':') {
            Some(rest) => (true, rest),
            None => (false, rest),
        };
        if dashes.is_empty() || !dashes.chars().all(|ch| ch == '-') {
            return None;
        }
        alignments.push(match (starts_colon, ends_colon) {
            (true, true) => Align::Center,
            (true, false) => Align::Left,
            (false, true) => Align::Right,
            (false, false) => Align::None,
        });
    }
    Some(alignments)
}

fn starts_block(line: &str) -> bool {
    let trimmed = line.trim();
    fence_marker(trimmed).is_some()
        || heading_line(line).is_some()
        || is_rule(trimmed)
        || parse_list_item(line).is_some()
        || trimmed.starts_with('>')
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
                blocks.push(MarkdownBlock::Paragraph(parse_inline_spans(
                    &paragraph.join(" "),
                )));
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
                blocks.push(MarkdownBlock::Paragraph(parse_inline_spans(
                    &paragraph.join(" "),
                )));
                paragraph.clear();
            }
            i += 1;
            continue;
        }
        if let Some((level, text)) = heading_line(line) {
            if !paragraph.is_empty() {
                blocks.push(MarkdownBlock::Paragraph(parse_inline_spans(
                    &paragraph.join(" "),
                )));
                paragraph.clear();
            }
            blocks.push(MarkdownBlock::Heading {
                level,
                text: parse_inline_spans(&text),
            });
            i += 1;
            continue;
        }
        if is_rule(trimmed) {
            if !paragraph.is_empty() {
                blocks.push(MarkdownBlock::Paragraph(parse_inline_spans(
                    &paragraph.join(" "),
                )));
                paragraph.clear();
            }
            blocks.push(MarkdownBlock::Rule);
            i += 1;
            continue;
        }
        if let Some((indent, marker, text)) = parse_list_item(line) {
            if !paragraph.is_empty() {
                blocks.push(MarkdownBlock::Paragraph(parse_inline_spans(
                    &paragraph.join(" "),
                )));
                paragraph.clear();
            }
            blocks.push(MarkdownBlock::ListItem {
                indent,
                marker,
                text: parse_inline_spans(&text),
            });
            i += 1;
            continue;
        }
        if let Some(quote) = trimmed.strip_prefix('>') {
            if !paragraph.is_empty() {
                blocks.push(MarkdownBlock::Paragraph(parse_inline_spans(
                    &paragraph.join(" "),
                )));
                paragraph.clear();
            }
            blocks.push(MarkdownBlock::Quote(parse_inline_spans(
                quote.trim_start_matches('>').trim(),
            )));
            i += 1;
            continue;
        }
        if i + 1 < lines.len() && line.contains('|') {
            if let Some(alignments) = parse_delimiter_row(lines[i + 1]) {
                let header_cells = split_table_cells(line);
                if header_cells.len() == alignments.len() {
                    if !paragraph.is_empty() {
                        blocks.push(MarkdownBlock::Paragraph(parse_inline_spans(
                            &paragraph.join(" "),
                        )));
                        paragraph.clear();
                    }
                    let headers = header_cells
                        .iter()
                        .map(|cell| parse_inline_spans(cell))
                        .collect();
                    i += 2;
                    let mut rows = Vec::new();
                    while i < lines.len() {
                        let row_line = lines[i];
                        if row_line.trim().is_empty() || starts_block(row_line) {
                            break;
                        }
                        let mut cells = split_table_cells(row_line);
                        cells.truncate(alignments.len());
                        while cells.len() < alignments.len() {
                            cells.push(String::new());
                        }
                        rows.push(cells.iter().map(|cell| parse_inline_spans(cell)).collect());
                        i += 1;
                    }
                    blocks.push(MarkdownBlock::Table {
                        alignments,
                        headers,
                        rows,
                    });
                    continue;
                }
            }
        }
        paragraph.push(trimmed.to_string());
        i += 1;
    }
    if !paragraph.is_empty() {
        blocks.push(MarkdownBlock::Paragraph(parse_inline_spans(
            &paragraph.join(" "),
        )));
    }
    blocks
}

pub struct ResearchWidgets {
    pub root: gtk4::Stack,
    pub retry: gtk4::Button,
    pub report_list_box: gtk4::Box,
    pub doc_stack: gtk4::Stack,
    pub title_label: gtk4::Label,
    pub meta_label: gtk4::Label,
    pub body_box: gtk4::Box,
    pub staff_dropdown: gtk4::DropDown,
    pub staff_status_label: gtk4::Label,
    pub question_entry: gtk4::Entry,
    pub send_btn: gtk4::Button,
    pub retry_send_btn: gtk4::Button,
    pub handoff_error_label: gtk4::Label,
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
        .spacing(0)
        .hexpand(true)
        .vexpand(true)
        .css_classes(["research-content"])
        .build();

    let sidebar = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(0)
        .width_request(RESEARCH_SIDEBAR_WIDTH)
        .hexpand(false)
        .vexpand(true)
        .css_classes(["pane-overview", "research-sidebar"])
        .build();

    let sidebar_header = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .height_request(44)
        .css_classes(["pane-header", "research-sidebar-header"])
        .build();

    let sidebar_heading = gtk4::Label::builder()
        .label("RESEARCH")
        .css_classes(["section-label"])
        .halign(gtk4::Align::Start)
        .valign(gtk4::Align::Center)
        .build();
    sidebar_header.append(&sidebar_heading);

    let report_list_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(0)
        .margin_top(8)
        .margin_bottom(16)
        .css_classes(["research-list"])
        .build();

    let list_scroll = gtk4::ScrolledWindow::builder()
        .vexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::Never)
        .vscrollbar_policy(gtk4::PolicyType::Automatic)
        .min_content_height(0)
        .child(&report_list_box)
        .build();

    // Ask-staff composer stays pinned below the scrolling report list.
    let handoff_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(6)
        .margin_top(8)
        .margin_bottom(10)
        .css_classes(["research-handoff"])
        .build();
    let handoff_heading = gtk4::Label::builder()
        .label("ASK PROJECT STAFF")
        .css_classes(["section-label"])
        .halign(gtk4::Align::Start)
        .build();
    let staff_dropdown = gtk4::DropDown::from_strings(&[]);
    staff_dropdown.set_tooltip_text(Some("Ask a staff agent on the selected project"));
    let staff_status_label = gtk4::Label::builder()
        .label(staff_availability_text(StaffProbe::Unchecked))
        .css_classes(["text-dim", "mono", "research-staff-status"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .build();
    let question_entry = gtk4::Entry::builder()
        .placeholder_text("Question for project staff…")
        .css_classes(["studio-entry"])
        .hexpand(true)
        .build();
    let send_btn = gtk4::Button::builder()
        .label("Send")
        .css_classes(["studio-btn-primary"])
        .build();
    let entry_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(6)
        .build();
    entry_row.append(&question_entry);
    entry_row.append(&send_btn);
    let handoff_error_label = gtk4::Label::builder()
        .css_classes(["text-error", "mono"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .visible(false)
        .build();
    let retry_send_btn = gtk4::Button::builder()
        .label("Retry")
        .css_classes(["studio-btn"])
        .halign(gtk4::Align::Start)
        .visible(false)
        .build();
    handoff_box.append(&handoff_heading);
    handoff_box.append(&staff_dropdown);
    handoff_box.append(&staff_status_label);
    handoff_box.append(&entry_row);
    handoff_box.append(&handoff_error_label);
    handoff_box.append(&retry_send_btn);

    sidebar.append(&sidebar_header);
    sidebar.append(&list_scroll);
    sidebar.append(&handoff_box);

    let document = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(0)
        .hexpand(true)
        .vexpand(true)
        .css_classes(["research-document"])
        .build();

    let doc_header = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(12)
        .css_classes(["research-doc-header"])
        .build();

    let doc_titles = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .hexpand(true)
        .spacing(2)
        .build();

    let meta_label = gtk4::Label::builder()
        .label("")
        .css_classes(["mono-tag", "research-meta"])
        .halign(gtk4::Align::Fill)
        .xalign(0.0)
        .wrap(true)
        .build();

    let title_label = gtk4::Label::builder()
        .label("")
        .css_classes(["research-title"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .selectable(true)
        .build();

    let sidebar_toggle = gtk4::Button::builder()
        .label("Hide list")
        .css_classes(["studio-btn-quiet"])
        .valign(gtk4::Align::Start)
        .tooltip_text("Hide the report list")
        .build();
    let sidebar_for_toggle = sidebar.clone();
    let toggle_for_label = sidebar_toggle.clone();
    sidebar_toggle.connect_clicked(move |_| {
        let show = !sidebar_for_toggle.is_visible();
        sidebar_for_toggle.set_visible(show);
        toggle_for_label.set_label(if show { "Hide list" } else { "Show list" });
        toggle_for_label.set_tooltip_text(Some(if show {
            "Hide the report list"
        } else {
            "Show the report list"
        }));
    });

    doc_titles.append(&meta_label);
    doc_titles.append(&title_label);
    doc_header.append(&doc_titles);
    doc_header.append(&sidebar_toggle);
    document.append(&doc_header);

    let body_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(12)
        .hexpand(true)
        .css_classes(["research-doc-body"])
        .build();

    let scroll = gtk4::ScrolledWindow::builder()
        .hexpand(true)
        .vexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::Never)
        .child(&body_box)
        .build();

    document.append(&scroll);

    let doc_stack = gtk4::Stack::builder()
        .transition_type(gtk4::StackTransitionType::None)
        .hhomogeneous(false)
        .vhomogeneous(false)
        .hexpand(true)
        .vexpand(true)
        .build();
    doc_stack.add_named(&document, Some("document"));
    doc_stack.add_named(&empty_outer, Some("empty"));
    doc_stack.set_visible_child_name("empty");

    content.append(&sidebar);
    content.append(&doc_stack);

    root.add_named(&content, Some("content"));
    root.set_visible_child_name("content");

    ResearchWidgets {
        retry: gtk4::Button::new(),
        root,
        report_list_box,
        doc_stack,
        title_label,
        meta_label,
        body_box,
        staff_dropdown,
        staff_status_label,
        question_entry,
        send_btn,
        retry_send_btn,
        handoff_error_label,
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

fn wire_report_links(label: &gtk4::Label) {
    label.connect_activate_link(|_, uri| {
        if is_supported_link(uri)
            && gio::AppInfo::launch_default_for_uri(uri, None::<&gio::AppLaunchContext>).is_ok()
        {
            glib::Propagation::Stop
        } else {
            glib::Propagation::Proceed
        }
    });
}

fn markup_label(spans: &[InlineSpan], classes: &[&str]) -> gtk4::Label {
    let label = gtk4::Label::builder()
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .wrap_mode(gtk4::pango::WrapMode::WordChar)
        .selectable(true)
        .css_classes(classes.to_vec())
        .build();
    label.set_markup(&inline_spans_markup(spans));
    wire_report_links(&label);
    label
}

fn table_cell_label(spans: &[InlineSpan], class: &str, align: Align) -> gtk4::Label {
    let (xalign, justify) = match align {
        Align::Center => (0.5, gtk4::Justification::Center),
        Align::Right => (1.0, gtk4::Justification::Right),
        Align::Left | Align::None => (0.0, gtk4::Justification::Left),
    };
    let label = gtk4::Label::builder()
        .halign(gtk4::Align::Fill)
        .valign(gtk4::Align::Fill)
        .hexpand(true)
        .xalign(xalign)
        .yalign(0.0)
        .justify(justify)
        .wrap(true)
        .wrap_mode(gtk4::pango::WrapMode::WordChar)
        .selectable(true)
        .css_classes([class])
        .build();
    label.set_markup(&inline_spans_markup(spans));
    wire_report_links(&label);
    label
}

fn table_widget(
    alignments: &[Align],
    headers: &[Vec<InlineSpan>],
    rows: &[Vec<Vec<InlineSpan>>],
) -> gtk4::Grid {
    let grid = gtk4::Grid::builder()
        .hexpand(true)
        .halign(gtk4::Align::Fill)
        .column_homogeneous(true)
        .column_spacing(1)
        .row_spacing(1)
        .css_classes(["research-table"])
        .build();
    for (col, cell) in headers.iter().enumerate() {
        let align = alignments.get(col).copied().unwrap_or(Align::None);
        grid.attach(
            &table_cell_label(cell, "research-table-head", align),
            col as i32,
            0,
            1,
            1,
        );
    }
    for (row_idx, row) in rows.iter().enumerate() {
        for (col, cell) in row.iter().enumerate().take(alignments.len()) {
            let align = alignments.get(col).copied().unwrap_or(Align::None);
            grid.attach(
                &table_cell_label(cell, "research-table-cell", align),
                col as i32,
                row_idx as i32 + 1,
                1,
                1,
            );
        }
    }
    grid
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
            body.append(&markup_label(text, &[size]));
        }
        MarkdownBlock::Paragraph(text) => {
            body.append(&markup_label(text, &["research-paragraph"]));
        }
        MarkdownBlock::ListItem {
            indent,
            marker,
            text,
        } => {
            let mut spans = vec![InlineSpan::Text(format!("{marker} "))];
            spans.extend(text.iter().cloned());
            let label = markup_label(&spans, &["research-list-item"]);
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
            body.append(&markup_label(text, &["research-quote"]));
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
        MarkdownBlock::Table {
            alignments,
            headers,
            rows,
        } => {
            body.append(&table_widget(alignments, headers, rows));
        }
    }
}

fn document_header<'a>(
    active: &'a BoardResearch,
    report: Option<&'a crate::api::ResearchReport>,
) -> (&'a str, String) {
    let summary = &active.summary;
    // The list can advance while an older body is still visible.
    let (title, updated, bytes) = match report {
        Some(r) => (r.title.trim(), &r.updated_at, r.markdown.len() as i64),
        None => (summary.title.trim(), &summary.updated_at, summary.bytes),
    };
    (
        if title.is_empty() {
            &summary.slug
        } else {
            title
        },
        format_research_meta(&active.board_label, updated, bytes),
    )
}

impl StudioWindow {
    fn research_handoff_target(&self) -> Option<HandoffTarget> {
        let st = self.state.borrow();
        let board = st.staff_board()?;
        let name = self.research_staff_choice.borrow().clone()?;
        Some(HandoffTarget {
            board_id: board.id,
            name,
        })
    }

    pub(super) fn render_research_handoff_controls(&self) {
        let current = self.research_handoff_target();
        let draft = self.research_handoff_draft.borrow();
        let has_text = !draft.text.trim().is_empty();
        self.research
            .send_btn
            .set_sensitive(current.is_some() && !draft.sending && has_text);
        self.research
            .send_btn
            .set_label(if draft.sending { "Sending…" } else { "Send" });
        self.research.question_entry.set_sensitive(!draft.sending);
        if let Some(err) = &draft.error {
            self.research.handoff_error_label.set_text(err);
            self.research.handoff_error_label.set_visible(true);
        } else {
            self.research.handoff_error_label.set_visible(false);
        }
        let can_retry = current
            .as_ref()
            .is_some_and(|target| draft.can_retry_for(target.board_id, &target.name));
        self.research.retry_send_btn.set_visible(can_retry);
    }

    /// Refreshes the Research handoff composer: the selected project's staff
    /// list, the selected agent's availability, and any unsent draft/retry.
    pub(super) fn render_research_handoff(self: &Rc<Self>) {
        let (staff_board, has_project_filter) = {
            let st = self.state.borrow();
            (st.staff_board(), st.selected_project_filter.is_some())
        };
        let staff_names = staff_board
            .as_ref()
            .map(|b| b.staff.clone())
            .unwrap_or_default();
        let chosen = self
            .research_staff_choice
            .borrow()
            .clone()
            .filter(|name| staff_names.iter().any(|n| n == name))
            .or_else(|| {
                staff_names
                    .iter()
                    .find(|name| name.as_str() == "researcher")
                    .cloned()
            })
            .or_else(|| staff_names.first().cloned());
        *self.research_staff_choice.borrow_mut() = chosen.clone();
        let idx = chosen
            .as_ref()
            .and_then(|name| staff_names.iter().position(|n| n == name))
            .unwrap_or(0) as u32;
        self.updating_research_staff.set(true);
        super::sync_dropdown_model(
            &self.research.staff_dropdown,
            &self.research_staff_names,
            staff_names,
            idx,
        );
        self.updating_research_staff.set(false);

        let has_staff = chosen.is_some();
        let no_staff_text = if has_project_filter {
            "No staff configured for this project"
        } else {
            "Select a project to ask its staff"
        };
        self.research.staff_dropdown.set_visible(has_staff);
        if !has_staff {
            self.research.staff_status_label.set_text(no_staff_text);
            self.research.staff_status_label.set_tooltip_text(None);
        }

        let probe_key = staff_board
            .as_ref()
            .zip(chosen.as_ref())
            .map(|(board, name)| (board.id, name.clone()));
        let changed = *self.research_staff_probe_key.borrow() != probe_key;
        if changed {
            *self.research_staff_probe_key.borrow_mut() = probe_key.clone();
            self.research_staff_probe.set(if probe_key.is_some() {
                StaffProbe::Checking
            } else {
                StaffProbe::Unchecked
            });
            if let Some((board_id, name)) = probe_key.clone() {
                self.probe_research_staff(board_id, name);
            }
        }
        if let Some((_, name)) = &probe_key {
            self.research
                .staff_status_label
                .set_text(staff_availability_text(self.research_staff_probe.get()));
            self.research
                .staff_status_label
                .set_tooltip_text(Some(&format!("Project staff agent: {name}")));
        } else if !has_staff {
            self.research.staff_status_label.set_text(no_staff_text);
        }

        self.render_research_handoff_controls();
    }

    pub(super) fn select_research_staff(self: &Rc<Self>, selected: u32) {
        let name = self
            .research_staff_names
            .borrow()
            .get(selected as usize)
            .cloned();
        let Some(name) = name else { return };
        if self.research_staff_choice.borrow().as_deref() == Some(name.as_str()) {
            return;
        }
        *self.research_staff_choice.borrow_mut() = Some(name);
        *self.research_staff_probe_key.borrow_mut() = None;
        self.research_staff_probe.set(StaffProbe::Unchecked);
        self.render_research_handoff();
    }

    fn probe_research_staff(self: &Rc<Self>, board_id: i64, name: String) {
        let Some(api) = self.state.borrow().api.clone() else {
            self.research_staff_probe.set(StaffProbe::Unavailable);
            self.render_research_handoff();
            return;
        };
        let gen = self.research_staff_probe_gen.get().wrapping_add(1);
        self.research_staff_probe_gen.set(gen);
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        let lookup = name.clone();
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.staff_screen(board_id, &name, 1).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            let current = s.research_staff_probe_key.borrow().clone();
            if s.research_staff_probe_gen.get() != gen || current != Some((board_id, lookup)) {
                return;
            }
            let probe = match res {
                Ok(Ok(crate::api::StaffScreen::Running(_))) => StaffProbe::Running,
                Ok(Ok(crate::api::StaffScreen::NotRunning)) => StaffProbe::NotRunning,
                Ok(Ok(crate::api::StaffScreen::NotFound)) => StaffProbe::NotFound,
                Ok(Err(_)) | Err(_) => StaffProbe::Unavailable,
            };
            s.research_staff_probe.set(probe);
            s.render_research_handoff();
        });
    }

    pub(super) fn reprobe_research_staff(self: &Rc<Self>) {
        let key = self.research_staff_probe_key.borrow().clone();
        if let Some((board_id, name)) = key {
            self.probe_research_staff(board_id, name);
        }
    }

    pub(super) fn send_research_question(self: &Rc<Self>, retry: bool) {
        let text = self.research.question_entry.text().to_string();
        self.research_handoff_draft.borrow_mut().text = text;
        let current_target = self.research_handoff_target();
        let target = if retry {
            self.research_handoff_draft.borrow().target.clone()
        } else {
            current_target
        };
        let Some(target) = target else {
            {
                let mut draft = self.research_handoff_draft.borrow_mut();
                draft.error = Some("No project staff configured.".to_string());
                draft.target = None;
            }
            self.render_research_handoff();
            return;
        };
        let api = self.state.borrow().api.clone();
        let Some(api) = api else {
            {
                let mut draft = self.research_handoff_draft.borrow_mut();
                draft.error = Some("Not connected to the server.".to_string());
                draft.target = Some(target);
            }
            self.render_research_handoff();
            return;
        };
        let request = {
            let mut draft = self.research_handoff_draft.borrow_mut();
            let Some(request) = draft.begin(target) else {
                return;
            };
            request
        };
        self.render_research_handoff();
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        let HandoffRequest {
            target,
            text: send_text,
        } = request;
        let send_clone = send_text.clone();
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move {
                    api.send_staff(target.board_id, &target.name, &send_clone)
                        .await
                })
                .await
                .unwrap_or_else(|e| Err(e.to_string()));
            let Some(s) = weak.upgrade() else { return };
            let delivered = s.research_handoff_draft.borrow_mut().finish(res);
            if delivered {
                let current = s.research.question_entry.text();
                if current.trim() == send_text {
                    s.research.question_entry.set_text("");
                } else {
                    // Keep anything typed while the request was in flight.
                    let newer = current.to_string();
                    s.research_handoff_draft.borrow_mut().text = newer;
                }
                s.refresh_research();
            } else {
                s.research_staff_probe.set(StaffProbe::Unchecked);
                s.reprobe_research_staff();
            }
            s.render_research_handoff();
        });
    }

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
            if let Some(reports) = st
                .research_by_board
                .get(&b.id)
                .and_then(|l| l.value.as_ref())
            {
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
        self.research.root.set_visible_child_name("content");
        self.render_research_handoff();
        let reports = self.visible_research();
        let mut warnings: Vec<_> = {
            let st = self.state.borrow();
            project_boards_for(&st.boards, st.director_board.as_ref())
                .iter()
                .filter(|b| st.selected_project_filter.is_none_or(|id| id == b.id))
                .filter_map(|b| {
                    st.research_by_board.get(&b.id)?.warning(&format!(
                        "{} report list",
                        project_label(b, st.director_board.as_ref())
                    ))
                })
                .collect()
        };
        if reports.is_empty() {
            self.state.borrow_mut().research_selected = None;
            super::show_report_warning(&self.research.retry, warnings);
            self.research.doc_stack.set_visible_child_name("empty");
            // Reconnect clears the cached list key, so always empty the box:
            // stale report buttons must not linger beside the empty state.
            clear_box(&self.research.report_list_box);
            *self.last_rendered_research_list.borrow_mut() = None;
            *self.last_rendered_research_doc.borrow_mut() = None;
            return;
        }
        self.research.doc_stack.set_visible_child_name("document");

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
                        .css_classes(["research-item-title"])
                        .halign(gtk4::Align::Start)
                        .xalign(0.0)
                        .ellipsize(gtk4::pango::EllipsizeMode::End)
                        .build(),
                );
                if multi_board {
                    item_box.append(
                        &gtk4::Label::builder()
                            .label(&item.board_label)
                            .css_classes(["mono-tag", "research-item-board"])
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
            let load = st.research_reports.get(&active_key);
            warnings.extend(load.and_then(|l| l.warning("Report")));
            (
                load.and_then(|l| l.value.clone()),
                load.and_then(|l| l.error.clone()),
            )
        };
        super::show_report_warning(&self.research.retry, warnings);
        let (title, meta) = document_header(active, report.as_ref());
        self.research.title_label.set_text(title);
        self.research.meta_label.set_text(&meta);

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
}
