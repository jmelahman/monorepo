use super::data::ChartState;
use super::interaction::BarChart;
use super::layout::{
    BOTTOM_PADDING, DATE_LABEL_GAP, DATE_LABEL_SLOT_WIDTH, HORIZONTAL_BOTTOM_PADDING,
    HORIZONTAL_TOP_PADDING, HORIZONTAL_VALUE_WIDTH, LEFT_GUTTER, RIGHT_PADDING, TOP_PADDING,
};
use super::{
    bar_height, compact_date, format_chart_float, format_chart_value, label_stride, line_segments,
    max_value, positive_total, series_max, tallest_index, thin_label_indices, ChartMode,
};
use gtk4::gdk;
use gtk4::graphene;
use gtk4::gsk;
use gtk4::pango;
use gtk4::prelude::*;
use gtk4::Snapshot;

const BACKGROUND_RGB: (f64, f64, f64) = (0.0, 0.0, 0.0);
const GRID_RGB: (f64, f64, f64) = (0.122, 0.122, 0.137);
const TRACK_RGB: (f64, f64, f64) = (0.086, 0.086, 0.098);
const DIM_TEXT_RGB: (f64, f64, f64) = (0.541, 0.541, 0.576);
const TITLE_TEXT_RGB: (f64, f64, f64) = (0.631, 0.631, 0.667);
const VALUE_TEXT_RGB: (f64, f64, f64) = (1.0, 1.0, 1.0);
/// Amber used for a chart's second series and warning segments.
pub const WARNING_RGB: (f64, f64, f64) = (0.984, 0.749, 0.141);
const ERROR_RGB: (f64, f64, f64) = (0.973, 0.443, 0.443);

/// Text alignment for snapshot text nodes.
enum TextAlign {
    Left,
    Center,
    Right,
}

fn rgba(rgb: (f64, f64, f64)) -> gdk::RGBA {
    gdk::RGBA::new(rgb.0 as f32, rgb.1 as f32, rgb.2 as f32, 1.0)
}

fn append_rect(snapshot: &Snapshot, x: f64, y: f64, width: f64, height: f64, color: gdk::RGBA) {
    if width <= 0.0 || height <= 0.0 {
        return;
    }
    let rect = graphene::Rect::new(x as f32, y as f32, width as f32, height as f32);
    snapshot.append_color(&color, &rect);
}

fn rgba_alpha(rgb: (f64, f64, f64), alpha: f32) -> gdk::RGBA {
    gdk::RGBA::new(rgb.0 as f32, rgb.1 as f32, rgb.2 as f32, alpha)
}

pub(super) fn draw_chart(
    widget: &BarChart,
    snapshot: &Snapshot,
    width: f64,
    height: f64,
    state: &ChartState,
) {
    let w = width.max(1.0);
    let h = height.max(1.0);

    if state.mode == ChartMode::Spark {
        draw_sparkline(snapshot, w, h, state);
        return;
    }

    append_rect(snapshot, 0.0, 0.0, w, h, rgba(BACKGROUND_RGB));

    if !state.title.is_empty() {
        draw_text(
            widget,
            snapshot,
            (0.0, 2.0),
            &state.title,
            12.0,
            TITLE_TEXT_RGB,
            TextAlign::Left,
        );
    }

    match state.mode {
        ChartMode::Vertical => draw_vertical_chart(widget, snapshot, w, h, state),
        ChartMode::Horizontal => draw_horizontal_chart(widget, snapshot, w, h, state),
        ChartMode::Stacked => draw_stacked_chart(widget, snapshot, w, h, state),
        ChartMode::Line => draw_line_chart(widget, snapshot, w, h, state),
        ChartMode::Spark => {}
    }
}

/// Draws thinned compact date labels under bucket centers.
fn draw_date_labels(
    widget: &BarChart,
    snapshot: &Snapshot,
    labels: &[&str],
    plot_left: f64,
    slot: f64,
    y: f64,
) {
    let count = labels.len();
    let stride = label_stride(
        count,
        slot * count as f64,
        DATE_LABEL_SLOT_WIDTH,
        DATE_LABEL_GAP,
    );
    for index in thin_label_indices(count, stride) {
        let center = plot_left + index as f64 * slot + slot / 2.0;
        draw_text(
            widget,
            snapshot,
            (center, y),
            &compact_date(labels[index]),
            10.0,
            DIM_TEXT_RGB,
            TextAlign::Center,
        );
    }
}

