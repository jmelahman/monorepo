use crate::api::{attachment_path, job_output_path, Job, LabParam};
use crate::protocol::{project_boards_for, project_label};
use crate::ui::widgets::studio_dropdown;
use crate::ui::{clear_box, LabListItemKey, StudioWindow, TopView};
use gtk4::prelude::*;
use serde_json::Value;
use std::rc::Rc;

use super::model::{
    default_param_values, find_baseline_for_lab, first_image_output, format_param_number,
    lab_param_label, latest_job_for_lab, snap_to_step, BoardLab,
};

impl StudioWindow {
    /// Returns all labs visible under the current project filter.
    pub(super) fn visible_labs(&self) -> Vec<BoardLab> {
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
            if let Some(labs) = st.labs_by_board.get(&b.id) {
                for l in labs {
                    out.push(BoardLab {
                        board_id: b.id,
                        board_label: board_label.clone(),
                        lab: l.clone(),
                    });
                }
            }
        }
        out
    }

    pub(crate) fn render_labs_page(self: &Rc<Self>) {
        if self.state.borrow().top_view != TopView::Labs {
            return;
        }
        let labs = self.visible_labs();
        if labs.is_empty() {
            self.labs.root.set_visible_child_name("empty");
            *self.last_rendered_lab_params.borrow_mut() = None;
            return;
        }
        self.labs.root.set_visible_child_name("content");

        // Resolve active lab
        let active_key = {
            let mut st = self.state.borrow_mut();
            let chosen = st
                .labs_selected
                .clone()
                .filter(|(bid, name)| {
                    labs.iter()
                        .any(|bl| bl.board_id == *bid && bl.lab.name == *name)
                })
                .unwrap_or_else(|| (labs[0].board_id, labs[0].lab.name.clone()));
            st.labs_selected = Some(chosen.clone());
            chosen
        };

        let multi_board = {
            let first = labs[0].board_id;
            labs.iter().any(|bl| bl.board_id != first)
        };

        // Render left sidebar list only when items or selection changed
        let list_key: (bool, Vec<LabListItemKey>) = (
            multi_board,
            labs.iter()
                .map(|bl| LabListItemKey {
                    board_id: bl.board_id,
                    name: bl.lab.name.clone(),
                    display_name: if bl.lab.title.trim().is_empty() {
                        bl.lab.name.clone()
                    } else {
                        bl.lab.title.clone()
                    },
                    board_label: bl.board_label.clone(),
                    selected: (bl.board_id, bl.lab.name.as_str())
                        == (active_key.0, active_key.1.as_str()),
                })
                .collect(),
        );
        if self.last_rendered_labs_list.borrow().as_ref() != Some(&list_key) {
            *self.last_rendered_labs_list.borrow_mut() = Some(list_key.clone());
            clear_box(&self.labs.labs_list_box);
            for item in &list_key.1 {
                let item_box = gtk4::Box::builder()
                    .orientation(gtk4::Orientation::Vertical)
                    .spacing(2)
                    .build();
                item_box.append(
                    &gtk4::Label::builder()
                        .label(&item.display_name)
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
                        vec!["lab-item", "lab-item-selected"]
                    } else {
                        vec!["lab-item"]
                    })
                    .build();
                let weak = Rc::downgrade(self);
                let target_key = (item.board_id, item.name.clone());
                btn.connect_clicked(move |_| {
                    if let Some(s) = weak.upgrade() {
                        {
                            let mut st = s.state.borrow_mut();
                            st.labs_selected = Some(target_key.clone());
                            st.lab_run_error = None;
                        }
                        s.render_labs_page();
                        s.refresh_board_jobs(target_key.0);
                    }
                });
                self.labs.labs_list_box.append(&btn);
            }
        }

        let active = labs
            .iter()
            .find(|bl| bl.board_id == active_key.0 && bl.lab.name == active_key.1)
            .unwrap_or(&labs[0]);
        let board_id = active.board_id;
        let lab = &active.lab;

        let title = if lab.title.trim().is_empty() {
            lab.name.as_str()
        } else {
            lab.title.as_str()
        };
        self.labs.title_label.set_text(title);

        // Ensure default param values exist for this lab
        let values = {
            let mut st = self.state.borrow_mut();
            st.lab_param_values
                .entry(active_key.clone())
                .or_insert_with(|| default_param_values(&lab.params))
                .clone()
        };

        // Rebuild parameter widgets only when the active lab changes
        let should_rebuild_params =
            self.last_rendered_lab_params.borrow().as_ref() != Some(&active_key);
        if should_rebuild_params {
            *self.last_rendered_lab_params.borrow_mut() = Some(active_key.clone());
            while let Some(child) = self.labs.params_box.first_child() {
                self.labs.params_box.remove(&child);
            }
            self.labs.params_box.set_visible(!lab.params.is_empty());
            for param in &lab.params {
                let widget = self.build_lab_knob(&active_key, param, values.get(&param.name));
                self.labs.params_box.append(&widget);
            }
        }

        // Latest job & baseline matching
        let (latest_job, baseline, submitting, run_error) = {
            let st = self.state.borrow();
            let jobs = st
                .jobs_by_board
                .get(&board_id)
                .map(Vec::as_slice)
                .unwrap_or(&[]);
            let latest = latest_job_for_lab(jobs, &lab.name).cloned();
            let out_path = latest
                .as_ref()
                .and_then(|j| first_image_output(j).map(|(_, p)| p));
            let stills = st
                .progress_by_board
                .get(&board_id)
                .map(Vec::as_slice)
                .unwrap_or(&[]);
            let base = find_baseline_for_lab(lab, out_path, stills).cloned();
            (
                latest,
                base,
                st.lab_run_submitting,
                st.lab_run_error.clone(),
            )
        };

        // Baseline card
        if let Some(base) = baseline {
            let badge = if base.group.trim().is_empty() {
                "Baseline".to_string()
            } else {
                format!("Baseline · {}", base.group.trim())
            };
            self.labs.baseline_badge.set_text(&badge);
            let path = attachment_path(board_id, &base.slug, base.index);
            self.load_image_into_picture(
                &path,
                &self.labs.baseline_picture,
                Some(&self.labs.baseline_empty_label),
            );
        } else {
            self.labs.baseline_badge.set_text("Baseline");
            self.labs.baseline_picture.set_widget_name("");
            if self.labs.baseline_picture.paintable().is_some() {
                self.labs
                    .baseline_picture
                    .set_paintable(Option::<&gtk4::gdk::Paintable>::None);
            }
            self.labs
                .baseline_empty_label
                .set_text("No baseline still yet");
            self.labs.baseline_empty_label.set_visible(true);
        }

        // "Your last try" card
        let job_active = latest_job.as_ref().map(Job::is_active).unwrap_or(false);
        if let Some((out_idx, _)) = latest_job.as_ref().and_then(first_image_output) {
            let job_id = latest_job.as_ref().map(|j| j.id).unwrap_or(0);
            self.labs.try_badge.set_text("Your last try");
            let path = job_output_path(job_id, out_idx);
            self.load_image_into_picture(
                &path,
                &self.labs.try_picture,
                Some(&self.labs.try_empty_label),
            );
        } else {
            self.labs.try_badge.set_text("Your last try");
            self.labs.try_picture.set_widget_name("");
            if self.labs.try_picture.paintable().is_some() {
                self.labs
                    .try_picture
                    .set_paintable(Option::<&gtk4::gdk::Paintable>::None);
            }
            let hint = if job_active {
                "Rendering…"
            } else {
                "Click Render to try these parameters"
            };
            self.labs.try_empty_label.set_text(hint);
            self.labs.try_empty_label.set_visible(true);
        }

        // Render button + status note
        self.labs
            .render_btn
            .set_sensitive(!submitting && !job_active);
        let btn_label = if submitting {
            "Starting..."
        } else if job_active {
            "Rendering..."
        } else {
            "Render"
        };
        self.labs.render_btn.set_label(btn_label);

        self.labs.status_label.remove_css_class("text-error");
        self.labs.status_label.remove_css_class("text-dim");
        if let Some(job) = &latest_job {
            if job.is_active() {
                self.labs
                    .status_label
                    .set_text(&format!("Job #{} · {}", job.id, job.state));
                self.labs.status_label.add_css_class("text-dim");
            } else if !job.error.trim().is_empty() {
                self.labs.status_label.set_text(&job.error);
                self.labs.status_label.add_css_class("text-error");
            } else {
                self.labs
                    .status_label
                    .set_text("about a minute, next to the baseline");
                self.labs.status_label.add_css_class("text-dim");
            }
        } else {
            self.labs
                .status_label
                .set_text("about a minute, next to the baseline");
            self.labs.status_label.add_css_class("text-dim");
        }

        if let Some(err) = run_error {
            self.labs.error_label.set_text(&err);
            self.labs.error_label.set_visible(true);
        } else {
            self.labs.error_label.set_visible(false);
        }
    }

    fn build_lab_knob(
        self: &Rc<Self>,
        lab_key: &(i64, String),
        param: &LabParam,
        current: Option<&Value>,
    ) -> gtk4::Widget {
        let label_text = lab_param_label(param);
        let param_name = param.name.clone();
        let key = lab_key.clone();

        match param.kind.as_str() {
            "bool" => {
                let checked = current.and_then(Value::as_bool).unwrap_or(false);
                let cb = gtk4::CheckButton::builder()
                    .label(&label_text)
                    .active(checked)
                    .css_classes(["lab-checkbox"])
                    .valign(gtk4::Align::Center)
                    .build();
                let weak = Rc::downgrade(self);
                cb.connect_toggled(move |btn| {
                    if let Some(s) = weak.upgrade() {
                        s.state
                            .borrow_mut()
                            .lab_param_values
                            .entry(key.clone())
                            .or_default()
                            .insert(param_name.clone(), Value::from(btn.is_active()));
                    }
                });
                cb.upcast()
            }
            "enum" => {
                let vbox = gtk4::Box::builder()
                    .orientation(gtk4::Orientation::Vertical)
                    .spacing(6)
                    .build();
                vbox.append(
                    &gtk4::Label::builder()
                        .label(&label_text)
                        .css_classes(["lab-knob-label"])
                        .halign(gtk4::Align::Start)
                        .xalign(0.0)
                        .build(),
                );
                let opt_refs: Vec<&str> = param.options.iter().map(String::as_str).collect();
                let dd = studio_dropdown(&opt_refs);
                if let Some(cur_str) = current.and_then(Value::as_str) {
                    if let Some(idx) = param.options.iter().position(|o| o == cur_str) {
                        dd.set_selected(idx as u32);
                    }
                }
                let options = param.options.clone();
                let weak = Rc::downgrade(self);
                dd.connect_selected_notify(move |dropdown| {
                    if let Some(s) = weak.upgrade() {
                        if let Some(opt) = options.get(dropdown.selected() as usize) {
                            s.state
                                .borrow_mut()
                                .lab_param_values
                                .entry(key.clone())
                                .or_default()
                                .insert(param_name.clone(), Value::from(opt.clone()));
                        }
                    }
                });
                vbox.append(&dd);
                vbox.upcast()
            }
            _ => {
                let min = param.min.unwrap_or(0.0);
                let max = param.max.unwrap_or(100.0).max(min + 0.0001);
                let step = param.step.unwrap_or(1.0).max(0.0001);
                let initial = current
                    .and_then(Value::as_f64)
                    .unwrap_or(min)
                    .clamp(min, max);

                let vbox = gtk4::Box::builder()
                    .orientation(gtk4::Orientation::Vertical)
                    .spacing(6)
                    .build();

                let header = gtk4::Box::builder()
                    .orientation(gtk4::Orientation::Horizontal)
                    .spacing(8)
                    .build();
                header.append(
                    &gtk4::Label::builder()
                        .label(&label_text)
                        .css_classes(["lab-knob-label"])
                        .hexpand(true)
                        .halign(gtk4::Align::Start)
                        .xalign(0.0)
                        .build(),
                );
                let val_label = gtk4::Label::builder()
                    .label(format_param_number(initial, param.step))
                    .css_classes(["mono", "text-dim"])
                    .halign(gtk4::Align::End)
                    .build();
                header.append(&val_label);

                let scale = gtk4::Scale::with_range(gtk4::Orientation::Horizontal, min, max, step);
                scale.set_draw_value(false);
                scale.set_value(initial);
                scale.add_css_class("studio-scale");

                let weak = Rc::downgrade(self);
                let step_opt = param.step;
                scale.connect_value_changed(move |sc| {
                    let snapped = snap_to_step(sc.value(), min, max, step);
                    val_label.set_text(&format_param_number(snapped, step_opt));
                    if let Some(s) = weak.upgrade() {
                        s.state
                            .borrow_mut()
                            .lab_param_values
                            .entry(key.clone())
                            .or_default()
                            .insert(param_name.clone(), Value::from(snapped));
                    }
                });

                vbox.append(&header);
                vbox.append(&scale);
                vbox.upcast()
            }
        }
    }
}
