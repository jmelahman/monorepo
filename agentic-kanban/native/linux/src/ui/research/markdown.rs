use crate::ui::progress::format_short_date;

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

pub(super) fn is_supported_link(url: &str) -> bool {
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

pub(super) fn parse_delimiter_row(line: &str) -> Option<Vec<Align>> {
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
