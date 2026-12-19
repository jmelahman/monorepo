//! Dependency-free bar, line and sparkline charts painted with GTK4 snapshot
//! render nodes.

use super::progress::format_short_date;
use crate::api::format_human_duration;
use crate::theme::Accent;
use gtk4::gdk;
use gtk4::glib;
use gtk4::graphene;
use gtk4::gsk;
use gtk4::pango;
use gtk4::prelude::*;
use gtk4::subclass::prelude::*;
use gtk4::Snapshot;
use std::cell::RefCell;

/// Default height of a vertical insights chart.
pub const CHART_HEIGHT: i32 = 190;
/// Default height of a bare sparkline.
pub const SPARK_HEIGHT: i32 = 30;

const BACKGROUND_RGB: (f64, f64, f64) = (0.0, 0.0, 0.0);
const GRID_RGB: (f64, f64, f64) = (0.122, 0.122, 0.137);
const TRACK_RGB: (f64, f64, f64) = (0.086, 0.086, 0.098);
const DIM_TEXT_RGB: (f64, f64, f64) = (0.541, 0.541, 0.576);
const TITLE_TEXT_RGB: (f64, f64, f64) = (0.631, 0.631, 0.667);
const VALUE_TEXT_RGB: (f64, f64, f64) = (1.0, 1.0, 1.0);
/// Amber used for a chart's second series and warning segments.
pub const WARNING_RGB: (f64, f64, f64) = (0.984, 0.749, 0.141);
const ERROR_RGB: (f64, f64, f64) = (0.973, 0.443, 0.443);

const LEFT_GUTTER: f64 = 40.0;
const RIGHT_PADDING: f64 = 8.0;
const TOP_PADDING: f64 = 28.0;
const BOTTOM_PADDING: f64 = 12.0;
const DATE_LABEL_SLOT_WIDTH: f64 = 48.0;
const DATE_LABEL_GAP: f64 = 8.0;

const HORIZONTAL_TOP_PADDING: f64 = 26.0;
const HORIZONTAL_BOTTOM_PADDING: f64 = 0.0;
const HORIZONTAL_ROW_HEIGHT: f64 = 24.0;
const HORIZONTAL_MIN_HEIGHT: i32 = 54;
const HORIZONTAL_VALUE_WIDTH: f64 = 64.0;

const STACKED_HEIGHT: i32 = 76;

/// Text alignment for snapshot text nodes.
enum TextAlign {
    Left,
    Center,
    Right,
}

/// How a [`BarChart`] lays out its data: day columns, labelled rows, a
/// single stacked proportion bar, titled line series over time, or a bare
/// sparkline.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Default)]
pub enum ChartMode {
    #[default]
    Vertical,
    Horizontal,
    Stacked,
    Line,
    Spark,
}

/// How numeric chart values are rendered beside bars and axes.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Default)]
pub enum ChartValueFormat {
    #[default]
    Count,
    SecondsAsHours,
    /// A fraction in `0.0..=1.0`, shown as a whole percent.
    Percent,
    /// Seconds, shown humanized (`2h 15m`).
    Duration,
}

/// One line of a line chart or sparkline: a value per bucket, `None` where
/// the bucket has no sample (the line breaks there). `color` defaults to the
/// accent.
#[derive(Clone, Debug, PartialEq, Default)]
pub struct LineSeries {
    pub label: String,
    pub values: Vec<Option<f64>>,
    pub color: Option<(f64, f64, f64)>,
}

#[derive(Clone, PartialEq)]
struct ChartState {
    title: String,
    data: Vec<(String, i64)>,
    accent_rgb: (f64, f64, f64),
    mode: ChartMode,
    scale_max: Option<i64>,
    value_labels: Vec<String>,
    value_format: ChartValueFormat,
    series: Vec<LineSeries>,
    scale_max_f: Option<f64>,
    height: Option<i32>,
}

impl Default for ChartState {
    fn default() -> Self {
        Self {
            title: String::new(),
            data: Vec::new(),
            accent_rgb: Accent::default().rgb(),
            mode: ChartMode::Vertical,
            scale_max: None,
            value_labels: Vec::new(),
            value_format: ChartValueFormat::Count,
            series: Vec::new(),
            scale_max_f: None,
            height: None,
        }
    }
}

