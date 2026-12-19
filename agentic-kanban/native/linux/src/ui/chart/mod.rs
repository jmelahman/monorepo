//! Dependency-free bar, line and sparkline charts painted with GTK4 snapshot
//! render nodes.

mod data;
mod drawing;
mod interaction;
mod layout;

pub use data::{
    compact_date, format_chart_float, format_chart_value, line_segments, max_value, positive_total,
    series_max, tallest_index, ChartMode, ChartValueFormat, LineSeries,
};
pub use drawing::WARNING_RGB;
pub use interaction::BarChart;
pub use layout::{
    bar_height, horizontal_height, label_stride, thin_label_indices, CHART_HEIGHT, SPARK_HEIGHT,
};

#[cfg(test)]
mod tests {
    use super::layout::HORIZONTAL_MIN_HEIGHT;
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
