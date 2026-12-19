use crate::api::{Job, Lab, LabParam, ProgressStill};
use serde_json::{Map, Value};

pub(super) const LAB_EXAMPLE_JSON: &str = r#"{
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

pub(super) fn snap_to_step(val: f64, min: f64, max: f64, step: f64) -> f64 {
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
