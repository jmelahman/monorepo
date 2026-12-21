use super::{AppState, StudioWindow, QUEUE_CHIP_COMPACT_WIDTH};
use crate::api::{
    activity_label, format_duration, worker_duration_seconds, BoardState, HarnessUsage,
    QueueSummary, QueueWorker, UsageResponse, UsageWorker,
};
use gtk4::prelude::*;

impl StudioWindow {
    pub(super) fn update_waiting_counter(&self, count: usize) {
        if count > 0 {
            self.director.strip_count_label.set_text(&count.to_string());
            self.director.strip_count_label.set_visible(true);
        } else {
            self.director.strip_count_label.set_text("");
            self.director.strip_count_label.set_visible(false);
        }
    }

    pub(super) fn queue_board_ids(st: &AppState) -> Vec<i64> {
        if let Some(bid) = st.selected_project_filter {
            return vec![bid];
        }
        let mut ids: Vec<i64> = st.project_boards().into_iter().map(|b| b.id).collect();
        if let Some(dir) = st.director_board.as_ref() {
            if !ids.contains(&dir.id) {
                ids.insert(0, dir.id);
            }
        }
        ids
    }

    pub(super) fn inbox_board_ids(st: &AppState) -> Vec<i64> {
        let mut ids = Vec::new();
        if let Some(dir) = st.director_board.as_ref() {
            ids.push(dir.id);
        }
        for b in st.project_boards() {
            if !ids.contains(&b.id) {
                ids.push(b.id);
            }
        }
        ids
    }

    pub(super) fn effective_queue_summary(st: &AppState) -> Option<QueueSummary> {
        if let Some(q) = &st.queue_summary {
            return Some(q.clone());
        }
        let ids = Self::queue_board_ids(st);
        let states: Vec<&BoardState> = ids
            .iter()
            .filter_map(|id| st.board_states.get(id))
            .collect();
        if states.is_empty() {
            return None;
        }
        let primary_id = st
            .selected_project_filter
            .or_else(|| st.director_board.as_ref().map(|b| b.id))
            .unwrap_or(states[0].board.id);
        Some(QueueSummary::from_board_states(
            primary_id,
            &states,
            st.director_status.as_ref(),
        ))
    }

    pub(super) fn render_queue_chip(&self) {
        let (summary, usage) = {
            let st = self.state.borrow();
            (Self::effective_queue_summary(&st), st.usage.clone())
        };
        for cls in [
            "queue-running",
            "queue-stalled",
            "queue-stalled-critical",
            "queue-idle",
        ] {
            self.queue_chip_btn.remove_css_class(cls);
        }
        self.usage_rings.update(usage.as_ref());
        let compact = self.queue_chip_should_compact();
        self.queue_chip_compact.set(compact);
        let Some(q) = summary else {
            self.queue_chip_label.set_text(if compact {
                "○ IDLE · Q0"
            } else {
                "○ IDLE · QUEUED 0"
            });
            self.queue_chip_btn.add_css_class("queue-idle");
            self.queue_chip_btn
                .set_tooltip_text(Some("Agent status and usage"));
            self.render_queue_popover_if_visible(None, usage.as_ref());
            return;
        };
        self.queue_chip_label.set_text(&if compact {
            q.compact_chip_label()
        } else {
            q.chip_label()
        });
        self.queue_chip_btn.add_css_class(q.chip_css_class());
        self.queue_chip_btn
            .set_tooltip_text(Some(&q.chip_tooltip()));
        self.render_queue_popover_if_visible(Some(&q), usage.as_ref());
    }

    pub(super) fn queue_chip_should_compact(&self) -> bool {
        let width = self.window.width();
        width > 0 && width < QUEUE_CHIP_COMPACT_WIDTH
    }

    fn render_queue_popover_if_visible(
        &self,
        q: Option<&QueueSummary>,
        usage: Option<&UsageResponse>,
    ) {
        if self.queue_popover.is_visible() {
            self.render_queue_popover(q, usage);
        } else {
            *self.last_queue_popover_key.borrow_mut() = None;
        }
    }

