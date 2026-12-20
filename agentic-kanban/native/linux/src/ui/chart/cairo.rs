//! Cairo-painted figures for the Insights page: a donut, stacked day
//! columns, independent median bars, a 100% proportion bar and quota bullet
//! bars. Each is drawn into `Snapshot::append_cairo`; geometry lives in pure
//! helpers so it can be tested without a display.

use gtk4::cairo;
use gtk4::gdk;
use gtk4::glib;
use gtk4::graphene;
use gtk4::pango;
use gtk4::prelude::*;
use gtk4::subclass::prelude::*;
use gtk4::Snapshot;
use std::cell::RefCell;
use std::f64::consts::{FRAC_PI_2, TAU};

pub type Rgb = (f64, f64, f64);

const GRID_RGB: Rgb = (0.122, 0.122, 0.137);
const TRACK_RGB: Rgb = (0.086, 0.086, 0.098);
const DIM_TEXT_RGB: Rgb = (0.541, 0.541, 0.576);
const VALUE_TEXT_RGB: Rgb = (1.0, 1.0, 1.0);
const TICK_RGB: Rgb = (0.92, 0.92, 0.95);
const AHEAD_RGB: Rgb = (0.973, 0.443, 0.443);
const FONT: &str = "IBM Plex Mono";

/// Parses `#rrggbb` into 0..1 channels; anything else is mid grey.
pub fn hex_rgb(hex: &str) -> Rgb {
    let channel = |i: usize| {
        hex.get(i..i + 2)
            .and_then(|c| u8::from_str_radix(c, 16).ok())
            .map_or(0.5, |v| f64::from(v) / 255.0)
    };
    if hex.len() == 7 && hex.starts_with('#') {
        (channel(1), channel(3), channel(5))
    } else {
        (0.5, 0.5, 0.5)
    }
}

/// One colored share of a donut or proportion bar.
#[derive(Clone, Debug, PartialEq)]
pub struct Segment {
    pub value: f64,
    pub color: Rgb,
}

/// One stacked column: bottom-up segments and the label under it.
#[derive(Clone, Debug, PartialEq)]
pub struct Column {
    pub label: String,
    pub total: i64,
    /// Drawn faded: the window covers only part of this bucket.
    pub partial: bool,
    pub segments: Vec<Segment>,
}

/// A labelled bar measured from zero, with its value text at the end.
#[derive(Clone, Debug, PartialEq)]
pub struct BarRow {
    pub label: String,
    pub value: f64,
    pub text: String,
}

/// A 0–100% bullet: filled to `used`, ticked at `tick`.
#[derive(Clone, Debug, PartialEq)]
pub struct Bullet {
    pub label: String,
    pub used: f64,
    pub tick: Option<f64>,
    pub text: String,
    pub ahead: bool,
}

#[derive(Clone, Debug, PartialEq, Default)]
pub enum Figure {
    #[default]
    Empty,
    Donut {
        center: String,
        caption: String,
        segments: Vec<Segment>,
    },
    Columns {
        columns: Vec<Column>,
    },
    Bars {
        rows: Vec<BarRow>,
        color: Rgb,
    },
    Proportion {
        segments: Vec<Segment>,
    },
    Bullets {
        rows: Vec<Bullet>,
        color: Rgb,
    },
}

const DONUT_HEIGHT: i32 = 188;
const COLUMNS_HEIGHT: i32 = 190;
const PROPORTION_HEIGHT: i32 = 34;
const BAR_ROW_HEIGHT: i32 = 34;
const BULLET_ROW_HEIGHT: i32 = 46;

impl Figure {
    fn height(&self) -> i32 {
        match self {
            Figure::Empty => 0,
            Figure::Donut { .. } => DONUT_HEIGHT,
            Figure::Columns { .. } => COLUMNS_HEIGHT,
            Figure::Bars { rows, .. } => BAR_ROW_HEIGHT * rows.len() as i32 + 4,
            Figure::Proportion { .. } => PROPORTION_HEIGHT,
            Figure::Bullets { rows, .. } => BULLET_ROW_HEIGHT * rows.len() as i32 + 4,
        }
    }
}

/// Clockwise arcs from noon, in radians, one per positive segment share.
pub fn donut_arcs(values: &[f64]) -> Vec<(f64, f64)> {
    let total: f64 = values.iter().filter(|v| **v > 0.0).sum();
    let mut start = -FRAC_PI_2;
    values
        .iter()
        .map(|v| {
            let sweep = if total > 0.0 && *v > 0.0 {
                TAU * v / total
            } else {
                0.0
            };
            let arc = (start, start + sweep);
            start += sweep;
            arc
        })
        .collect()
}

