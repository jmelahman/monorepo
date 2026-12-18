//! Dependency-free bar chart drawn in a GTK4 `DrawingArea`.

use super::progress::format_short_date;
use crate::theme::Accent;
use gtk4::cairo;
use gtk4::prelude::*;
use std::cell::RefCell;
use std::rc::Rc;

/// Default height of an inline insights chart.
pub const CHART_HEIGHT: i32 = 140;

const BACKGROUND_RGB: (f64, f64, f64) = (0.0, 0.0, 0.0);
const GRID_RGB: (f64, f64, f64) = (0.149, 0.149, 0.149);
const DIM_TEXT_RGB: (f64, f64, f64) = (0.541, 0.541, 0.576);
const TITLE_TEXT_RGB: (f64, f64, f64) = (0.631, 0.631, 0.667);
const VALUE_TEXT_RGB: (f64, f64, f64) = (1.0, 1.0, 1.0);

const LEFT_GUTTER: f64 = 36.0;
const RIGHT_PADDING: f64 = 8.0;
const TOP_PADDING: f64 = 34.0;
const BOTTOM_PADDING: f64 = 20.0;
const DATE_LABEL_SLOT_WIDTH: f64 = 68.0;
const DATE_LABEL_GAP: f64 = 8.0;

/// Text alignment for the cairo toy-text helpers.
enum TextAlign {
    Left,
    Center,
    Right,
}

#[derive(Clone, PartialEq)]
struct ChartState {
    title: String,
    data: Vec<(String, i64)>,
    accent_rgb: (f64, f64, f64),
}

impl Default for ChartState {
    fn default() -> Self {
        Self {
            title: String::new(),
            data: Vec::new(),
            accent_rgb: Accent::default().rgb(),
        }
    }
}

/// Reusable bar chart widget: a flat-black `DrawingArea` with accent bars.
pub struct BarChart {
    drawing: gtk4::DrawingArea,
    state: Rc<RefCell<ChartState>>,
}

impl BarChart {
    pub fn new() -> Self {
        let state = Rc::new(RefCell::new(ChartState::default()));
        let drawing = gtk4::DrawingArea::builder()
            .content_height(CHART_HEIGHT)
            .height_request(CHART_HEIGHT)
            .hexpand(true)
            .vexpand(false)
            .css_classes(["insights-chart"])
            .build();
        let draw_state = Rc::clone(&state);
        drawing.set_draw_func(move |_, ctx, width, height| {
            let state = draw_state.borrow();
            draw_chart(ctx, width, height, &state);
        });
        Self { drawing, state }
    }

    /// The widget to append into a container.
    pub fn widget(&self) -> &gtk4::DrawingArea {
        &self.drawing
    }

    /// Uses the selected Studio accent for the bars.
    pub fn set_accent(&self, accent: Accent) {
        let mut state = self.state.borrow_mut();
        if state.accent_rgb != accent.rgb() {
            state.accent_rgb = accent.rgb();
            drop(state);
            self.drawing.queue_draw();
        }
    }

    /// Sets the chart title and the ordered day → count series.
    pub fn set_chart(&self, title: &str, data: &[(String, i64)]) {
        let mut state = self.state.borrow_mut();
        state.title = title.to_string();
        state.data = data.to_vec();
        drop(state);
        self.drawing.queue_draw();
    }
}

impl Default for BarChart {
    fn default() -> Self {
        Self::new()
    }
}

/// Returns the maximum count in `data`, or `None` when the series is empty.
pub fn max_value(data: &[(String, i64)]) -> Option<i64> {
    data.iter()
        .map(|(_, value)| *value)
        .max()
        .map(|max| max.max(0))
}

/// Index of the first bar holding the maximum value, if any.
pub fn tallest_index(data: &[(String, i64)]) -> Option<usize> {
    let max = max_value(data)?;
    data.iter().position(|(_, value)| (*value).max(0) == max)
}

/// Scales `value` against `max` into a bar height, clamped to `plot_height`.
pub fn bar_height(value: i64, max: i64, plot_height: f64) -> f64 {
    if value <= 0 || max <= 0 || plot_height <= 0.0 {
        return 0.0;
    }
    (value as f64 / max as f64 * plot_height).clamp(0.0, plot_height)
}

