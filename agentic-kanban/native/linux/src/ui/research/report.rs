use super::markdown::{
    format_research_meta, inline_spans_markup, is_supported_link, parse_markdown, strip_title_line,
    Align, InlineSpan, MarkdownBlock,
};
use super::sidebar::{BoardResearch, ResearchListItemKey};
use crate::protocol::project_label;
use crate::ticket_view::parse_rfc3339_unix_nanos;
use crate::ui::{clear_box, StudioWindow, TopView};
use gtk4::prelude::*;
use gtk4::{gio, glib};
use std::rc::Rc;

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

/// Orders a board's research reports newest first by `updated_at`, then by
/// slug, matching the server's listing. The API already returns this order;
/// sorting here keeps the sidebar right even if a response is stale.
pub(super) fn sort_reports_newest_first(reports: &mut [crate::api::ResearchReportSummary]) {
    reports.sort_by(|a, b| {
        let at = parse_rfc3339_unix_nanos(&a.updated_at).unwrap_or(0);
        let bt = parse_rfc3339_unix_nanos(&b.updated_at).unwrap_or(0);
        bt.cmp(&at).then_with(|| a.slug.cmp(&b.slug))
    });
}

pub(super) fn document_header<'a>(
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
    /// Returns all research reports visible under the current project filter.
    pub(crate) fn visible_research(&self) -> Vec<BoardResearch> {
        let st = self.state.borrow();
        let projects = st.project_boards();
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
                let mut reports = reports.clone();
                sort_reports_newest_first(&mut reports);
                for summary in &reports {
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

    pub(crate) fn render_research_page(self: &Rc<Self>) {
        if self.state.borrow().top_view != TopView::Research {
            return;
        }
        self.research.root.set_visible_child_name("content");
        self.render_research_handoff();
        let reports = self.visible_research();
        let mut warnings: Vec<_> = {
            let st = self.state.borrow();
            st.project_boards()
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