/// Widths of a 100% bar's segments across `width` pixels.
pub fn proportion_widths(values: &[f64], width: f64) -> Vec<f64> {
    let total: f64 = values.iter().filter(|v| **v > 0.0).sum();
    values
        .iter()
        .map(|v| {
            if total > 0.0 && *v > 0.0 {
                width * v / total
            } else {
                0.0
            }
        })
        .collect()
}

/// Length of `value` on a bar scaled so `max` fills `width` (zero-based).
pub fn scaled(value: f64, max: f64, width: f64) -> f64 {
    if max > 0.0 && value.is_finite() && value > 0.0 {
        (width * value / max).min(width)
    } else {
        0.0
    }
}

mod imp {
    use super::*;

    #[derive(Default)]
    pub struct CairoChartInner {
        pub(super) figure: RefCell<Figure>,
    }

    #[glib::object_subclass]
    impl ObjectSubclass for CairoChartInner {
        const NAME: &'static str = "KanbanCairoChart";
        type Type = CairoChart;
        type ParentType = gtk4::Widget;
    }

    impl ObjectImpl for CairoChartInner {
        fn constructed(&self) {
            self.parent_constructed();
            let obj = self.obj();
            obj.set_hexpand(true);
            obj.set_focusable(true);
            obj.add_css_class("insights-chart");
        }
    }

    impl WidgetImpl for CairoChartInner {
        fn measure(&self, orientation: gtk4::Orientation, _for_size: i32) -> (i32, i32, i32, i32) {
            let height = self.figure.borrow().height();
            match orientation {
                gtk4::Orientation::Vertical => (height, height, -1, -1),
                _ => (0, 320, -1, -1),
            }
        }

        fn snapshot(&self, snapshot: &Snapshot) {
            let obj = self.obj();
            let (w, h) = (f64::from(obj.width()), f64::from(obj.height()));
            if w <= 0.0 || h <= 0.0 {
                return;
            }
            let labels = {
                let cr = snapshot.append_cairo(&graphene::Rect::new(0.0, 0.0, w as f32, h as f32));
                let mut canvas = Canvas {
                    cr,
                    widget: &obj,
                    labels: Vec::new(),
                };
                paint(&mut canvas, w, h, &self.figure.borrow());
                canvas.labels
            };
            for (x, y, layout, (r, g, b)) in labels {
                snapshot.save();
                snapshot.translate(&graphene::Point::new(x as f32, y as f32));
                snapshot.append_layout(&layout, &gdk::RGBA::new(r as f32, g as f32, b as f32, 1.0));
                snapshot.restore();
            }
        }
    }
}

glib::wrapper! {
    /// A Cairo-drawn Insights figure; see [`Figure`].
    pub struct CairoChart(ObjectSubclass<imp::CairoChartInner>)
        @extends gtk4::Widget,
        @implements gtk4::Accessible, gtk4::Buildable, gtk4::ConstraintTarget;
}

impl CairoChart {
    /// A chart showing `figure`, described to assistive technology and in
    /// its tooltip by `summary`.
    pub fn new(figure: Figure, summary: &str) -> Self {
        let chart: Self = glib::Object::builder().build();
        chart.imp().figure.replace(figure);
        chart.set_tooltip_text(Some(summary));
        chart.update_property(&[gtk4::accessible::Property::Label(summary)]);
        chart
    }
}

fn set_rgb(cr: &cairo::Context, (r, g, b): Rgb, alpha: f64) {
    cr.set_source_rgba(r, g, b, alpha);
}

fn fill_rect(cr: &cairo::Context, x: f64, y: f64, w: f64, h: f64, rgb: Rgb, alpha: f64) {
    if w <= 0.0 || h <= 0.0 {
        return;
    }
    set_rgb(cr, rgb, alpha);
    cr.rectangle(x, y, w, h);
    let _ = cr.fill();
}

enum Align {
    Left,
    Center,
    Right,
}

/// Cairo for geometry, Pango (through snapshot layout nodes) for text:
/// labels are measured now and appended after the Cairo node is finished.
struct Canvas<'a> {
    cr: cairo::Context,
    widget: &'a CairoChart,
    labels: Vec<(f64, f64, pango::Layout, Rgb)>,
}

impl Canvas<'_> {
    fn layout(&self, s: &str, size: f64) -> pango::Layout {
        let layout = self.widget.create_pango_layout(Some(s));
        let mut description = pango::FontDescription::new();
        description.set_family(FONT);
        description.set_absolute_size(size * f64::from(pango::SCALE));
        layout.set_font_description(Some(&description));
        layout
    }

    fn text_width(&self, s: &str, size: f64) -> f64 {
        f64::from(self.layout(s, size).pixel_size().0.max(0))
    }

    /// Queues `s` with its baseline at `y`.
    fn text(&mut self, (x, y): (f64, f64), s: &str, size: f64, rgb: Rgb, align: Align) {
        let layout = self.layout(s, size);
        let width = f64::from(layout.pixel_size().0.max(0));
        let baseline = f64::from(layout.baseline()) / f64::from(pango::SCALE);
        let x = match align {
            Align::Left => x,
            Align::Center => x - width / 2.0,
            Align::Right => x - width,
        };
        self.labels.push((x, y - baseline, layout, rgb));
    }
}