/// Number of date labels that fit across `plot_width` without crowding.
pub fn max_label_slots(plot_width: f64, label_width: f64, gap: f64) -> usize {
    if !plot_width.is_finite() || !label_width.is_finite() || !gap.is_finite() {
        return 1;
    }
    let spacing = (label_width + gap).max(1.0);
    ((plot_width / spacing).floor() as usize).max(1)
}

/// Picks at most `max_labels` indices, keeping the endpoints and spreading the
/// rest evenly (first/middle/last when only three fit).
pub fn thin_label_indices(count: usize, max_labels: usize) -> Vec<usize> {
    if count == 0 || max_labels == 0 {
        return Vec::new();
    }
    if count <= max_labels {
        return (0..count).collect();
    }
    if max_labels == 1 {
        return vec![0];
    }
    (0..max_labels)
        .map(|i| i * (count - 1) / (max_labels - 1))
        .collect()
}

fn draw_chart(ctx: &cairo::Context, width: i32, height: i32, state: &ChartState) {
    let w = width.max(1) as f64;
    let h = height.max(1) as f64;

    ctx.set_source_rgb(BACKGROUND_RGB.0, BACKGROUND_RGB.1, BACKGROUND_RGB.2);
    ctx.rectangle(0.0, 0.0, w, h);
    let _ = ctx.fill();

    if !state.title.is_empty() {
        draw_text(
            ctx,
            8.0,
            16.0,
            &state.title,
            13.0,
            TITLE_TEXT_RGB,
            TextAlign::Left,
        );
    }

    let Some(max) = max_value(&state.data) else {
        draw_text(
            ctx,
            8.0,
            h / 2.0,
            "no data in window",
            12.0,
            DIM_TEXT_RGB,
            TextAlign::Left,
        );
        return;
    };

    let plot_left = LEFT_GUTTER.min((w * 0.25).max(0.0));
    let plot_right = (w - RIGHT_PADDING).max(plot_left + 1.0);
    let plot_top = TOP_PADDING.min((h * 0.35).max(0.0));
    let plot_bottom = (h - BOTTOM_PADDING).max(plot_top + 1.0);
    let plot_width = (plot_right - plot_left).max(1.0);
    let plot_height = (plot_bottom - plot_top).max(1.0);

    // Baseline and top guide.
    ctx.set_source_rgb(GRID_RGB.0, GRID_RGB.1, GRID_RGB.2);
    ctx.set_line_width(1.0);
    ctx.move_to(plot_left, plot_bottom + 0.5);
    ctx.line_to(plot_right, plot_bottom + 0.5);
    let _ = ctx.stroke();
    ctx.move_to(plot_left, plot_top + 0.5);
    ctx.line_to(plot_right, plot_top + 0.5);
    let _ = ctx.stroke();

    // Y-axis maximum label in the left gutter.
    draw_text(
        ctx,
        (plot_left - 6.0).max(2.0),
        plot_top + 10.0,
        &max.to_string(),
        11.0,
        DIM_TEXT_RGB,
        TextAlign::Right,
    );

    let count = state.data.len();
    let slot = plot_width / count as f64;
    let bar_width = (slot * 0.68).clamp(2.0, 28.0).min(slot.max(1.0));

    for (index, (_, value)) in state.data.iter().enumerate() {
        let height_px = bar_height(*value, max, plot_height);
        if height_px <= 0.0 {
            continue;
        }
        let x = plot_left + index as f64 * slot + (slot - bar_width) / 2.0;
        let y = plot_bottom - height_px;
        ctx.set_source_rgb(state.accent_rgb.0, state.accent_rgb.1, state.accent_rgb.2);
        ctx.rectangle(x, y, bar_width, height_px);
        let _ = ctx.fill();
    }

    // Show the tallest bar's value above it.
    if max > 0 {
        if let Some(index) = tallest_index(&state.data) {
            let center = plot_left + index as f64 * slot + slot / 2.0;
            draw_text(
                ctx,
                center,
                (plot_top - 5.0).max(16.0),
                &max.to_string(),
                11.0,
                VALUE_TEXT_RGB,
                TextAlign::Center,
            );
        }
    }

    // Date labels thinned to fit (first/mid/last when space is tight).
    let max_labels = max_label_slots(plot_width, DATE_LABEL_SLOT_WIDTH, DATE_LABEL_GAP);
    for index in thin_label_indices(count, max_labels) {
        let (day, _) = &state.data[index];
        let short = format_short_date(day);
        let label = if short.is_empty() {
            day.as_str()
        } else {
            &short
        };
        let center = plot_left + index as f64 * slot + slot / 2.0;
        draw_text(
            ctx,
            center,
            h - 5.0,
            label,
            10.0,
            DIM_TEXT_RGB,
            TextAlign::Center,
        );
    }
}

