mod markdown;
mod report;
mod sidebar;
mod staff;
#[cfg(test)]
mod tests;

pub use sidebar::{
    build_research_page, ResearchListItemKey, ResearchWidgets, RESEARCH_SIDEBAR_WIDTH,
};
pub use staff::HandoffDraft;

pub(super) use super::{show_report_warning, sync_dropdown_model};

#[cfg(test)]
use crate::api::ResearchReportSummary;
#[cfg(test)]
use crate::ui::director::StaffProbe;
#[cfg(test)]
use markdown::{
    escape_pango_markup, format_research_meta, inline_spans_markup, is_supported_link,
    parse_delimiter_row, parse_inline_spans, parse_markdown, strip_title_line, Align, InlineSpan,
    MarkdownBlock,
};
#[cfg(test)]
use report::document_header;
#[cfg(test)]
use sidebar::BoardResearch;
#[cfg(test)]
use staff::{staff_availability_text, HandoffTarget};