fn paint(cv: &mut Canvas, w: f64, h: f64, figure: &Figure) {
    match figure {
        Figure::Empty => {}
        Figure::Donut {
            center,
            caption,
            segments,
        } => paint_donut(cv, w, h, center, caption, segments),
        Figure::Columns { columns } => paint_columns(cv, w, h, columns),
        Figure::Bars { rows, color } => paint_bars(cv, w, rows, *color),
        Figure::Proportion { segments } => paint_proportion(cv, w, h, segments),
        Figure::Bullets { rows, color } => paint_bullets(cv, w, rows, *color),
    }
}

fn paint_donut(cv: &mut Canvas, w: f64, h: f64, center: &str, caption: &str, segs: &[Segment]) {
    let (cx, cy) = (w / 2.0, h / 2.0);
    let radius = (h / 2.0 - 6.0).max(10.0);
    let ring = (radius * 0.32).max(8.0);
    let mid = radius - ring / 2.0;
    cv.cr.set_line_width(ring);
    set_rgb(&cv.cr, TRACK_RGB, 1.0);
    cv.cr.arc(cx, cy, mid, 0.0, TAU);
    let _ = cv.cr.stroke();
    let values: Vec<f64> = segs.iter().map(|s| s.value).collect();
    let arcs = donut_arcs(&values);
    let several = values.iter().filter(|v| **v > 0.0).count() > 1;
    for (seg, (start, end)) in segs.iter().zip(arcs) {
        if end <= start {
            continue;
        }
        // A hairline gap separates neighbouring slices.
        let gap = if several { 0.012 } else { 0.0 };
        set_rgb(&cv.cr, seg.color, 1.0);
        cv.cr
            .arc(cx, cy, mid, start + gap, (end - gap).max(start + gap));
        let _ = cv.cr.stroke();
    }
    cv.text((cx, cy + 6.0), center, 22.0, VALUE_TEXT_RGB, Align::Center);
    cv.text((cx, cy + 22.0), caption, 10.0, DIM_TEXT_RGB, Align::Center);
}

fn paint_columns(cv: &mut Canvas, w: f64, h: f64, columns: &[Column]) {
    if columns.is_empty() {
        return;
    }
    let (left, right, top, bottom) = (28.0, 6.0, 16.0, 20.0);
    let plot_w = (w - left - right).max(1.0);
    let plot_h = (h - top - bottom).max(1.0);
    let max = columns.iter().map(|c| c.total).max().unwrap_or(0).max(1) as f64;
    let base = top + plot_h;
    cv.cr.set_line_width(1.0);
    set_rgb(&cv.cr, GRID_RGB, 1.0);
    cv.cr.move_to(left, base + 0.5);
    cv.cr.line_to(left + plot_w, base + 0.5);
    let _ = cv.cr.stroke();
    cv.text(
        (left - 6.0, top + 4.0),
        &format!("{max}"),
        10.0,
        DIM_TEXT_RGB,
        Align::Right,
    );
    cv.text((left - 6.0, base), "0", 10.0, DIM_TEXT_RGB, Align::Right);
    let slot = plot_w / columns.len() as f64;
    let bar_w = (slot * 0.68).clamp(2.0, 40.0);
    let label_every = ((44.0 / slot).ceil() as usize).max(1);
    for (i, col) in columns.iter().enumerate() {
        let x = left + slot * i as f64 + (slot - bar_w) / 2.0;
        let alpha = if col.partial { 0.45 } else { 1.0 };
        let mut y = base;
        for seg in &col.segments {
            let seg_h = scaled(seg.value, max, plot_h);
            fill_rect(&cv.cr, x, y - seg_h, bar_w, seg_h, seg.color, alpha);
            y -= seg_h;
        }
        if col.total > 0 {
            cv.text(
                (x + bar_w / 2.0, y - 4.0),
                &col.total.to_string(),
                10.0,
                VALUE_TEXT_RGB,
                Align::Center,
            );
        }
        if i % label_every == 0 || i + 1 == columns.len() {
            cv.text(
                (x + bar_w / 2.0, h - 4.0),
                &col.label,
                10.0,
                DIM_TEXT_RGB,
                Align::Center,
            );
        }
    }
}