    pub(super) fn render_queue_popover(
        &self,
        q: Option<&QueueSummary>,
        usage: Option<&UsageResponse>,
    ) {
        let usage_key = usage.map(UsageResponse::popover_cache_key);
        let key = format!("{q:?}|{usage_key:?}");
        if self.last_queue_popover_key.borrow().as_deref() == Some(key.as_str()) {
            return;
        }
        *self.last_queue_popover_key.borrow_mut() = Some(key);
        let bx = &self.queue_popover_box;
        while let Some(child) = bx.first_child() {
            bx.remove(&child);
        }

        let queue_heading = gtk4::Label::builder()
            .label("AGENT STATUS")
            .css_classes(["usage-section-label"])
            .halign(gtk4::Align::Start)
            .build();
        bx.append(&queue_heading);

        if let Some(q) = q {
            let state = if q.state.is_empty() {
                "idle"
            } else {
                q.state.as_str()
            };
            let reviewing = if q.reviewing_workers > 0 {
                format!(" · {} REVIEWING", q.reviewing_workers)
            } else {
                String::new()
            };
            let state_line = gtk4::Label::builder()
                .label(format!(
                    "{} · QUEUED {} · {}/{} slots{}",
                    state.to_ascii_uppercase(),
                    q.queued(),
                    q.active_workers,
                    q.slots.max(1),
                    reviewing
                ))
                .css_classes(["usage-row"])
                .halign(gtk4::Align::Start)
                .build();
            bx.append(&state_line);
            if !q.reason.is_empty() {
                let reason = gtk4::Label::builder()
                    .label(&q.reason)
                    .css_classes(["usage-dim"])
                    .halign(gtk4::Align::Start)
                    .wrap(true)
                    .xalign(0.0)
                    .build();
                match q.stalled_session.as_ref().filter(|w| w.ticket_id > 0) {
                    Some(w) => bx.append(&self.stall_link(&reason, w, q.board_id)),
                    None => bx.append(&reason),
                }
            }
        } else {
            let idle = gtk4::Label::builder()
                .label("○ IDLE · QUEUED 0")
                .css_classes(["usage-row"])
                .halign(gtk4::Align::Start)
                .build();
            bx.append(&idle);
        }

        bx.append(&gtk4::Separator::new(gtk4::Orientation::Horizontal));

        let harness_heading = gtk4::Label::builder()
            .label("HARNESSES")
            .css_classes(["usage-section-label"])
            .halign(gtk4::Align::Start)
            .build();
        bx.append(&harness_heading);

        let harnesses: Vec<HarnessUsage> = usage.map(|u| u.harnesses.clone()).unwrap_or_default();
        if harnesses.is_empty() {
            let none = gtk4::Label::builder()
                .label("Usage unavailable (server older than this app?)")
                .css_classes(["usage-dim"])
                .halign(gtk4::Align::Start)
                .wrap(true)
                .xalign(0.0)
                .build();
            bx.append(&none);
        } else {
            for h in &harnesses {
                let entry = gtk4::Box::builder()
                    .orientation(gtk4::Orientation::Vertical)
                    .spacing(2)
                    .css_classes(["usage-row"])
                    .build();
                let row = gtk4::Box::builder()
                    .orientation(gtk4::Orientation::Horizontal)
                    .spacing(8)
                    .build();
                let chip = gtk4::Label::builder()
                    .label(h.chip_text())
                    .css_classes(if h.warning() {
                        vec!["usage-warning"]
                    } else {
                        vec!["text-primary"]
                    })
                    .halign(gtk4::Align::Start)
                    .hexpand(true)
                    .xalign(0.0)
                    .build();
                row.append(&chip);
                if let Some(freshness) = h.freshness_text() {
                    let tag = gtk4::Label::builder()
                        .label(freshness)
                        .css_classes(["usage-dim"])
                        .halign(gtk4::Align::End)
                        .build();
                    row.append(&tag);
                }
                entry.append(&row);
                for window in h.window_rows() {
                    let detail = gtk4::Box::builder()
                        .orientation(gtk4::Orientation::Vertical)
                        .spacing(0)
                        .margin_start(8)
                        .css_classes(["usage-dim"])
                        .build();
                    let top = gtk4::Box::builder()
                        .orientation(gtk4::Orientation::Horizontal)
                        .spacing(8)
                        .build();
                    let window_label = gtk4::Label::builder()
                        .label(&window.label)
                        .halign(gtk4::Align::Start)
                        .build();
                    let (pct, rest) = window.text.split_once(" · ").unwrap_or((&window.text, ""));
                    let window_pct = gtk4::Label::builder()
                        .label(pct)
                        .halign(gtk4::Align::End)
                        .hexpand(true)
                        .xalign(1.0)
                        .build();
                    top.append(&window_label);
                    top.append(&window_pct);
                    detail.append(&top);
                    if !rest.is_empty() {
                        let window_meta = gtk4::Label::builder()
                            .label(rest)
                            .halign(gtk4::Align::End)
                            .xalign(1.0)
                            .build();
                        detail.append(&window_meta);
                    }
                    entry.append(&detail);
                }
                entry.set_tooltip_text(Some(&h.tooltip()));
                bx.append(&entry);
            }
        }

        bx.append(&gtk4::Separator::new(gtk4::Orientation::Horizontal));

        let mut groups = usage.map(UsageResponse::worker_groups).unwrap_or_default();
        if groups.is_empty() {
            if let Some(q) = q {
                groups = q.fallback_worker_groups();
            }
        }
        let worker_count: usize = groups.iter().map(|g| g.workers.len()).sum();
        let workers_heading = gtk4::Label::builder()
            .label(format!("RUNNING WORKERS · {worker_count}"))
            .css_classes(["usage-section-label"])
            .halign(gtk4::Align::Start)
            .build();
        bx.append(&workers_heading);

        if groups.is_empty() {
            let none = gtk4::Label::builder()
                .label("No running workers")
                .css_classes(["usage-dim"])
                .halign(gtk4::Align::Start)
                .build();
            bx.append(&none);
        } else {
            for group in groups {
                let group_label = gtk4::Label::builder()
                    .label(format!("{} · {}", group.label, group.workers.len()))
                    .css_classes(["usage-dim"])
                    .halign(gtk4::Align::Start)
                    .build();
                bx.append(&group_label);
                for w in group.workers {
                    bx.append(&self.worker_row(&w));
                }
            }
        }
    }