mod imp {
    use super::*;

    #[derive(Default)]
    pub struct BarChartInner {
        pub(super) state: RefCell<ChartState>,
    }

    #[glib::object_subclass]
    impl ObjectSubclass for BarChartInner {
        const NAME: &'static str = "KanbanBarChart";
        type Type = BarChart;
        type ParentType = gtk4::Widget;
    }

    impl ObjectImpl for BarChartInner {
        fn constructed(&self) {
            self.parent_constructed();
            let obj = self.obj();
            obj.set_hexpand(true);
            obj.set_vexpand(false);
            obj.add_css_class("insights-chart");
        }
    }

    impl WidgetImpl for BarChartInner {
        fn measure(&self, orientation: gtk4::Orientation, _for_size: i32) -> (i32, i32, i32, i32) {
            let state = self.state.borrow();
            let chart_height = match state.mode {
                ChartMode::Vertical | ChartMode::Line => state.height.unwrap_or(CHART_HEIGHT),
                ChartMode::Horizontal => horizontal_height(state.data.len()),
                ChartMode::Stacked => STACKED_HEIGHT,
                ChartMode::Spark => state.height.unwrap_or(SPARK_HEIGHT),
            };
            let natural_width = if state.mode == ChartMode::Spark {
                120
            } else {
                360
            };
            drop(state);
            match orientation {
                gtk4::Orientation::Horizontal => (0, natural_width, -1, -1),
                gtk4::Orientation::Vertical => (chart_height, chart_height, -1, -1),
                _ => (0, 0, -1, -1),
            }
        }

        fn snapshot(&self, snapshot: &Snapshot) {
            let obj = self.obj();
            let width = f64::from(obj.width());
            let height = f64::from(obj.height());
            let state = self.state.borrow();
            draw_chart(&obj, snapshot, width, height, &state);
        }
    }
}

glib::wrapper! {
    /// Reusable bar chart widget: a flat-black canvas with accent bars,
    /// supporting vertical day columns, horizontal labelled rows, and a
    /// stacked outcome bar.
    pub struct BarChart(ObjectSubclass<imp::BarChartInner>)
        @extends gtk4::Widget,
        @implements gtk4::Accessible, gtk4::Buildable, gtk4::ConstraintTarget;
}

impl BarChart {
    pub fn new() -> Self {
        glib::Object::builder().build()
    }

    /// The widget to append into a container.
    pub fn widget(&self) -> &Self {
        self
    }

    /// Uses the selected Studio accent for the bars.
    pub fn set_accent(&self, accent: Accent) {
        let mut state = self.imp().state.borrow_mut();
        if state.accent_rgb != accent.rgb() {
            state.accent_rgb = accent.rgb();
            drop(state);
            self.queue_draw();
        }
    }

    /// Sets the chart title and the ordered day → count series.
    pub fn set_chart(&self, title: &str, data: &[(String, i64)]) {
        let mut state = self.imp().state.borrow_mut();
        state.title = title.to_string();
        state.data = data.to_vec();
        state.mode = ChartMode::Vertical;
        state.scale_max = None;
        state.value_labels.clear();
        state.value_format = ChartValueFormat::Count;
        drop(state);
        self.queue_draw();
    }

    /// Sets a horizontal chart of labelled rows → values.
    pub fn set_horizontal_chart(&self, title: &str, data: &[(String, i64)]) {
        let mut state = self.imp().state.borrow_mut();
        state.title = title.to_string();
        state.data = data.to_vec();
        state.mode = ChartMode::Horizontal;
        state.scale_max = None;
        state.value_labels.clear();
        state.value_format = ChartValueFormat::Count;
        drop(state);
        self.queue_draw();
    }

    /// Sets a single proportion bar with one coloured segment per data entry.
    pub fn set_stacked_chart(&self, title: &str, data: &[(String, i64)]) {
        let mut state = self.imp().state.borrow_mut();
        state.title = title.to_string();
        state.data = data.to_vec();
        state.mode = ChartMode::Stacked;
        state.scale_max = None;
        state.value_labels.clear();
        state.value_format = ChartValueFormat::Count;
        drop(state);
        self.queue_draw();
    }

