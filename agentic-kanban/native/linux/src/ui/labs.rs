use crate::api::{attachment_path, job_output_path, Job, Lab, LabParam, ProgressStill};
use crate::protocol::{project_boards_for, project_label};
use crate::ui::{clear_box, LabListItemKey, StudioWindow, TopView};
use gtk4::glib;
use gtk4::prelude::*;
use serde_json::{Map, Value};
use std::rc::Rc;

const LAB_EXAMPLE_JSON: &str = r#"{
  "title": "Sun lighting",
  "params": [
    {
      "name": "colour_warmth",
      "label": "Colour warmth",
      "type": "number",
      "min": -1,
      "max": 1,
      "step": 0.1,
      "default": 0
    }
  ],
  "command": "scripts/look.sh --warmth {colour_warmth}",
  "resource": "gpu",
  "shots": ["out/*.png"]
}"#;

/// A lab paired with the board it belongs to.
#[derive(Debug, Clone)]
pub struct BoardLab {
    pub board_id: i64,
    pub board_label: String,
    pub lab: Lab,
}

/// Returns the human label for a lab parameter (explicit label, or humanized name).
pub fn lab_param_label(param: &LabParam) -> String {
    let explicit = param.label.trim();
    if !explicit.is_empty() {
        return explicit.to_string();
    }
    let words: String = param
        .name
        .chars()
        .map(|c| if c == '_' || c == '-' { ' ' } else { c })
        .collect();
    let trimmed = words.split_whitespace().collect::<Vec<_>>().join(" ");
    let mut chars = trimmed.chars();
    match chars.next() {
        Some(first) => format!("{}{}", first.to_uppercase(), chars.as_str()),
        None => param.name.clone(),
    }
}

/// Computes initial parameter values for a lab's declared params.
pub fn default_param_values(params: &[LabParam]) -> Map<String, Value> {
    let mut out = Map::new();
    for p in params {
        if let Some(def) = &p.default {
            out.insert(p.name.clone(), def.clone());
        } else {
            match p.kind.as_str() {
                "number" => {
                    out.insert(p.name.clone(), Value::from(p.min.unwrap_or(0.0)));
                }
                "bool" => {
                    out.insert(p.name.clone(), Value::from(false));
                }
                "enum" => {
                    let first = p.options.first().cloned().unwrap_or_default();
                    out.insert(p.name.clone(), Value::from(first));
                }
                _ => {}
            }
        }
    }
    out
}

/// Returns the newest job (highest `id`) for `lab:{lab_name}`.
pub fn latest_job_for_lab<'a>(jobs: &'a [Job], lab_name: &str) -> Option<&'a Job> {
    let want = format!("lab:{lab_name}");
    jobs.iter().filter(|j| j.name == want).max_by_key(|j| j.id)
}

/// Returns true if `path` has a supported still image extension.
pub fn is_image_path(path: &str) -> bool {
    let lower = path.to_ascii_lowercase();
    lower.ends_with(".png")
        || lower.ends_with(".jpg")
        || lower.ends_with(".jpeg")
        || lower.ends_with(".webp")
        || lower.ends_with(".gif")
}

/// Returns the first image output `(index, path)` from a job's outputs.
pub fn first_image_output(job: &Job) -> Option<(usize, &str)> {
    job.outputs
        .iter()
        .enumerate()
        .find(|(_, p)| is_image_path(p))
        .map(|(i, p)| (i, p.as_str()))
}

fn file_stem(path: &str) -> String {
    let base = path.rsplit(['/', '\\']).next().unwrap_or(path);
    match base.rfind('.') {
        Some(dot) if dot > 0 => base[..dot].to_ascii_lowercase(),
        _ => base.to_ascii_lowercase(),
    }
}