fn line_path(points: &[(f64, f64)]) -> Option<gsk::Path> {
    let (first, rest) = points.split_first()?;
    let builder = gsk::PathBuilder::new();
    builder.move_to(first.0 as f32, first.1 as f32);
    for (x, y) in rest {
        builder.line_to(*x as f32, *y as f32);
    }
    Some(builder.to_path())
}

fn area_path(points: &[(f64, f64)], baseline: f64) -> Option<gsk::Path> {
    let (first, last) = (points.first()?, points.last()?);
    let builder = gsk::PathBuilder::new();
    builder.move_to(first.0 as f32, baseline as f32);
    for (x, y) in points {
        builder.line_to(*x as f32, *y as f32);
    }
    builder.line_to(last.0 as f32, baseline as f32);
    builder.close();
    Some(builder.to_path())
}

fn draw_line_chart(widget: &BarChart, snapshot: &Snapshot, w: f64, h: f64, state: &ChartState) {
    let data_max = series_max(&state.series);
    let Some(max) = state
        .scale_max_f
        .filter(|m| *m > 0.0)
        .map(|m| data_max.map_or(m, |d| d.max(m)))
        .or(data_max)
    else {
        draw_text(
            widget,
            snapshot,
            (0.0, h / 2.0 - 8.0),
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
    let plot_bottom = (h - BOTTOM_PADDING - 6.0).max(plot_top + 1.0);
    let plot_width = (plot_right - plot_left).max(1.0);
    let plot_height = (plot_bottom - plot_top).max(1.0);

    let grid = rgba(GRID_RGB);
    for frac in [0.0, 0.5, 1.0] {
        append_rect(
            snapshot,
            plot_left,
            plot_top + plot_height * frac,
            plot_width,
            1.0,
            grid,
        );
    }
    for (frac, value) in [(0.0, max), (0.5, max / 2.0)] {
        draw_text(
            widget,
            snapshot,
            (
                (plot_left - 6.0).max(2.0),
                plot_top + plot_height * frac - 6.0,
            ),
            &format_chart_float(value, state.value_format),
            10.0,
            DIM_TEXT_RGB,
            TextAlign::Right,
        );
    }

    let count = state.data.len().max(1);
    let slot = plot_width / count as f64;
    let to_xy = |(i, v): (usize, f64)| {
        (
            plot_left + i as f64 * slot + slot / 2.0,
            plot_bottom - (v.max(0.0) / max).min(1.0) * plot_height,
        )
    };
    let stroke = gsk::Stroke::new(2.0);
    let dots = count <= 45;
    for series in &state.series {
        let color = series.color.unwrap_or(state.accent_rgb);
        for run in line_segments(&series.values) {
            let points: Vec<(f64, f64)> = run.into_iter().map(to_xy).collect();
            if let Some(path) = area_path(&points, plot_bottom) {
                snapshot.append_fill(&path, gsk::FillRule::Winding, &rgba_alpha(color, 0.10));
            }
            if points.len() > 1 {
                if let Some(path) = line_path(&points) {
                    snapshot.append_stroke(&path, &stroke, &rgba(color));
                }
            }
            if dots || points.len() == 1 {
                for (x, y) in &points {
                    append_rect(snapshot, x - 2.0, y - 2.0, 4.0, 4.0, rgba(color));
                }
            }
        }
    }

    // Legend, right-aligned on the title row: swatch + label + latest value.
    let mut legend_right = w - RIGHT_PADDING;
    for series in state.series.iter().rev() {
        if series.label.is_empty() {
            continue;
        }
        let color = series.color.unwrap_or(state.accent_rgb);
        let latest = series
            .values
            .iter()
            .rev()
            .flatten()
            .next()
            .map(|v| format!(" {}", format_chart_float(*v, state.value_format)))
            .unwrap_or_default();
        let text = format!("{}{}", series.label, latest);
        let text_width = text.chars().count() as f64 * 6.2;
        draw_text(
            widget,
            snapshot,
            (legend_right, 3.0),
            &text,
            10.0,
            DIM_TEXT_RGB,
            TextAlign::Right,
        );
        append_rect(
            snapshot,
            legend_right - text_width - 12.0,
            7.0,
            8.0,
            8.0,
            rgba(color),
        );
        legend_right -= text_width + 24.0;
    }

    let labels: Vec<&str> = state.data.iter().map(|(l, _)| l.as_str()).collect();
    draw_date_labels(widget, snapshot, &labels, plot_left, slot, h - 14.0);
}

fn draw_sparkline(snapshot: &Snapshot, w: f64, h: f64, state: &ChartState) {
    let Some(series) = state.series.first() else {
        return;
    };
    let count = series.values.len();
    let baseline = h - 1.0;
    let max = state
        .scale_max_f
        .filter(|m| *m > 0.0)
        .or_else(|| series_max(std::slice::from_ref(series)));
    let Some(max) = max.filter(|_| count > 0) else {
        append_rect(snapshot, 0.0, baseline, w, 1.0, rgba(GRID_RGB));
        return;
    };
    append_rect(snapshot, 0.0, baseline, w, 1.0, rgba(GRID_RGB));
    let slot = w / count as f64;
    let top = 3.0;
    let to_xy = |(i, v): (usize, f64)| {
        (
            i as f64 * slot + slot / 2.0,
            baseline - (v.max(0.0) / max).min(1.0) * (baseline - top),
        )
    };
    let color = series.color.unwrap_or(state.accent_rgb);
    let stroke = gsk::Stroke::new(1.5);
    let mut last_point = None;
    for run in line_segments(&series.values) {
        let points: Vec<(f64, f64)> = run.into_iter().map(to_xy).collect();
        if let Some(path) = area_path(&points, baseline) {
            snapshot.append_fill(&path, gsk::FillRule::Winding, &rgba_alpha(color, 0.16));
        }
        if points.len() > 1 {
            if let Some(path) = line_path(&points) {
                snapshot.append_stroke(&path, &stroke, &rgba(color));
            }
        } else if let Some((x, y)) = points.first() {
            append_rect(snapshot, x - 1.5, y - 1.5, 3.0, 3.0, rgba(color));
        }
        last_point = points.last().copied();
    }
    if let Some((x, y)) = last_point {
        append_rect(snapshot, x - 2.5, y - 2.5, 5.0, 5.0, rgba(color));
    }
}

fn draw_vertical_chart(widget: &BarChart, snapshot: &Snapshot, w: f64, h: f64, state: &ChartState) {
    let Some(max) = max_value(&state.data) else {
        draw_text(
            widget,
            snapshot,
            (8.0, h / 2.0 - 8.0),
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
    let plot_bottom = (h - BOTTOM_PADDING - 6.0).max(plot_top + 1.0);
    let plot_width = (plot_right - plot_left).max(1.0);
    let plot_height = (plot_bottom - plot_top).max(1.0);

    // Baseline and top guide.
    let grid = rgba(GRID_RGB);
    append_rect(snapshot, plot_left, plot_bottom, plot_width, 1.0, grid);
    append_rect(snapshot, plot_left, plot_top, plot_width, 1.0, grid);

    // Y-axis maximum label in the left gutter.
    draw_text(
        widget,
        snapshot,
        ((plot_left - 6.0).max(2.0), plot_top),
        &format_chart_value(max, state.value_format),
        11.0,
        DIM_TEXT_RGB,
        TextAlign::Right,
    );

    let count = state.data.len();
    let slot = plot_width / count as f64;
    let bar_width = (slot * 0.68).clamp(2.0, 96.0).min(slot.max(1.0));
    let bar_color = rgba(state.accent_rgb);

    for (index, (_, value)) in state.data.iter().enumerate() {
        let height_px = bar_height(*value, max, plot_height);
        if height_px <= 0.0 {
            continue;
        }
        let x = plot_left + index as f64 * slot + (slot - bar_width) / 2.0;
        let y = plot_bottom - height_px;
        append_rect(snapshot, x, y, bar_width, height_px, bar_color);
    }

    // Show the tallest bar's value above it.
    if let Some(index) = tallest_index(&state.data) {
        let center = plot_left + index as f64 * slot + slot / 2.0;
        draw_text(
            widget,
            snapshot,
            (center, (plot_top - 16.0).max(18.0)),
            &format_chart_value(max, state.value_format),
            11.0,
            VALUE_TEXT_RGB,
            TextAlign::Center,
        );
    }

    // Date labels thinned so neighboring centers stay at least one label apart.
    let labels: Vec<&str> = state.data.iter().map(|(l, _)| l.as_str()).collect();
    draw_date_labels(
        widget,
        snapshot,
        &labels,
        plot_left,
        slot,
        (h - 14.0).max(plot_bottom + 1.0),
    );
}

fn draw_horizontal_chart(
    widget: &BarChart,
    snapshot: &Snapshot,
    w: f64,
    h: f64,
    state: &ChartState,
) {
    let Some(data_max) = max_value(&state.data) else {
        draw_text(
            widget,
            snapshot,
            (8.0, 24.0),
            "no usage recorded",
            12.0,
            DIM_TEXT_RGB,
            TextAlign::Left,
        );
        return;
    };
    let max = state
        .scale_max
        .filter(|m| *m > 0)
        .unwrap_or(data_max)
        .max(data_max);

    let plot_left = (w * 0.30).clamp(96.0, 200.0).min((w * 0.55).max(60.0));
    let plot_right = (w - HORIZONTAL_VALUE_WIDTH).max(plot_left + 20.0);
    let plot_width = (plot_right - plot_left).max(1.0);
    let plot_top = HORIZONTAL_TOP_PADDING.min((h * 0.4).max(0.0));
    let plot_bottom = (h - HORIZONTAL_BOTTOM_PADDING).max(plot_top + 1.0);
    let row_height = (plot_bottom - plot_top) / state.data.len().max(1) as f64;
    let bar_thickness = (row_height * 0.58).clamp(4.0, 18.0);
    let bar_color = rgba(state.accent_rgb);
    let track_color = rgba(TRACK_RGB);

    for (index, (label, value)) in state.data.iter().enumerate() {
        let row_top = plot_top + index as f64 * row_height;
        let center = row_top + row_height / 2.0;
        let text_y = center - 6.5;

        draw_text(
            widget,
            snapshot,
            (8.0, text_y),
            label,
            11.0,
            TITLE_TEXT_RGB,
            TextAlign::Left,
        );

        let bar_y = center - bar_thickness / 2.0;
        append_rect(
            snapshot,
            plot_left,
            bar_y,
            plot_width,
            bar_thickness,
            track_color,
        );
        let length = bar_height(*value, max, plot_width);
        append_rect(snapshot, plot_left, bar_y, length, bar_thickness, bar_color);

        let value_text = state
            .value_labels
            .get(index)
            .cloned()
            .unwrap_or_else(|| value.to_string());
        draw_text(
            widget,
            snapshot,
            (w - 8.0, text_y),
            &value_text,
            11.0,
            VALUE_TEXT_RGB,
            TextAlign::Right,
        );
    }
}

fn draw_stacked_chart(widget: &BarChart, snapshot: &Snapshot, w: f64, _h: f64, state: &ChartState) {
    let total = positive_total(&state.data);
    if total <= 0 {
        draw_text(
            widget,
            snapshot,
            (8.0, 26.0),
            "no outcomes in window",
            12.0,
            DIM_TEXT_RGB,
            TextAlign::Left,
        );
        return;
    }

    let plot_left = 8.0;
    let plot_right = (w - RIGHT_PADDING).max(plot_left + 1.0);
    let plot_width = (plot_right - plot_left).max(1.0);
    let bar_top = 26.0;
    let bar_height_px = 18.0;
    let colors = [state.accent_rgb, WARNING_RGB, ERROR_RGB];

    let mut x = plot_left;
    for (index, (_, value)) in state.data.iter().enumerate() {
        let segment = bar_height(*value, total, plot_width);
        if segment <= 0.0 {
            continue;
        }
        let color = colors.get(index).copied().unwrap_or(state.accent_rgb);
        append_rect(snapshot, x, bar_top, segment, bar_height_px, rgba(color));
        x += segment;
    }

    // Legend row: coloured swatch, label, and count for each outcome.
    let legend_y = bar_top + bar_height_px + 12.0;
    let mut legend_x = plot_left;
    for (index, (label, value)) in state.data.iter().enumerate() {
        let color = colors.get(index).copied().unwrap_or(state.accent_rgb);
        append_rect(snapshot, legend_x, legend_y + 3.0, 8.0, 8.0, rgba(color));
        let text = format!("{} {}", label, (*value).max(0));
        draw_text(
            widget,
            snapshot,
            (legend_x + 12.0, legend_y),
            &text,
            11.0,
            DIM_TEXT_RGB,
            TextAlign::Left,
        );
        legend_x += 12.0 + text.chars().count() as f64 * 7.0 + 18.0;
    }
}

fn draw_text(
    widget: &BarChart,
    snapshot: &Snapshot,
    (x, y): (f64, f64),
    text: &str,
    size: f64,
    color: (f64, f64, f64),
    align: TextAlign,
) {
    let layout = widget.create_pango_layout(Some(text));
    let mut description = pango::FontDescription::new();
    description.set_family("IBM Plex Mono");
    description.set_absolute_size(size * f64::from(pango::SCALE));
    layout.set_font_description(Some(&description));
    let (pixel_width, _) = layout.pixel_size();
    let width = f64::from(pixel_width.max(0));
    let start_x = match align {
        TextAlign::Left => x,
        TextAlign::Center => x - width / 2.0,
        TextAlign::Right => x - width,
    };
    snapshot.save();
    snapshot.translate(&graphene::Point::new(start_x as f32, y as f32));
    snapshot.append_layout(&layout, &rgba(color));
    snapshot.restore();
}