    /// Sets titled line series over the bucket `labels` (one value per label).
    pub fn set_line_chart(&self, title: &str, labels: &[String], series: &[LineSeries]) {
        let mut state = self.imp().state.borrow_mut();
        state.title = title.to_string();
        state.data = labels.iter().map(|l| (l.clone(), 0)).collect();
        state.series = series.to_vec();
        state.mode = ChartMode::Line;
        state.scale_max = None;
        state.scale_max_f = None;
        state.value_labels.clear();
        state.value_format = ChartValueFormat::Count;
        drop(state);
        self.queue_resize();
        self.queue_draw();
    }

    /// Sets a bare sparkline (no title, axes or labels) of one series.
    pub fn set_sparkline(&self, values: &[Option<f64>]) {
        let mut state = self.imp().state.borrow_mut();
        state.title.clear();
        state.data.clear();
        state.series = vec![LineSeries {
            values: values.to_vec(),
            ..LineSeries::default()
        }];
        state.mode = ChartMode::Spark;
        state.scale_max = None;
        state.scale_max_f = None;
        state.value_labels.clear();
        drop(state);
        self.queue_resize();
        self.queue_draw();
    }

    /// Overrides the default height of a vertical, line or spark chart.
    pub fn set_height(&self, height: i32) {
        let mut state = self.imp().state.borrow_mut();
        state.height = Some(height);
        drop(state);
        self.queue_resize();
    }

    /// Fixes a line chart's or sparkline's y-axis maximum (e.g. 1.0 for rates).
    pub fn set_line_scale_max(&self, max: Option<f64>) {
        let mut state = self.imp().state.borrow_mut();
        state.scale_max_f = max;
        drop(state);
        self.queue_draw();
    }

    /// Overrides the horizontal chart's full-bar maximum (e.g. 100 for %).
    pub fn set_scale_max(&self, max: Option<i64>) {
        let mut state = self.imp().state.borrow_mut();
        state.scale_max = max;
        drop(state);
        self.queue_draw();
    }

    /// Replaces the default numeric row labels in a horizontal chart.
    pub fn set_value_labels(&self, labels: &[String]) {
        let mut state = self.imp().state.borrow_mut();
        state.value_labels = labels.to_vec();
        drop(state);
        self.queue_draw();
    }

    /// Selects how vertical-chart values are formatted (counts or hours).
    pub fn set_value_format(&self, format: ChartValueFormat) {
        let mut state = self.imp().state.borrow_mut();
        state.value_format = format;
        drop(state);
        self.queue_draw();
    }
}

/// Formats a chart value according to the selected display format.
pub fn format_chart_value(value: i64, format: ChartValueFormat) -> String {
    match format {
        ChartValueFormat::Count => value.to_string(),
        _ => format_chart_float(value as f64, format),
    }
}

/// Formats a fractional chart value (line charts) for the display format.
pub fn format_chart_float(value: f64, format: ChartValueFormat) -> String {
    match format {
        ChartValueFormat::Count => {
            if (value - value.round()).abs() < 0.05 {
                format!("{value:.0}")
            } else {
                format!("{value:.1}")
            }
        }
        ChartValueFormat::SecondsAsHours => {
            let hours = value / 3600.0;
            if (hours - hours.round()).abs() < 0.05 {
                format!("{hours:.0}h")
            } else {
                format!("{hours:.1}h")
            }
        }
        ChartValueFormat::Percent => format!("{:.0}%", value * 100.0),
        ChartValueFormat::Duration => format_human_duration(value),
    }
}

/// Short axis label for an ISO day: `Dec 12` (no year).
pub fn compact_date(day: &str) -> String {
    let short = format_short_date(day);
    match short.split_once(',') {
        Some((month_day, _)) => month_day.to_string(),
        None if short.is_empty() => day.to_string(),
        None => short,
    }
}