    /// The stall reason as a link to the ticket it names.
    fn stall_link(
        &self,
        reason: &gtk4::Label,
        w: &QueueWorker,
        summary_board_id: i64,
    ) -> gtk4::Button {
        let btn = gtk4::Button::builder()
            .child(reason)
            .css_classes(["usage-worker-row"])
            .tooltip_text("Open this ticket")
            .build();
        let board_id = if w.board_id > 0 {
            w.board_id
        } else {
            summary_board_id
        };
        let ticket_id = w.ticket_id;
        let weak = self.self_weak.clone();
        btn.connect_clicked(move |_| {
            let Some(s) = weak.upgrade() else { return };
            if board_id > 0 {
                s.queue_popover.popdown();
                s.open_ticket(board_id, ticket_id, None);
            }
        });
        btn
    }

    fn worker_row(&self, w: &UsageWorker) -> gtk4::Button {
        let row = gtk4::Box::builder()
            .orientation(gtk4::Orientation::Vertical)
            .spacing(2)
            .build();
        let title_text = if !w.title.is_empty() {
            w.title.clone()
        } else if !w.slug.is_empty() {
            w.slug.clone()
        } else {
            format!("Session {}", w.session_id)
        };
        let title = gtk4::Label::builder()
            .label(&title_text)
            .css_classes(["usage-worker-title"])
            .halign(gtk4::Align::Start)
            .xalign(0.0)
            .ellipsize(gtk4::pango::EllipsizeMode::End)
            .max_width_chars(44)
            .build();
        let meta_parts: Vec<String> = vec![
            w.project.clone(),
            activity_label(&w.activity, &w.column),
            format_duration(worker_duration_seconds(w)),
        ]
        .into_iter()
        .filter(|s| !s.is_empty())
        .collect();
        let meta = gtk4::Label::builder()
            .label(meta_parts.join(" · "))
            .css_classes(["usage-worker-meta"])
            .halign(gtk4::Align::Start)
            .xalign(0.0)
            .ellipsize(gtk4::pango::EllipsizeMode::End)
            .max_width_chars(52)
            .build();
        row.append(&title);
        row.append(&meta);

        let btn = gtk4::Button::builder()
            .child(&row)
            .css_classes(["usage-worker-row"])
            .tooltip_text("Open this ticket")
            .build();
        let board_id = w.board_id;
        let ticket_id = w.ticket_id;
        let weak = self.self_weak.clone();
        btn.connect_clicked(move |_| {
            let Some(s) = weak.upgrade() else { return };
            if ticket_id > 0 && board_id > 0 {
                s.queue_popover.popdown();
                s.open_ticket(board_id, ticket_id, None);
            }
        });
        btn
    }
}
