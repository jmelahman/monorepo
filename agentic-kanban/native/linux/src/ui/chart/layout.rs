/// Default height of a vertical insights chart.
pub const CHART_HEIGHT: i32 = 190;
/// Default height of a bare sparkline.
pub const SPARK_HEIGHT: i32 = 30;

pub(super) const LEFT_GUTTER: f64 = 40.0;
pub(super) const RIGHT_PADDING: f64 = 8.0;
pub(super) const TOP_PADDING: f64 = 28.0;
pub(super) const BOTTOM_PADDING: f64 = 12.0;
pub(super) const DATE_LABEL_SLOT_WIDTH: f64 = 48.0;
pub(super) const DATE_LABEL_GAP: f64 = 8.0;

pub(super) const HORIZONTAL_TOP_PADDING: f64 = 26.0;
pub(super) const HORIZONTAL_BOTTOM_PADDING: f64 = 0.0;
const HORIZONTAL_ROW_HEIGHT: f64 = 24.0;
pub(super) const HORIZONTAL_MIN_HEIGHT: i32 = 54;
pub(super) const HORIZONTAL_VALUE_WIDTH: f64 = 64.0;

pub(super) const STACKED_HEIGHT: i32 = 76;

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