/// Largest finite value across the series, if any is positive.
pub fn series_max(series: &[LineSeries]) -> Option<f64> {
    series
        .iter()
        .flat_map(|s| s.values.iter().flatten())
        .copied()
        .filter(|v| v.is_finite())
        .fold(None, |acc: Option<f64>, v| {
            Some(acc.map_or(v, |a| a.max(v)))
        })
        .filter(|max| *max > 0.0)
}

/// Splits a series into runs of consecutive present values, as
/// `(index, value)` points, so a line breaks across empty buckets.
pub fn line_segments(values: &[Option<f64>]) -> Vec<Vec<(usize, f64)>> {
    let mut out = Vec::new();
    let mut run = Vec::new();
    for (i, value) in values.iter().enumerate() {
        match value.filter(|v| v.is_finite()) {
            Some(v) => run.push((i, v)),
            None if !run.is_empty() => out.push(std::mem::take(&mut run)),
            None => {}
        }
    }
    if !run.is_empty() {
        out.push(run);
    }
    out
}

impl Default for BarChart {
    fn default() -> Self {
        Self::new()
    }
}

/// Returns the largest positive count in `data`, or `None` when the series is
/// empty or has no activity (all zero/negative).
pub fn max_value(data: &[(String, i64)]) -> Option<i64> {
    data.iter()
        .map(|(_, value)| *value)
        .max()
        .filter(|max| *max > 0)
}

/// Index of the first bar holding the maximum value, if any.
pub fn tallest_index(data: &[(String, i64)]) -> Option<usize> {
    let max = max_value(data)?;
    data.iter().position(|(_, value)| (*value).max(0) == max)
}

/// Scales `value` against `max` into a bar height or length, clamped to the
/// available plot extent.
pub fn bar_height(value: i64, max: i64, plot_height: f64) -> f64 {
    if value <= 0 || max <= 0 || plot_height <= 0.0 {
        return 0.0;
    }
    (value as f64 / max as f64 * plot_height).clamp(0.0, plot_height)
}

/// Height in pixels for a horizontal chart with `rows` labelled rows.
pub fn horizontal_height(rows: usize) -> i32 {
    let needed = HORIZONTAL_TOP_PADDING
        + rows.max(1) as f64 * HORIZONTAL_ROW_HEIGHT
        + HORIZONTAL_BOTTOM_PADDING;
    (needed.ceil() as i32).max(HORIZONTAL_MIN_HEIGHT)
}

/// Total of the positive entries in `data`.
pub fn positive_total(data: &[(String, i64)]) -> i64 {
    data.iter().map(|(_, value)| (*value).max(0)).sum()
}

/// Minimum index step between drawn date labels so adjacent labels keep at
/// least `label_width + gap` pixels between their bar centers.
pub fn label_stride(count: usize, plot_width: f64, label_width: f64, gap: f64) -> usize {
    if count == 0 || !plot_width.is_finite() || !label_width.is_finite() || !gap.is_finite() {
        return 1;
    }
    let slot = (plot_width / count as f64).max(0.0);
    let spacing = (label_width + gap).max(0.0);
    if slot <= 0.0 {
        return count.max(1);
    }
    ((spacing / slot).ceil() as usize).max(1)
}