fn draw_text(
    ctx: &cairo::Context,
    x: f64,
    y: f64,
    text: &str,
    size: f64,
    color: (f64, f64, f64),
    align: TextAlign,
) {
    ctx.set_source_rgb(color.0, color.1, color.2);
    ctx.select_font_face(
        "IBM Plex Mono",
        cairo::FontSlant::Normal,
        cairo::FontWeight::Normal,
    );
    ctx.set_font_size(size);
    let width = match ctx.text_extents(text) {
        Ok(extents) => extents.width(),
        Err(_) => 0.0,
    };
    let start_x = match align {
        TextAlign::Left => x,
        TextAlign::Center => x - width / 2.0,
        TextAlign::Right => x - width,
    };
    ctx.move_to(start_x, y);
    let _ = ctx.show_text(text);
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn thinning_keeps_endpoints_and_spreads_labels() {
        assert_eq!(thin_label_indices(0, 3), Vec::<usize>::new());
        assert_eq!(thin_label_indices(2, 0), Vec::<usize>::new());
        assert_eq!(thin_label_indices(3, 3), vec![0, 1, 2]);
        assert_eq!(thin_label_indices(7, 3), vec![0, 3, 6]);
        assert_eq!(thin_label_indices(7, 4), vec![0, 2, 4, 6]);
        assert_eq!(thin_label_indices(10, 3), vec![0, 4, 9]);
        assert_eq!(thin_label_indices(5, 1), vec![0]);
    }

    #[test]
    fn label_slots_scale_with_available_width() {
        assert_eq!(max_label_slots(760.0, 68.0, 8.0), 10);
        assert_eq!(max_label_slots(70.0, 68.0, 8.0), 1);
        assert_eq!(max_label_slots(0.0, 68.0, 8.0), 1);
        assert_eq!(max_label_slots(f64::NAN, 68.0, 8.0), 1);
    }

    #[test]
    fn max_scaling_and_tallest_bar() {
        let data = vec![
            ("2026-12-15".to_string(), 0),
            ("2026-12-16".to_string(), 3),
            ("2026-12-17".to_string(), 6),
        ];
        assert_eq!(max_value(&data), Some(6));
        assert_eq!(tallest_index(&data), Some(2));
        assert!((bar_height(3, 6, 80.0) - 40.0).abs() < 1e-9);
        assert!((bar_height(6, 6, 80.0) - 80.0).abs() < 1e-9);
        assert_eq!(bar_height(12, 6, 80.0), 80.0);
        assert_eq!(bar_height(0, 6, 80.0), 0.0);
        assert_eq!(bar_height(3, 0, 80.0), 0.0);
        assert_eq!(bar_height(3, 6, 0.0), 0.0);
    }

    #[test]
    fn empty_series_has_no_max_and_all_zero_is_flat() {
        assert_eq!(max_value(&[]), None);
        assert_eq!(tallest_index(&[]), None);
        let zeros = vec![("2026-12-17".to_string(), 0)];
        assert_eq!(max_value(&zeros), Some(0));
        assert_eq!(tallest_index(&zeros), Some(0));
        assert_eq!(bar_height(0, 0, 80.0), 0.0);
    }
}