fn paint_bars(cv: &mut Canvas, w: f64, rows: &[BarRow], color: Rgb) {
    let label_w = rows
        .iter()
        .map(|r| cv.text_width(&r.label, 11.0))
        .fold(0.0, f64::max)
        + 12.0;
    let value_w = rows
        .iter()
        .map(|r| cv.text_width(&r.text, 11.0))
        .fold(0.0, f64::max)
        + 10.0;
    let plot_w = (w - label_w - value_w).max(1.0);
    let max = rows.iter().map(|r| r.value).fold(0.0, f64::max);
    for (i, row) in rows.iter().enumerate() {
        let y = f64::from(BAR_ROW_HEIGHT) * i as f64 + 6.0;
        let bar_h = 16.0;
        cv.text((0.0, y + 12.0), &row.label, 11.0, DIM_TEXT_RGB, Align::Left);
        fill_rect(&cv.cr, label_w, y, plot_w, bar_h, TRACK_RGB, 1.0);
        let len = scaled(row.value, max, plot_w);
        fill_rect(&cv.cr, label_w, y, len, bar_h, color, 1.0);
        cv.text(
            (label_w + len + 6.0, y + 12.0),
            &row.text,
            11.0,
            VALUE_TEXT_RGB,
            Align::Left,
        );
    }
}

fn paint_proportion(cv: &mut Canvas, w: f64, h: f64, segs: &[Segment]) {
    let values: Vec<f64> = segs.iter().map(|s| s.value).collect();
    let bar_h = h - 10.0;
    fill_rect(&cv.cr, 0.0, 5.0, w, bar_h, TRACK_RGB, 1.0);
    let mut x = 0.0;
    for (seg, width) in segs.iter().zip(proportion_widths(&values, w)) {
        fill_rect(
            &cv.cr,
            x,
            5.0,
            (width - 1.0).max(0.0),
            bar_h,
            seg.color,
            1.0,
        );
        x += width;
    }
}

fn paint_bullets(cv: &mut Canvas, w: f64, rows: &[Bullet], color: Rgb) {
    for (i, row) in rows.iter().enumerate() {
        let y = f64::from(BULLET_ROW_HEIGHT) * i as f64;
        cv.text(
            (0.0, y + 13.0),
            &row.label,
            11.0,
            VALUE_TEXT_RGB,
            Align::Left,
        );
        let status = if row.ahead { AHEAD_RGB } else { DIM_TEXT_RGB };
        cv.text((w, y + 13.0), &row.text, 10.0, status, Align::Right);
        let bar_y = y + 20.0;
        let bar_h = 12.0;
        fill_rect(&cv.cr, 0.0, bar_y, w, bar_h, TRACK_RGB, 1.0);
        let fill = if row.ahead { AHEAD_RGB } else { color };
        fill_rect(
            &cv.cr,
            0.0,
            bar_y,
            scaled(row.used, 100.0, w),
            bar_h,
            fill,
            1.0,
        );
        if let Some(tick) = row.tick {
            let x = scaled(tick, 100.0, w).clamp(1.0, w - 1.0);
            fill_rect(
                &cv.cr,
                x - 1.0,
                bar_y - 4.0,
                2.0,
                bar_h + 8.0,
                TICK_RGB,
                1.0,
            );
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn hex_colors_parse() {
        assert_eq!(hex_rgb("#ff0000"), (1.0, 0.0, 0.0));
        assert_eq!(hex_rgb("bad"), (0.5, 0.5, 0.5));
    }

    #[test]
    fn donut_starts_at_noon_and_runs_clockwise() {
        let arcs = donut_arcs(&[1.0, 0.0, 3.0]);
        assert!((arcs[0].0 + FRAC_PI_2).abs() < 1e-9);
        assert!((arcs[0].1 - arcs[0].0 - TAU / 4.0).abs() < 1e-9);
        assert_eq!(arcs[1].0, arcs[1].1);
        assert!((arcs[2].1 - (TAU - FRAC_PI_2)).abs() < 1e-9);
        assert!(donut_arcs(&[0.0]).iter().all(|(a, b)| a == b));
    }

    #[test]
    fn proportions_fill_the_width_and_bars_start_at_zero() {
        let widths = proportion_widths(&[80.0, 25.0, 22.0], 127.0);
        assert!((widths.iter().sum::<f64>() - 127.0).abs() < 1e-9);
        assert_eq!(proportion_widths(&[0.0, 0.0], 100.0), vec![0.0, 0.0]);
        assert_eq!(scaled(50.0, 100.0, 200.0), 100.0);
        assert_eq!(scaled(150.0, 100.0, 200.0), 200.0);
        assert_eq!(scaled(5.0, 0.0, 200.0), 0.0);
    }
}