/// Picks indices separated by at least `min_gap`, keeping the first and last
/// bar and spreading the rest evenly (first/middle/last when space is tight).
pub fn thin_label_indices(count: usize, min_gap: usize) -> Vec<usize> {
    if count == 0 {
        return Vec::new();
    }
    let gap = min_gap.max(1);
    if count == 1 {
        return vec![0];
    }
    let labels = ((count - 1) / gap + 1).max(1);
    if labels == 1 {
        return vec![0];
    }
    (0..labels)
        .map(|i| i * (count - 1) / (labels - 1))
        .collect()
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

fn draw_chart(widget: &BarChart, snapshot: &Snapshot, width: f64, height: f64, state: &ChartState) {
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

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn thinning_keeps_endpoints_and_minimum_gap() {
        assert_eq!(thin_label_indices(0, 2), Vec::<usize>::new());
        assert_eq!(thin_label_indices(3, 1), vec![0, 1, 2]);
        assert_eq!(thin_label_indices(7, 2), vec![0, 2, 4, 6]);
        assert_eq!(thin_label_indices(8, 2), vec![0, 2, 4, 7]);
        assert_eq!(thin_label_indices(8, 3), vec![0, 3, 7]);
        assert_eq!(thin_label_indices(10, 3), vec![0, 3, 6, 9]);
        assert_eq!(thin_label_indices(5, 99), vec![0]);
    }

    #[test]
    fn label_stride_prevents_adjacent_overlap() {
        // count=8, plot_width=456 -> slot=57; 68+8=76px spacing needs stride 2.
        let stride = label_stride(8, 456.0, 68.0, 8.0);
        assert_eq!(stride, 2);
        let indices = thin_label_indices(8, stride);
        assert_eq!(indices, vec![0, 2, 4, 7]);
        assert!(indices.windows(2).all(|pair| pair[1] - pair[0] >= stride));
        assert_eq!(indices.first(), Some(&0));
        assert_eq!(indices.last(), Some(&7));

        assert_eq!(label_stride(7, 760.0, 68.0, 8.0), 1);
        assert_eq!(label_stride(8, 300.0, 68.0, 8.0), 3);
        assert_eq!(label_stride(0, 456.0, 68.0, 8.0), 1);
        assert_eq!(label_stride(8, f64::NAN, 68.0, 8.0), 1);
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
    fn empty_and_all_zero_series_are_displayed_empty() {
        assert_eq!(max_value(&[]), None);
        assert_eq!(tallest_index(&[]), None);
        let zeros = vec![("2026-12-16".to_string(), 0), ("2026-12-17".to_string(), 0)];
        assert_eq!(max_value(&zeros), None);
        assert_eq!(tallest_index(&zeros), None);
        assert_eq!(positive_total(&zeros), 0);
        assert_eq!(bar_height(0, 0, 80.0), 0.0);
    }

    #[test]
    fn line_segments_break_on_missing_buckets() {
        let values = [Some(1.0), Some(2.0), None, Some(4.0), None, None];
        assert_eq!(
            line_segments(&values),
            vec![vec![(0, 1.0), (1, 2.0)], vec![(3, 4.0)]]
        );
        assert!(line_segments(&[None, None]).is_empty());
        assert!(line_segments(&[Some(f64::NAN)]).is_empty());
        let series = vec![
            LineSeries {
                values: values.to_vec(),
                ..LineSeries::default()
            },
            LineSeries {
                values: vec![Some(0.5)],
                ..LineSeries::default()
            },
        ];
        assert_eq!(series_max(&series), Some(4.0));
        assert_eq!(series_max(&[]), None);
    }

    #[test]
    fn float_formats_and_compact_dates() {
        assert_eq!(format_chart_float(0.625, ChartValueFormat::Percent), "62%");
        assert_eq!(
            format_chart_float(8100.0, ChartValueFormat::Duration),
            "2h 15m"
        );
        assert_eq!(format_chart_float(2.5, ChartValueFormat::Count), "2.5");
        assert_eq!(format_chart_float(3.0, ChartValueFormat::Count), "3");
        assert_eq!(format_chart_value(1, ChartValueFormat::Percent), "100%");
        assert_eq!(compact_date("2026-12-07"), "Dec 7");
        assert_eq!(compact_date("week 3"), "week 3");
    }

    #[test]
    fn horizontal_height_and_stacked_total() {
        assert_eq!(horizontal_height(1), HORIZONTAL_MIN_HEIGHT);
        assert!(horizontal_height(4) > HORIZONTAL_MIN_HEIGHT);
        let data = vec![
            ("LGTM".to_string(), 5),
            ("Changes".to_string(), 2),
            ("Errors".to_string(), -1),
        ];
        assert_eq!(positive_total(&data), 7);
        assert_eq!(
            format_chart_value(7200, ChartValueFormat::SecondsAsHours),
            "2h"
        );
        assert_eq!(
            format_chart_value(9000, ChartValueFormat::SecondsAsHours),
            "2.5h"
        );
        assert_eq!(format_chart_value(3, ChartValueFormat::Count), "3");
    }
}
