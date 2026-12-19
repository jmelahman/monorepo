use crate::api::format_human_duration;
use crate::theme::Accent;
use crate::ui::progress::format_short_date;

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
pub(super) struct ChartState {
    pub(super) title: String,
    pub(super) data: Vec<(String, i64)>,
    pub(super) accent_rgb: (f64, f64, f64),
    pub(super) mode: ChartMode,
    pub(super) scale_max: Option<i64>,
    pub(super) value_labels: Vec<String>,
    pub(super) value_format: ChartValueFormat,
    pub(super) series: Vec<LineSeries>,
    pub(super) scale_max_f: Option<f64>,
    pub(super) height: Option<i32>,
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

/// Total of the positive entries in `data`.
pub fn positive_total(data: &[(String, i64)]) -> i64 {
    data.iter().map(|(_, value)| (*value).max(0)).sum()
}