/// Picks the best baseline still for a lab, matching `LabsView.tsx`:
/// 1. Matches the latest output's filename stem against still captions.
/// 2. Matches the lab name against still slug or caption.
/// 3. Falls back to the latest progress still on the board.
pub fn find_baseline_for_lab<'a>(
    lab: &Lab,
    output_path: Option<&str>,
    stills: &'a [ProgressStill],
) -> Option<&'a ProgressStill> {
    if let Some(out) = output_path {
        let stem = file_stem(out);
        let normalized_stem: String = stem
            .chars()
            .map(|c| if c == '_' || c == '-' { ' ' } else { c })
            .collect();
        let normalized_stem = normalized_stem
            .split_whitespace()
            .collect::<Vec<_>>()
            .join(" ");
        for s in stills.iter().rev() {
            let cap = s.caption.trim().to_ascii_lowercase();
            if cap == stem || cap == normalized_stem {
                return Some(s);
            }
        }
    }
    let lab_key = lab.name.to_ascii_lowercase();
    for s in stills.iter().rev() {
        if s.slug.to_ascii_lowercase().contains(&lab_key)
            || s.caption.to_ascii_lowercase().contains(&lab_key)
        {
            return Some(s);
        }
    }
    stills.last()
}

/// Formats a floating-point slider value cleanly according to its step size.
pub fn format_param_number(val: f64, step: Option<f64>) -> String {
    let step = step.unwrap_or(1.0);
    let decimals = if step >= 1.0 || step <= 0.0 {
        0
    } else {
        let s = format!("{step}");
        s.split('.')
            .nth(1)
            .map(|frac| frac.len().min(4))
            .unwrap_or(2)
    };
    let factor = 10_f64.powi(decimals as i32);
    let rounded = (val * factor).round() / factor;
    // Avoid "-0" display
    let clean = if rounded.abs() < 1e-12 { 0.0 } else { rounded };
    if decimals == 0 {
        format!("{clean:.0}")
    } else {
        let s = format!("{clean:.decimals$}");
        s.trim_end_matches('0').trim_end_matches('.').to_string()
    }
}

fn snap_to_step(val: f64, min: f64, max: f64, step: f64) -> f64 {
    let clamped = val.clamp(min, max);
    if step <= 0.0 {
        return clamped;
    }
    let steps = ((clamped - min) / step).round();
    let snapped = (min + steps * step).clamp(min, max);
    // Clean floating point noise to 6 decimals
    let clean = (snapped * 1_000_000.0).round() / 1_000_000.0;
    if clean.abs() < 1e-12 {
        0.0
    } else {
        clean
    }
}

pub struct LabsWidgets {
    pub root: gtk4::Stack,
    pub labs_list_box: gtk4::Box,
    pub title_label: gtk4::Label,
    pub baseline_picture: gtk4::Picture,
    pub baseline_empty_label: gtk4::Label,
    pub baseline_badge: gtk4::Label,
    pub try_picture: gtk4::Picture,
    pub try_empty_label: gtk4::Label,
    pub try_badge: gtk4::Label,
    pub params_box: gtk4::FlowBox,
    pub render_btn: gtk4::Button,
    pub status_label: gtk4::Label,
    pub error_label: gtk4::Label,
}

