use crate::api::{attachment_path, ProgressStill};
use crate::protocol::project_boards_for;
use crate::ui::{sync_dropdown_model, ProgressThumbKey, StudioWindow, TopView};
use gtk4::prelude::*;
use std::collections::HashMap;
use std::rc::Rc;

/// A progress still paired with the board it belongs to.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct BoardProgressStill {
    pub board_id: i64,
    pub still: ProgressStill,
}

/// Stills grouped by case-insensitive camera caption.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct CaptionGroup {
    pub key: String,
    pub label: String,
    pub items: Vec<BoardProgressStill>,
}

/// Groups captioned stills by normalized caption (case-insensitive, trimmed),
/// skipping empty captions and preserving first-seen order.
pub fn group_stills_by_caption(stills: &[BoardProgressStill]) -> Vec<CaptionGroup> {
    let mut index_by_key: HashMap<String, usize> = HashMap::new();
    let mut groups: Vec<CaptionGroup> = Vec::new();
    for item in stills {
        let trimmed = item.still.caption.trim();
        if trimmed.is_empty() {
            continue;
        }
        let key = trimmed.to_ascii_lowercase();
        if let Some(&idx) = index_by_key.get(&key) {
            groups[idx].items.push(item.clone());
        } else {
            let idx = groups.len();
            index_by_key.insert(key.clone(), idx);
            groups.push(CaptionGroup {
                key,
                label: trimmed.to_string(),
                items: vec![item.clone()],
            });
        }
    }
    groups
}

/// Returns the display version label for a still (its `group`, or `v{idx+1}`).
pub fn version_label(still: &ProgressStill, idx: usize) -> String {
    let trimmed = still.group.trim();
    if trimmed.is_empty() {
        format!("v{}", idx + 1)
    } else {
        trimmed.to_string()
    }
}

/// Formats an RFC3339/ISO-8601 timestamp like `2026-12-15T20:10:00Z` as `Dec 15, 2026`.
pub fn format_short_date(iso: &str) -> String {
    let date_part = iso.split('T').next().unwrap_or(iso).trim();
    let mut parts = date_part.split('-');
    let (Some(year), Some(month_s), Some(day_s)) = (parts.next(), parts.next(), parts.next())
    else {
        return String::new();
    };
    let (Ok(month), Ok(day)) = (month_s.parse::<usize>(), day_s.parse::<u32>()) else {
        return String::new();
    };
    const MONTHS: [&str; 12] = [
        "Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec",
    ];
    let Some(month_name) = month.checked_sub(1).and_then(|i| MONTHS.get(i)) else {
        return String::new();
    };
    format!("{month_name} {day}, {year}")
}

pub struct ProgressWidgets {
    pub root: gtk4::Stack,
    pub title_label: gtk4::Label,
    pub camera_dropdown: gtk4::DropDown,
    pub stage_picture: gtk4::Picture,
    pub stage_badge: gtk4::Label,
    pub stage_empty_label: gtk4::Label,
    pub meta_version_label: gtk4::Label,
    pub meta_title_label: gtk4::Label,
    pub meta_date_label: gtk4::Label,
    pub meta_slug_label: gtk4::Label,
    pub prev_btn: gtk4::Button,
    pub next_btn: gtk4::Button,
    pub scrubber_row: gtk4::Box,
    pub scrubber: gtk4::Scale,
    pub scrubber_count_label: gtk4::Label,
    pub thumbs_box: gtk4::FlowBox,
}

