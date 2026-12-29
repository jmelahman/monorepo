use crate::api::{attachment_thumb_path, attachment_versioned_path};
use crate::ui::progress_compare::CompareMode;
use crate::ui::{ProgressThumbKey, StudioWindow, TopView};
use gtk4::prelude::*;
use gtk4::{gdk, glib};
use std::rc::Rc;

use super::layout::{PreviewPair, FILM_THUMB_SIZE, SIDEBAR_THUMB_SIZE};
use super::model::{plural, thumb_key};
use super::widgets::{pair_side, sidebar_row, LazyThumb};
use super::{
    camera_pairs, clamp_thumb_zoom, format_short_date, group_stills_by_caption, sidebar_entries,
    still_box, version_label, CaptionGroup, ProgressStripKey, THUMB_ZOOM_STEPS,
};

impl StudioWindow {
    pub(crate) fn render_progress_page(self: &Rc<Self>) {
        if self.state.borrow().top_view != TopView::Progress {
            return;
        }
        let stills = self.visible_progress_stills();
        let p = &self.progress;
        if p.selection.active.get() && !p.deleting.get() && !p.delete_modal.is_open() {
            p.selection
                .selected
                .borrow_mut()
                .retain(|item| stills.contains(item));
        }
        let groups = group_stills_by_caption(&stills);
        if groups.is_empty() {
            self.unload_all_progress_thumbs();
            self.progress.root.set_visible_child_name("empty");
            return;
        }

        // A selected camera that still exists opens large; otherwise the grid.
        let active_idx = {
            let mut st = self.state.borrow_mut();
            let idx = st
                .progress_selected_camera
                .as_deref()
                .and_then(|k| groups.iter().position(|g| g.key == k));
            if idx.is_none() {
                st.progress_selected_camera = None;
                st.progress_selected_version = None;
            }
            idx
        };
        self.progress.root.set_visible_child_name("content");
        self.render_progress_sidebar(&groups, active_idx.map(|i| groups[i].key.as_str()));
        match active_idx {
            Some(idx) => {
                self.unload_thumb_list(&self.progress.grid_thumbs);
                self.progress.view_stack.set_visible_child_name("detail");
                self.render_progress_detail(&groups[idx]);
            }
            None => {
                self.unload_thumb_list(&self.progress.film_thumbs);
                self.unload_progress_detail_pictures();
                self.progress.view_stack.set_visible_child_name("grid");
                self.render_progress_grid(&groups);
            }
        }
        self.sync_progress_selection();
        self.schedule_progress_thumb_sync();
    }