pub fn build_labs_page() -> LabsWidgets {
    let root = gtk4::Stack::builder()
        .transition_type(gtk4::StackTransitionType::None)
        .hhomogeneous(false)
        .vhomogeneous(false)
        .hexpand(true)
        .vexpand(true)
        .css_classes(["pane-labs"])
        .build();

    // Graceful empty state
    let empty_outer = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .halign(gtk4::Align::Center)
        .valign(gtk4::Align::Center)
        .hexpand(true)
        .vexpand(true)
        .spacing(14)
        .width_request(580)
        .css_classes(["studio-empty-state"])
        .build();

    let empty_heading = gtk4::Label::builder()
        .label("No labs yet")
        .css_classes(["placeholder-heading"])
        .halign(gtk4::Align::Start)
        .build();

    let empty_desc = gtk4::Label::builder()
        .label("A lab is a .board/labs/<name>.json file in a project: knobs, a job command and the shots it renders.")
        .css_classes(["text-dim", "mono"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .max_width_chars(68)
        .build();

    let empty_example = gtk4::Label::builder()
        .label(LAB_EXAMPLE_JSON)
        .css_classes(["studio-code-block", "mono"])
        .halign(gtk4::Align::Fill)
        .xalign(0.0)
        .selectable(true)
        .build();

    empty_outer.append(&empty_heading);
    empty_outer.append(&empty_desc);
    empty_outer.append(&empty_example);

    // Populated two-column layout: left labs list, right workspace
    let content = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(28)
        .hexpand(true)
        .vexpand(true)
        .css_classes(["labs-content"])
        .build();

    let sidebar = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(12)
        .width_request(220)
        .vexpand(true)
        .build();

    let sidebar_heading = gtk4::Label::builder()
        .label("LABS")
        .css_classes(["section-label"])
        .halign(gtk4::Align::Start)
        .build();

    let labs_list_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(0)
        .css_classes(["labs-list"])
        .build();

    sidebar.append(&sidebar_heading);
    sidebar.append(&labs_list_box);

    // Right workspace
    let workspace = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(16)
        .hexpand(true)
        .valign(gtk4::Align::Start)
        .build();

    let title_label = gtk4::Label::builder()
        .label("Lab")
        .css_classes(["screen-title"])
        .halign(gtk4::Align::Start)
        .build();

    // Baseline vs Your last try side-by-side comparison
    let compare_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .homogeneous(true)
        .spacing(16)
        .hexpand(true)
        .build();

    let baseline_picture = gtk4::Picture::builder()
        .can_shrink(true)
        .content_fit(gtk4::ContentFit::Cover)
        .hexpand(true)
        .vexpand(true)
        .build();
    let baseline_empty_label = gtk4::Label::builder()
        .label("No baseline still yet")
        .css_classes(["mono", "text-dim"])
        .halign(gtk4::Align::Center)
        .valign(gtk4::Align::Center)
        .build();
    let baseline_badge = gtk4::Label::builder()
        .label("Baseline")
        .css_classes(["image-caption-overlay", "mono"])
        .halign(gtk4::Align::Fill)
        .valign(gtk4::Align::End)
        .xalign(0.0)
        .build();
    let baseline_overlay = gtk4::Overlay::new();
    baseline_overlay.set_child(Some(&baseline_picture));
    baseline_overlay.add_overlay(&baseline_empty_label);
    baseline_overlay.add_overlay(&baseline_badge);
    baseline_overlay.add_css_class("still-frame");
    let baseline_aspect = gtk4::AspectFrame::builder()
        .ratio(16.0 / 9.0)
        .obey_child(false)
        .xalign(0.0)
        .yalign(0.0)
        .hexpand(true)
        .height_request(300)
        .child(&baseline_overlay)
        .build();

    let try_picture = gtk4::Picture::builder()
        .can_shrink(true)
        .content_fit(gtk4::ContentFit::Cover)
        .hexpand(true)
        .vexpand(true)
        .build();
    let try_empty_label = gtk4::Label::builder()
        .label("Click Render to try these parameters")
        .css_classes(["mono", "text-dim"])
        .halign(gtk4::Align::Center)
        .valign(gtk4::Align::Center)
        .build();
    let try_badge = gtk4::Label::builder()
        .label("Your last try")
        .css_classes(["image-caption-overlay", "mono"])
        .halign(gtk4::Align::Fill)
        .valign(gtk4::Align::End)
        .xalign(0.0)
        .build();
    let try_overlay = gtk4::Overlay::new();
    try_overlay.set_child(Some(&try_picture));
    try_overlay.add_overlay(&try_empty_label);
    try_overlay.add_overlay(&try_badge);
    try_overlay.add_css_class("still-frame");
    let try_aspect = gtk4::AspectFrame::builder()
        .ratio(16.0 / 9.0)
        .obey_child(false)
        .xalign(0.0)
        .yalign(0.0)
        .hexpand(true)
        .height_request(300)
        .child(&try_overlay)
        .build();

    compare_row.append(&baseline_aspect);
    compare_row.append(&try_aspect);

    // Parameter controls grid
    let params_box = gtk4::FlowBox::builder()
        .selection_mode(gtk4::SelectionMode::None)
        .homogeneous(true)
        .min_children_per_line(1)
        .max_children_per_line(3)
        .column_spacing(24)
        .row_spacing(16)
        .hexpand(true)
        .margin_top(4)
        .build();

    // Render button + status note
    let actions_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(12)
        .valign(gtk4::Align::Center)
        .margin_top(4)
        .build();

    let render_btn = gtk4::Button::builder()
        .label("Render")
        .css_classes(["studio-btn-primary"])
        .build();

    let status_label = gtk4::Label::builder()
        .label("about a minute, next to the baseline")
        .css_classes(["mono", "text-dim"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .build();

    actions_row.append(&render_btn);
    actions_row.append(&status_label);

    let error_label = gtk4::Label::builder()
        .label("")
        .css_classes(["mono", "text-error"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .visible(false)
        .build();

    workspace.append(&title_label);
    workspace.append(&compare_row);
    workspace.append(&params_box);
    workspace.append(&actions_row);
    workspace.append(&error_label);

    let workspace_scroll = gtk4::ScrolledWindow::builder()
        .hexpand(true)
        .vexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::Never)
        .child(&workspace)
        .build();

    content.append(&sidebar);
    content.append(&workspace_scroll);

    root.add_named(&empty_outer, Some("empty"));
    root.add_named(&content, Some("content"));
    root.set_visible_child_name("empty");

    LabsWidgets {
        root,
        labs_list_box,
        title_label,
        baseline_picture,
        baseline_empty_label,
        baseline_badge,
        try_picture,
        try_empty_label,
        try_badge,
        params_box,
        render_btn,
        status_label,
        error_label,
    }
}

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

    pub(super) fn render_labs_page(self: &Rc<Self>) {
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
                let dd = gtk4::DropDown::from_strings(&opt_refs);
                dd.add_css_class("overview-filter-dropdown");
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

    pub(super) fn trigger_active_lab_render(self: &Rc<Self>) {
        let (api, board_id, lab_name, values) = {
            let mut st = self.state.borrow_mut();
            let Some(api) = st.api.clone() else { return };
            let Some((bid, name)) = st.labs_selected.clone() else {
                return;
            };
            if st.lab_run_submitting {
                return;
            }
            let values = st
                .lab_param_values
                .get(&(bid, name.clone()))
                .cloned()
                .unwrap_or_default();
            st.lab_run_submitting = true;
            st.lab_run_error = None;
            (api, bid, name, values)
        };

        self.render_labs_page();

        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move { api.run_lab(board_id, &lab_name, &values, None).await })
                .await;
            let Some(s) = weak.upgrade() else { return };
            {
                let mut st = s.state.borrow_mut();
                st.lab_run_submitting = false;
                match res {
                    Ok(Ok(job)) => {
                        let jobs = st.jobs_by_board.entry(board_id).or_default();
                        jobs.retain(|j| j.id != job.id);
                        jobs.push(job);
                    }
                    Ok(Err(err)) => {
                        st.lab_run_error = Some(err);
                    }
                    Err(err) => {
                        st.lab_run_error = Some(err.to_string());
                    }
                }
            }
            s.render_labs_page();
            s.refresh_board_jobs(board_id);
        });
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    fn sample_lab(name: &str) -> Lab {
        Lab {
            name: name.to_string(),
            title: "Sun lighting".to_string(),
            params: vec![
                LabParam {
                    name: "colour_warmth".to_string(),
                    label: "Colour warmth".to_string(),
                    kind: "number".to_string(),
                    min: Some(-1.0),
                    max: Some(1.0),
                    step: Some(0.1),
                    options: vec![],
                    default: Some(json!(0.2)),
                },
                LabParam {
                    name: "enable_fog".to_string(),
                    label: String::new(),
                    kind: "bool".to_string(),
                    min: None,
                    max: None,
                    step: None,
                    options: vec![],
                    default: None,
                },
                LabParam {
                    name: "sky_preset".to_string(),
                    label: String::new(),
                    kind: "enum".to_string(),
                    min: None,
                    max: None,
                    step: None,
                    options: vec!["dawn".into(), "dusk".into()],
                    default: None,
                },
            ],
            command: "scripts/look.sh".to_string(),
            resource: "gpu".to_string(),
            shots: vec!["out/*.png".to_string()],
        }
    }

    #[test]
    fn lab_param_label_humanizes_when_missing() {
        let lab = sample_lab("sun");
        assert_eq!(lab_param_label(&lab.params[0]), "Colour warmth");
        assert_eq!(lab_param_label(&lab.params[1]), "Enable fog");
        assert_eq!(lab_param_label(&lab.params[2]), "Sky preset");
    }

    #[test]
    fn default_param_values_uses_defaults_and_type_fallbacks() {
        let lab = sample_lab("sun");
        let vals = default_param_values(&lab.params);
        assert_eq!(vals.get("colour_warmth"), Some(&json!(0.2)));
        assert_eq!(vals.get("enable_fog"), Some(&json!(false)));
        assert_eq!(vals.get("sky_preset"), Some(&json!("dawn")));
    }

    #[test]
    fn latest_job_and_first_image_output_work() {
        let jobs = vec![
            Job {
                id: 1,
                name: "lab:sun".into(),
                board_id: 1,
                ticket_id: None,
                session_id: 0,
                resource: String::new(),
                command: String::new(),
                dir: String::new(),
                artifacts: vec![],
                outputs: vec!["out/old.png".into()],
                state: "succeeded".into(),
                exit_code: Some(0),
                error: String::new(),
                stalled: false,
                position: None,
                created_at: String::new(),
                started_at: None,
                finished_at: None,
            },
            Job {
                id: 5,
                name: "lab:sun".into(),
                board_id: 1,
                ticket_id: None,
                session_id: 0,
                resource: String::new(),
                command: String::new(),
                dir: String::new(),
                artifacts: vec![],
                outputs: vec!["out/log.txt".into(), "out/coast_descent.png".into()],
                state: "succeeded".into(),
                exit_code: Some(0),
                error: String::new(),
                stalled: false,
                position: None,
                created_at: String::new(),
                started_at: None,
                finished_at: None,
            },
        ];
        let latest = latest_job_for_lab(&jobs, "sun").expect("latest job");
        assert_eq!(latest.id, 5);
        assert_eq!(
            first_image_output(latest),
            Some((1, "out/coast_descent.png"))
        );
    }

    #[test]
    fn find_baseline_matches_output_stem_then_lab_name_then_last() {
        let lab = sample_lab("harbour");
        let stills = vec![
            ProgressStill {
                slug: "harbour-pass".into(),
                title: "Harbour".into(),
                index: 0,
                caption: "Harbour view".into(),
                group: "v1".into(),
                added: String::new(),
            },
            ProgressStill {
                slug: "coast-pass".into(),
                title: "Coast".into(),
                index: 0,
                caption: "Coast descent".into(),
                group: "v2".into(),
                added: String::new(),
            },
        ];
        let by_stem = find_baseline_for_lab(&lab, Some("out/coast_descent.png"), &stills)
            .expect("match by output stem");
        assert_eq!(by_stem.slug, "coast-pass");

        let by_lab = find_baseline_for_lab(&lab, None, &stills).expect("match by lab name");
        assert_eq!(by_lab.slug, "harbour-pass");

        let other = sample_lab("unrelated");
        let fallback = find_baseline_for_lab(&other, None, &stills).expect("fallback to last");
        assert_eq!(fallback.slug, "coast-pass");
    }

    #[test]
    fn format_param_number_trims_float_noise() {
        assert_eq!(format_param_number(0.30000000000000004, Some(0.1)), "0.3");
        assert_eq!(format_param_number(-0.0, Some(0.1)), "0");
        assert_eq!(format_param_number(42.0, Some(1.0)), "42");
    }
}