pub fn build_progress_page() -> ProgressWidgets {
    let root = gtk4::Stack::builder()
        .transition_type(gtk4::StackTransitionType::None)
        .hhomogeneous(false)
        .vhomogeneous(false)
        .hexpand(true)
        .vexpand(true)
        .css_classes(["pane-progress"])
        .build();

    // Graceful empty state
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
        .label("No progress yet")
        .css_classes(["placeholder-heading"])
        .halign(gtk4::Align::Start)
        .build();

    let empty_desc = gtk4::Label::builder()
        .label("When a ticket attaches stills of the same view (for example the coast descent) across versions, they line up here as a timeline.")
        .css_classes(["text-dim", "mono"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .max_width_chars(68)
        .build();

    let empty_hint = gtk4::Label::builder()
        .label("Attach images to a ticket with the same caption and a group per version:")
        .css_classes(["text-dim", "mono"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .max_width_chars(68)
        .build();

    let empty_cmd = gtk4::Label::builder()
        .label("kanban files attach SLUG PATH --caption \"coast descent\" --group v12")
        .css_classes(["studio-code-block", "mono"])
        .halign(gtk4::Align::Fill)
        .xalign(0.0)
        .selectable(true)
        .wrap(true)
        .build();

    empty_outer.append(&empty_heading);
    empty_outer.append(&empty_desc);
    empty_outer.append(&empty_hint);
    empty_outer.append(&empty_cmd);

    // Populated content view
    let content = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(16)
        .hexpand(true)
        .vexpand(true)
        .css_classes(["progress-content"])
        .build();

    // Header row: camera title + subtitle + camera selector dropdown
    let header_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(14)
        .valign(gtk4::Align::Center)
        .build();

    let title_label = gtk4::Label::builder()
        .label("Progress")
        .css_classes(["screen-title"])
        .halign(gtk4::Align::Start)
        .build();

    let subtitle_label = gtk4::Label::builder()
        .label("the same camera, every version")
        .css_classes(["screen-subtitle"])
        .halign(gtk4::Align::Start)
        .build();

    let header_spacer = gtk4::Box::builder().hexpand(true).build();

    let camera_dropdown = gtk4::DropDown::from_strings(&["All cameras"]);
    camera_dropdown.add_css_class("overview-filter-dropdown");
    camera_dropdown.set_valign(gtk4::Align::Center);
    camera_dropdown.set_tooltip_text(Some("Choose camera"));
    camera_dropdown.set_visible(false);

    header_row.append(&title_label);
    header_row.append(&subtitle_label);
    header_row.append(&header_spacer);
    header_row.append(&camera_dropdown);

    // Stage row: 16:9 main still on left, metadata + prev/next on right
    let stage_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(20)
        .hexpand(true)
        .build();

    let stage_picture = gtk4::Picture::builder()
        .can_shrink(true)
        .content_fit(gtk4::ContentFit::Cover)
        .hexpand(true)
        .vexpand(true)
        .build();

    let stage_empty_label = gtk4::Label::builder()
        .label("Loading still…")
        .css_classes(["mono", "text-dim"])
        .halign(gtk4::Align::Center)
        .valign(gtk4::Align::Center)
        .build();

    let stage_badge = gtk4::Label::builder()
        .label("")
        .css_classes(["image-caption-overlay", "mono"])
        .halign(gtk4::Align::Fill)
        .valign(gtk4::Align::End)
        .xalign(0.0)
        .build();

    let stage_overlay = gtk4::Overlay::new();
    stage_overlay.set_child(Some(&stage_picture));
    stage_overlay.add_overlay(&stage_empty_label);
    stage_overlay.add_overlay(&stage_badge);
    stage_overlay.add_css_class("still-frame");

    let stage_aspect = gtk4::AspectFrame::builder()
        .ratio(16.0 / 9.0)
        .obey_child(false)
        .xalign(0.0)
        .yalign(0.0)
        .hexpand(true)
        .width_request(820)
        .height_request(460)
        .child(&stage_overlay)
        .build();

    let meta_col = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(8)
        .valign(gtk4::Align::Start)
        .width_request(280)
        .css_classes(["progress-meta-col"])
        .build();

    let meta_version_label = gtk4::Label::builder()
        .label("")
        .css_classes(["mono", "text-secondary"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .build();

    let meta_title_label = gtk4::Label::builder()
        .label("")
        .css_classes(["progress-meta-title"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .build();

    let meta_date_label = gtk4::Label::builder()
        .label("")
        .css_classes(["mono", "text-dim"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .build();

    let meta_slug_label = gtk4::Label::builder()
        .label("")
        .css_classes(["mono-tag"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .build();

    let nav_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(8)
        .margin_top(12)
        .build();
    let prev_btn = gtk4::Button::builder()
        .label("← Prev")
        .css_classes(["studio-btn"])
        .build();
    let next_btn = gtk4::Button::builder()
        .label("Next →")
        .css_classes(["studio-btn"])
        .build();
    nav_row.append(&prev_btn);
    nav_row.append(&next_btn);

    meta_col.append(&meta_version_label);
    meta_col.append(&meta_title_label);
    meta_col.append(&meta_date_label);
    meta_col.append(&meta_slug_label);
    meta_col.append(&nav_row);

    stage_row.append(&stage_aspect);
    stage_row.append(&meta_col);

    // Version scrubber row
    let scrubber_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(12)
        .valign(gtk4::Align::Center)
        .css_classes(["progress-scrubber-row"])
        .build();

    let scrubber_label = gtk4::Label::builder()
        .label("TIMELINE")
        .css_classes(["mono-tag"])
        .build();

    let scrubber = gtk4::Scale::with_range(gtk4::Orientation::Horizontal, 0.0, 1.0, 1.0);
    scrubber.set_draw_value(false);
    scrubber.set_hexpand(true);
    scrubber.set_round_digits(0);
    scrubber.add_css_class("studio-scale");

    let scrubber_count_label = gtk4::Label::builder()
        .label("1 / 1")
        .css_classes(["mono", "text-dim"])
        .build();

    scrubber_row.append(&scrubber_label);
    scrubber_row.append(&scrubber);
    scrubber_row.append(&scrubber_count_label);

    // Thumbnail timeline strip
    let thumbs_box = gtk4::FlowBox::builder()
        .selection_mode(gtk4::SelectionMode::None)
        .homogeneous(true)
        .min_children_per_line(5)
        .max_children_per_line(5)
        .column_spacing(10)
        .row_spacing(10)
        .halign(gtk4::Align::Start)
        .valign(gtk4::Align::Start)
        .build();

    content.append(&header_row);
    content.append(&stage_row);
    content.append(&scrubber_row);
    content.append(&thumbs_box);

    let scroll = gtk4::ScrolledWindow::builder()
        .hexpand(true)
        .vexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::Never)
        .child(&content)
        .build();

    root.add_named(&empty_outer, Some("empty"));
    root.add_named(&scroll, Some("content"));
    root.set_visible_child_name("empty");

    ProgressWidgets {
        root,
        title_label,
        camera_dropdown,
        stage_picture,
        stage_badge,
        stage_empty_label,
        meta_version_label,
        meta_title_label,
        meta_date_label,
        meta_slug_label,
        prev_btn,
        next_btn,
        scrubber_row,
        scrubber,
        scrubber_count_label,
        thumbs_box,
    }
}

impl StudioWindow {
    /// Returns all progress stills visible under the current project filter.
    pub(super) fn visible_progress_stills(&self) -> Vec<BoardProgressStill> {
        let st = self.state.borrow();
        let projects = project_boards_for(&st.boards, st.director_board.as_ref());
        let mut out = Vec::new();
        for b in projects {
            if let Some(fid) = st.selected_project_filter {
                if b.id != fid {
                    continue;
                }
            }
            if let Some(stills) = st.progress_by_board.get(&b.id) {
                for s in stills {
                    out.push(BoardProgressStill {
                        board_id: b.id,
                        still: s.clone(),
                    });
                }
            }
        }
        out
    }

    pub(super) fn render_progress_page(self: &Rc<Self>) {
        if self.state.borrow().top_view != TopView::Progress {
            return;
        }
        let stills = self.visible_progress_stills();
        let groups = group_stills_by_caption(&stills);
        if groups.is_empty() {
            self.progress.root.set_visible_child_name("empty");
            return;
        }
        self.progress.root.set_visible_child_name("content");

        // Resolve active camera group
        let active_key = {
            let mut st = self.state.borrow_mut();
            let chosen = st
                .progress_selected_camera
                .as_deref()
                .filter(|k| groups.iter().any(|g| g.key == *k))
                .map(str::to_string)
                .unwrap_or_else(|| groups[0].key.clone());
            st.progress_selected_camera = Some(chosen.clone());
            chosen
        };

        // Sync camera dropdown (only replace model when labels change)
        *self.updating_progress_camera.borrow_mut() = true;
        let labels: Vec<String> = groups
            .iter()
            .map(|g| format!("{} ({})", g.label, g.items.len()))
            .collect();
        let keys: Vec<String> = groups.iter().map(|g| g.key.clone()).collect();
        let active_group_idx = keys.iter().position(|k| k == &active_key).unwrap_or(0);
        *self.progress_camera_keys.borrow_mut() = keys;
        sync_dropdown_model(
            &self.progress.camera_dropdown,
            &self.progress_camera_labels,
            labels,
            active_group_idx as u32,
        );
        self.progress.camera_dropdown.set_visible(groups.len() > 1);
        *self.updating_progress_camera.borrow_mut() = false;

        let active_group = &groups[active_group_idx];
        let items = &active_group.items;
        let version_idx = {
            let mut st = self.state.borrow_mut();
            let idx = st
                .progress_selected_version
                .filter(|&i| i < items.len())
                .unwrap_or_else(|| items.len().saturating_sub(1));
            st.progress_selected_version = Some(idx);
            idx
        };

        let chosen = &items[version_idx];
        let v_name = version_label(&chosen.still, version_idx);

        self.progress.title_label.set_text(&active_group.label);
        self.progress.stage_badge.set_text(&v_name);
        self.progress.meta_version_label.set_text(&v_name);
        self.progress.meta_title_label.set_text(&chosen.still.title);

        let formatted_date = format_short_date(&chosen.still.added);
        self.progress.meta_date_label.set_text(&formatted_date);
        self.progress
            .meta_date_label
            .set_visible(!formatted_date.is_empty());

        self.progress.meta_slug_label.set_text(&chosen.still.slug);
        self.progress
            .meta_slug_label
            .set_visible(!chosen.still.slug.is_empty());

        self.progress.prev_btn.set_sensitive(version_idx > 0);
        self.progress
            .next_btn
            .set_sensitive(version_idx + 1 < items.len());
        self.progress.prev_btn.set_visible(items.len() > 1);
        self.progress.next_btn.set_visible(items.len() > 1);

        // Load main stage image
        let stage_path = attachment_path(chosen.board_id, &chosen.still.slug, chosen.still.index);
        self.load_image_into_picture(
            &stage_path,
            &self.progress.stage_picture,
            Some(&self.progress.stage_empty_label),
        );

        // Sync scrubber (avoid redundant adjustment/value churn)
        *self.updating_progress_scrubber.borrow_mut() = true;
        if items.len() > 1 {
            self.progress.scrubber_row.set_visible(true);
            let upper = (items.len() - 1) as f64;
            let adj = self.progress.scrubber.adjustment();
            if (adj.upper() - upper).abs() > f64::EPSILON || adj.lower().abs() > f64::EPSILON {
                self.progress.scrubber.set_range(0.0, upper);
            }
            let target_val = version_idx as f64;
            if (self.progress.scrubber.value() - target_val).abs() > f64::EPSILON {
                self.progress.scrubber.set_value(target_val);
            }
            self.progress.scrubber_count_label.set_text(&format!(
                "{} / {}",
                version_idx + 1,
                items.len()
            ));
        } else {
            self.progress.scrubber_row.set_visible(false);
        }
        *self.updating_progress_scrubber.borrow_mut() = false;

        // Rebuild thumbnail strip only when items or active selection changed
        let thumb_keys: Vec<ProgressThumbKey> = items
            .iter()
            .enumerate()
            .map(|(idx, item)| ProgressThumbKey {
                board_id: item.board_id,
                slug: item.still.slug.clone(),
                index: item.still.index,
                version: version_label(&item.still, idx),
                title: item.still.title.clone(),
                is_current: idx == version_idx,
            })
            .collect();

        if self.last_rendered_progress_thumbs.borrow().as_ref() == Some(&thumb_keys) {
            return;
        }
        *self.last_rendered_progress_thumbs.borrow_mut() = Some(thumb_keys.clone());
        while let Some(child) = self.progress.thumbs_box.first_child() {
            self.progress.thumbs_box.remove(&child);
        }

        for (idx, item) in thumb_keys.iter().enumerate() {
            let card_box = gtk4::Box::builder()
                .orientation(gtk4::Orientation::Vertical)
                .spacing(0)
                .build();

            let pic = gtk4::Picture::builder()
                .can_shrink(true)
                .content_fit(gtk4::ContentFit::Cover)
                .width_request(192)
                .height_request(108)
                .css_classes(["still-thumb-frame"])
                .build();

            let lbl = gtk4::Label::builder()
                .label(&item.version)
                .css_classes(["mono", "progress-thumb-label"])
                .halign(gtk4::Align::Start)
                .xalign(0.0)
                .ellipsize(gtk4::pango::EllipsizeMode::End)
                .build();

            card_box.append(&pic);
            card_box.append(&lbl);

            let btn = gtk4::Button::builder()
                .child(&card_box)
                .css_classes(if item.is_current {
                    vec!["progress-thumb", "progress-thumb-active"]
                } else {
                    vec!["progress-thumb"]
                })
                .tooltip_text(format!("{} — {}", item.version, item.title))
                .build();

            let weak = Rc::downgrade(self);
            btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.state.borrow_mut().progress_selected_version = Some(idx);
                    s.render_progress_page();
                }
            });

            let thumb_path = attachment_path(item.board_id, &item.slug, item.index);
            self.load_image_into_picture(&thumb_path, &pic, None);

            self.progress.thumbs_box.append(&btn);
        }
    }

    pub(super) fn step_progress_version(self: &Rc<Self>, delta: isize) {
        let stills = self.visible_progress_stills();
        let groups = group_stills_by_caption(&stills);
        let active_key = self.state.borrow().progress_selected_camera.clone();
        let Some(group) = active_key
            .as_deref()
            .and_then(|k| groups.iter().find(|g| g.key == k))
            .or_else(|| groups.first())
        else {
            return;
        };
        if group.items.is_empty() {
            return;
        }
        let cur = self
            .state
            .borrow()
            .progress_selected_version
            .unwrap_or_else(|| group.items.len() - 1);
        let next = (cur as isize + delta).clamp(0, (group.items.len() - 1) as isize) as usize;
        if next != cur {
            self.state.borrow_mut().progress_selected_version = Some(next);
            self.render_progress_page();
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn sample_still(board_id: i64, slug: &str, caption: &str, group: &str) -> BoardProgressStill {
        BoardProgressStill {
            board_id,
            still: ProgressStill {
                slug: slug.to_string(),
                title: format!("Title {slug}"),
                index: 0,
                caption: caption.to_string(),
                group: group.to_string(),
                added: "2026-12-15T20:10:00Z".to_string(),
            },
        }
    }

    #[test]
    fn groups_stills_case_insensitively_and_skips_blank_captions() {
        let stills = vec![
            sample_still(1, "a", "Coast descent", "v1"),
            sample_still(1, "b", "   ", "v1"),
            sample_still(1, "c", "coast descent ", "v2"),
            sample_still(2, "d", "Harbour overlook", "v1"),
        ];
        let groups = group_stills_by_caption(&stills);
        assert_eq!(groups.len(), 2);
        assert_eq!(groups[0].key, "coast descent");
        assert_eq!(groups[0].label, "Coast descent");
        assert_eq!(groups[0].items.len(), 2);
        assert_eq!(groups[1].key, "harbour overlook");
        assert_eq!(groups[1].items.len(), 1);
    }

    #[test]
    fn version_label_falls_back_to_v_index() {
        let s1 = sample_still(1, "a", "cam", "v12").still;
        assert_eq!(version_label(&s1, 0), "v12");
        let s2 = sample_still(1, "a", "cam", "  ").still;
        assert_eq!(version_label(&s2, 2), "v3");
    }

    #[test]
    fn format_short_date_handles_rfc3339_and_invalid() {
        assert_eq!(format_short_date("2026-12-15T20:10:00Z"), "Dec 15, 2026");
        assert_eq!(format_short_date("2026-01-05"), "Jan 5, 2026");
        assert_eq!(format_short_date("not-a-date"), "");
    }
}