    /// Rebuilds the camera sidebar when its rows or selection changed.
    fn render_progress_sidebar(self: &Rc<Self>, groups: &[CaptionGroup], selected: Option<&str>) {
        let entries = sidebar_entries(groups, selected);
        let list = &self.progress.camera_list_box;
        let same_rows = match self.last_rendered_progress_sidebar.borrow().as_ref() {
            Some(last) if *last == entries => return,
            Some(last) => last.same_rows(&entries),
            None => false,
        };
        *self.last_rendered_progress_sidebar.borrow_mut() = Some(entries.clone());
        if same_rows {
            // Only the selection moved: restyle the rows in place so the
            // list keeps its scroll position.
            let mut child = list.first_child();
            for on in entries.selection() {
                let Some(row) = child else { break };
                if on {
                    row.add_css_class("research-item-selected");
                } else {
                    row.remove_css_class("research-item-selected");
                }
                child = row.next_sibling();
            }
            return;
        }
        self.clear_thumb_list(&self.progress.sidebar_thumbs);
        while let Some(child) = list.first_child() {
            list.remove(&child);
        }
        let (thumb_w, thumb_h) = SIDEBAR_THUMB_SIZE;
        let mut lazy_thumbs = Vec::with_capacity(entries.cameras.len());

        // "All cameras" gets a glyph in a thumbnail-sized box, so every
        // row's tile and text line up.
        let all_tile = still_box(thumb_w, thumb_h);
        all_tile.root.set_hexpand(false);
        all_tile.root.set_halign(gtk4::Align::Start);
        all_tile.root.set_valign(gtk4::Align::Center);
        all_tile.picture.set_visible(false);
        all_tile.overlay.remove_css_class("still-frame");
        all_tile.overlay.add_css_class("still-thumb-frame");
        all_tile.overlay.add_css_class("progress-side-all-tile");
        all_tile.overlay.add_overlay(
            &gtk4::Label::builder()
                .label("▦")
                .halign(gtk4::Align::Center)
                .valign(gtk4::Align::Center)
                .build(),
        );
        let all_btn = sidebar_row(
            &all_tile.root,
            "All cameras",
            &plural(entries.cameras.len(), "camera", "cameras"),
            entries.all_selected,
        );
        let weak = Rc::downgrade(self);
        all_btn.connect_clicked(move |_| {
            if let Some(s) = weak.upgrade() {
                s.open_progress_camera(None);
            }
        });
        list.append(&all_btn);

        for cam in &entries.cameras {
            let thumb = still_box(thumb_w, thumb_h);
            thumb.root.set_hexpand(false);
            thumb.root.set_halign(gtk4::Align::Start);
            thumb.root.set_valign(gtk4::Align::Center);
            thumb.overlay.remove_css_class("still-frame");
            thumb.overlay.add_css_class("still-thumb-frame");
            let btn = sidebar_row(
                &thumb.root,
                &cam.label,
                &plural(cam.versions, "version", "versions"),
                cam.selected,
            );
            btn.set_tooltip_text(Some(&format!(
                "{} — latest {}",
                cam.label, cam.latest.version
            )));
            let weak = Rc::downgrade(self);
            let key = cam.key.clone();
            btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.open_progress_camera(Some(key.clone()));
                }
            });
            if cam.latest.still.still.is_video() {
                thumb.picture.set_visible(false);
                thumb.overlay.add_overlay(
                    &gtk4::Label::builder()
                        .label("▶")
                        .halign(gtk4::Align::Center)
                        .valign(gtk4::Align::Center)
                        .build(),
                );
            } else {
                let scale = thumb.picture.scale_factor().max(1) as u32;
                let path = attachment_thumb_path(
                    cam.latest.board_id,
                    &cam.latest.slug,
                    cam.latest.index,
                    (thumb_w.max(1) as u32).saturating_mul(scale),
                    &cam.latest.still.still.hash,
                );
                lazy_thumbs.push(LazyThumb {
                    anchor: btn.clone().upcast(),
                    picture: thumb.picture.clone(),
                    path,
                });
            }
            list.append(&btn);
        }
        *self.progress.sidebar_thumbs.borrow_mut() = lazy_thumbs;
    }

    /// Resizes just the preview stills in place and saves the zoom step.
    pub(crate) fn set_progress_zoom(self: &Rc<Self>, step: i32) {
        let zoom = clamp_thumb_zoom(step);
        let p = &self.progress;
        p.updating_zoom.set(true);
        p.zoom_scale.set_value(f64::from(zoom));
        p.updating_zoom.set(false);
        p.zoom_out_btn.set_sensitive(zoom > 0);
        p.zoom_in_btn.set_sensitive(zoom + 1 < THUMB_ZOOM_STEPS);
        if zoom == p.zoom.get() {
            return;
        }
        p.zoom.set(zoom);

        p.resize_previews(zoom);
        self.schedule_progress_thumb_sync();

        let mut st = self.state.borrow_mut();
        st.config.progress_thumb_zoom = Some(zoom);
        let _ = st.config.save();
    }

    fn render_progress_grid(self: &Rc<Self>, groups: &[CaptionGroup]) {
        let pairs = camera_pairs(groups);
        self.progress
            .grid_count_label
            .set_text(&plural(pairs.len(), "camera", "cameras"));

        // Rebuild only when the pairs changed; images come from the cache.
        if self.last_rendered_progress_pairs.borrow().as_ref() == Some(&pairs) {
            return;
        }
        *self.last_rendered_progress_pairs.borrow_mut() = Some(pairs.clone());

        self.clear_thumb_list(&self.progress.grid_thumbs);
        let zoom = self.progress.zoom.get();
        let mut previews = Vec::with_capacity(pairs.len());
        let mut cards = Vec::with_capacity(pairs.len());
        let mut lazy_thumbs = Vec::with_capacity(pairs.len().saturating_mul(2));
        for pair in &pairs {
            let card = gtk4::Box::builder()
                .orientation(gtk4::Orientation::Vertical)
                .spacing(10)
                .hexpand(true)
                .valign(gtk4::Align::Start)
                .build();

            let head = gtk4::Box::builder()
                .orientation(gtk4::Orientation::Horizontal)
                .spacing(10)
                .build();
            let title = gtk4::Label::builder()
                .label(&pair.label)
                .css_classes(["progress-pair-title"])
                // Let the stills, not the longest camera name, size the columns.
                .max_width_chars(1)
                .xalign(0.0)
                .hexpand(true)
                .ellipsize(gtk4::pango::EllipsizeMode::End)
                .build();
            let versions = plural(pair.versions, "version", "versions");
            let count = gtk4::Label::builder()
                .label(&versions)
                .margin_end(22)
                .css_classes(["mono", "text-dim"])
                .build();
            head.append(&title);
            head.append(&count);

            let sides = gtk4::Box::builder()
                .orientation(gtk4::Orientation::Vertical)
                .spacing(8)
                .valign(gtk4::Align::Start)
                .build();
            let mut frames = Vec::with_capacity(2);
            let stills = pair.before.iter().map(|item| ("FIRST", item));
            for (tag, item) in stills.chain([("LATEST", &pair.after)]) {
                let (row, picture, frame, overlay) = pair_side(tag, item, zoom);
                overlay.add_overlay(&self.progress_checkbox(
                    Some(overlay.upcast_ref()),
                    &item.still,
                    &item.version,
                ));
                // Clicking the card opens the camera — or, in select mode,
                // toggles this still instead.
                let click = gtk4::GestureClick::new();
                let weak = Rc::downgrade(self);
                let key = pair.key.clone();
                let still = item.still.clone();
                click.connect_released(move |_, _, _, _| {
                    let Some(s) = weak.upgrade() else { return };
                    if s.progress.selection.active.get() {
                        s.toggle_progress_still(&still);
                    } else {
                        s.open_progress_camera(Some(key.clone()));
                    }
                });
                picture.add_controller(click);
                if item.still.still.is_video() {
                    picture.set_visible(false);
                    overlay.add_overlay(
                        &gtk4::Label::builder()
                            .label("▶ Clip")
                            .halign(gtk4::Align::Center)
                            .valign(gtk4::Align::Center)
                            .css_classes(["studio-meta"])
                            .build(),
                    );
                } else {
                    let scale = picture.scale_factor().max(1) as u32;
                    let base_px = match zoom {
                        0 => 160u32,
                        1 => 320,
                        2 => 640,
                        3 => 640,
                        _ => 1280,
                    };
                    let path = attachment_thumb_path(
                        item.board_id,
                        &item.slug,
                        item.index,
                        base_px.saturating_mul(scale),
                        &item.still.still.hash,
                    );
                    lazy_thumbs.push(LazyThumb {
                        anchor: frame.clone().upcast(),
                        picture: picture.clone(),
                        path,
                    });
                }
                frames.push(frame);
                sides.append(&row);
            }

            let btn = gtk4::Button::builder()
                .child(&head)
                .css_classes(["studio-btn-quiet"])
                .build();
            let weak = Rc::downgrade(self);
            let key = pair.key.clone();
            btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.open_progress_camera(Some(key.clone()));
                }
            });
            card.add_css_class("progress-pair");
            card.append(&btn);
            card.append(&sides);
            cards.push((card.clone().upcast::<gtk4::Widget>(), btn));
            let preview = PreviewPair { row: sides, frames };
            preview.set_zoom(zoom);
            previews.push(preview);
        }
        *self.progress.grid_previews.borrow_mut() = previews;
        *self.progress.grid_thumbs.borrow_mut() = lazy_thumbs;
        self.progress.pairs_box.set_cards(cards);
    }

    fn render_progress_detail(self: &Rc<Self>, active_group: &CaptionGroup) {
        self.progress.set_detail_previews_full_width();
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
        let p = &self.progress;
        let mode = p.compare_mode.get();
        let comparing = mode != CompareMode::Single && items.len() > 1;
        let a_idx = p.compare_a.get().filter(|&i| i < items.len()).unwrap_or(0);
        p.compare_a.set(Some(a_idx));

        let chosen = &items[version_idx];
        let v_name = version_label(&chosen.still, version_idx);
        let a_item = &items[a_idx];
        let a_name = version_label(&a_item.still, a_idx);

        p.title_label.set_text(&active_group.label);
        p.stage_badge.set_text(&v_name);
        p.meta_version_label.set_text(&if comparing {
            format!("{a_name} → {v_name}")
        } else {
            v_name.clone()
        });
        p.meta_title_label.set_text(&chosen.still.title);

        let formatted_date = format_short_date(&chosen.still.added);
        p.meta_date_label.set_text(&formatted_date);
        p.meta_date_label.set_visible(!formatted_date.is_empty());

        p.meta_slug_label.set_text(&chosen.still.slug);
        p.meta_slug_label.set_visible(!chosen.still.slug.is_empty());

        p.prev_btn.set_sensitive(version_idx > 0);
        p.next_btn.set_sensitive(version_idx + 1 < items.len());
        p.prev_btn.set_visible(items.len() > 1);
        p.next_btn.set_visible(items.len() > 1);
        p.prev_btn
            .set_label(if comparing { "← B" } else { "← Prev" });
        p.next_btn
            .set_label(if comparing { "B →" } else { "Next →" });
        p.hint_label.set_visible(items.len() > 1);
        p.hint_label.set_text(if comparing {
            "← → change B · Shift+← → change A · click a frame for B, Shift+click for A"
        } else {
            "← → step through versions"
        });

        // Checkbox slots sit inside their stage's still box, which is the
        // card that outlines and answers clicks.
        let slot_card = |slot: &gtk4::Box| slot.parent();
        self.bind_progress_checkbox(
            &p.stage_check,
            slot_card(&p.stage_check).as_ref(),
            chosen,
            &v_name,
        );
        if comparing {
            self.bind_progress_checkbox(
                &p.side_a_check,
                slot_card(&p.side_a_check).as_ref(),
                a_item,
                &format!("A: {a_name}"),
            );
            self.bind_progress_checkbox(
                &p.side_b_check,
                slot_card(&p.side_b_check).as_ref(),
                chosen,
                &format!("B: {v_name}"),
            );
            // The wipe/difference stage is one card over two stills: the
            // checkboxes mark the sides, so the card itself gets no outline.
            self.bind_progress_checkbox(&p.overlay_a_check, None, a_item, &format!("A: {a_name}"));
            self.bind_progress_checkbox(&p.overlay_b_check, None, chosen, &format!("B: {v_name}"));
        }

        // Compare toolbar.
        p.updating_compare.set(true);
        p.thumbs_scroll.set_visible(items.len() > 1);
        p.mode_row.set_visible(items.len() > 1);
        for (m, btn) in &p.mode_btns {
            if btn.is_active() != (*m == mode) {
                btn.set_active(*m == mode);
            }
        }
        p.compare_controls.set_visible(comparing);
        p.diff_controls
            .set_visible(comparing && mode == CompareMode::Difference);
        p.wipe_controls
            .set_visible(comparing && mode == CompareMode::Wipe);
        let labels: Vec<String> = items
            .iter()
            .enumerate()
            .map(|(i, it)| version_label(&it.still, i))
            .collect();
        if *p.compare_labels.borrow() != labels {
            let strs: Vec<&str> = labels.iter().map(String::as_str).collect();
            for model in [&p.a_model, &p.b_model] {
                model.splice(0, model.n_items(), &strs);
            }
            *p.compare_labels.borrow_mut() = labels;
        }
        for (dd, idx) in [(&p.a_dropdown, a_idx), (&p.b_dropdown, version_idx)] {
            if dd.selected() != idx as u32 {
                dd.set_selected(idx as u32);
            }
        }
        p.updating_compare.set(false);

        // Stage and compare modes always load the full original.
        let stage_path = attachment_versioned_path(
            chosen.board_id,
            &chosen.still.slug,
            chosen.still.index,
            &chosen.still.hash,
        );
        let a_path = attachment_versioned_path(
            a_item.board_id,
            &a_item.still.slug,
            a_item.still.index,
            &a_item.still.hash,
        );
        let page = match mode {
            _ if !comparing => "single",
            CompareMode::Stacked => "stacked",
            _ => "overlay",
        };
        p.stage_stack.set_visible_child_name(page);
        if comparing {
            p.side_a_tag.set_text(&format!("A · {a_name}"));
            p.side_b_tag.set_text(&format!("B · {v_name}"));
            p.overlay_a_tag.set_text(&format!("A · {a_name}"));
            p.overlay_b_tag.set_text(&format!("B · {v_name}"));
            p.overlay_b_tag.set_visible(mode == CompareMode::Wipe);
            if mode == CompareMode::Difference {
                p.overlay_a_tag.set_text(&format!("|{a_name} − {v_name}|"));
            }
            if a_item.still.is_video() {
                p.side_a_picture.set_paintable(None::<&gdk::Paintable>);
            } else {
                self.load_image_into_picture(&a_path, &p.side_a_picture, None);
            }
            if chosen.still.is_video() {
                p.side_b_picture.set_paintable(None::<&gdk::Paintable>);
            } else {
                self.load_image_into_picture(&stage_path, &p.side_b_picture, None);
            }
            if !a_item.still.is_video() && !chosen.still.is_video() {
                self.ensure_compare_pair();
            }
        } else if chosen.still.is_video() {
            p.stage_picture.set_paintable(None::<&gdk::Paintable>);
            p.stage_empty_label
                .set_text("▶ Video clip — open in the web UI to play");
            p.stage_empty_label.set_visible(true);
        } else {
            self.load_image_into_picture(&stage_path, &p.stage_picture, Some(&p.stage_empty_label));
        }

        // Sync scrubber (avoid redundant adjustment/value churn)
        *self.updating_progress_scrubber.borrow_mut() = true;
        if items.len() > 1 {
            p.scrubber_row.set_visible(true);
            let upper = (items.len() - 1) as f64;
            let adj = p.scrubber.adjustment();
            if (adj.upper() - upper).abs() > f64::EPSILON || adj.lower().abs() > f64::EPSILON {
                p.scrubber.set_range(0.0, upper);
            }
            let target_val = version_idx as f64;
            if (p.scrubber.value() - target_val).abs() > f64::EPSILON {
                p.scrubber.set_value(target_val);
            }
            p.scrubber_count_label
                .set_text(&format!("{} / {}", version_idx + 1, items.len()));
        } else {
            p.scrubber_row.set_visible(false);
        }
        *self.updating_progress_scrubber.borrow_mut() = false;

        // Rebuild the filmstrip only when items, B or A changed.
        let thumb_keys: Vec<ProgressThumbKey> = items
            .iter()
            .enumerate()
            .map(|(idx, item)| thumb_key(item, idx, idx == version_idx))
            .collect();
        let strip_key: ProgressStripKey = (thumb_keys, comparing.then_some(a_idx));
        if self.last_rendered_progress_thumbs.borrow().as_ref() == Some(&strip_key) {
            return;
        }
        *self.last_rendered_progress_thumbs.borrow_mut() = Some(strip_key.clone());
        self.clear_thumb_list(&self.progress.film_thumbs);
        while let Some(child) = p.thumbs_box.first_child() {
            p.thumbs_box.remove(&child);
        }

        let mut current_btn: Option<gtk4::Button> = None;
        let mut lazy_thumbs = Vec::with_capacity(strip_key.0.len());
        for (idx, item) in strip_key.0.iter().enumerate() {
            let card_box = gtk4::Box::builder()
                .orientation(gtk4::Orientation::Vertical)
                .spacing(0)
                .build();

            let (film_w, film_h) = FILM_THUMB_SIZE;
            let thumb = still_box(film_w, film_h);
            thumb.root.set_hexpand(false);
            thumb.overlay.remove_css_class("still-frame");
            thumb.overlay.add_css_class("still-thumb-frame");
            if comparing {
                let badges = gtk4::Box::builder()
                    .orientation(gtk4::Orientation::Horizontal)
                    .spacing(4)
                    .halign(gtk4::Align::Start)
                    .valign(gtk4::Align::Start)
                    .margin_start(4)
                    .margin_top(4)
                    .build();
                for (on, text) in [(idx == a_idx, "A"), (item.is_current, "B")] {
                    if on {
                        badges.append(
                            &gtk4::Label::builder()
                                .label(text)
                                .css_classes(if text == "A" {
                                    vec![
                                        "progress-compare-badge",
                                        "progress-compare-badge-a",
                                        "mono",
                                    ]
                                } else {
                                    vec!["progress-compare-badge", "mono"]
                                })
                                .build(),
                        );
                    }
                }
                thumb.overlay.add_overlay(&badges);
            }

            let lbl = gtk4::Label::builder()
                .label(format!("{}  ·  {}", item.version, idx + 1))
                .css_classes(["mono", "progress-thumb-label"])
                .halign(gtk4::Align::Start)
                .xalign(0.0)
                .ellipsize(gtk4::pango::EllipsizeMode::End)
                .max_width_chars(18)
                .build();

            card_box.append(&thumb.root);
            card_box.append(&lbl);

            let mut classes = vec!["progress-thumb"];
            if item.is_current {
                classes.push("progress-thumb-active");
            } else if comparing && idx == a_idx {
                classes.push("progress-thumb-a");
            }
            let btn = gtk4::Button::builder()
                .child(&card_box)
                .css_classes(classes)
                .tooltip_text(format!("{} — {}", item.version, item.title))
                .build();

            let weak = Rc::downgrade(self);
            let still = item.still.clone();
            btn.connect_clicked(move |b| {
                let Some(s) = weak.upgrade() else { return };
                // In select mode the whole frame toggles the still instead
                // of picking it as A or B.
                if s.progress.selection.active.get() {
                    s.toggle_progress_still(&still);
                    return;
                }
                let shift = b
                    .display()
                    .default_seat()
                    .and_then(|seat| seat.keyboard())
                    .is_some_and(|k| k.modifier_state().contains(gdk::ModifierType::SHIFT_MASK));
                if shift && s.progress.compare_mode.get() != CompareMode::Single {
                    s.progress.compare_a.set(Some(idx));
                } else {
                    s.state.borrow_mut().progress_selected_version = Some(idx);
                }
                s.render_progress_page();
            });

            if item.still.still.is_video() {
                thumb.picture.set_visible(false);
                thumb.overlay.add_overlay(
                    &gtk4::Label::builder()
                        .label("▶")
                        .halign(gtk4::Align::Center)
                        .valign(gtk4::Align::Center)
                        .build(),
                );
            } else {
                let scale = thumb.picture.scale_factor().max(1) as u32;
                let thumb_path = attachment_thumb_path(
                    item.board_id,
                    &item.slug,
                    item.index,
                    (film_w.max(1) as u32).saturating_mul(scale),
                    &item.still.still.hash,
                );
                lazy_thumbs.push(LazyThumb {
                    anchor: btn.clone().upcast(),
                    picture: thumb.picture.clone(),
                    path: thumb_path,
                });
            }

            let wrap = gtk4::Overlay::builder().child(&btn).build();
            wrap.add_overlay(&self.progress_checkbox(
                Some(wrap.upcast_ref()),
                &item.still,
                &item.version,
            ));

            if item.is_current {
                current_btn = Some(btn.clone());
            }
            p.thumbs_box.append(&wrap);
        }
        *p.film_thumbs.borrow_mut() = lazy_thumbs;

        // Keep the current frame in view once the strip is laid out.
        if let Some(btn) = current_btn {
            let scroll = p.thumbs_scroll.clone();
            let strip = p.thumbs_box.clone();
            glib::idle_add_local_once(move || {
                let Some(bounds) = btn.compute_bounds(&strip) else {
                    return;
                };
                let adj = scroll.hadjustment();
                let (x, w) = (f64::from(bounds.x()), f64::from(bounds.width()));
                let page = adj.page_size();
                if x < adj.value() || x + w > adj.value() + page {
                    adj.set_value((x + w / 2.0 - page / 2.0).max(0.0));
                }
            });
        }
    }
}
