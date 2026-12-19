use super::data::ChartState;
use super::drawing::draw_chart;
use super::layout::STACKED_HEIGHT;
use super::{
    horizontal_height, ChartMode, ChartValueFormat, LineSeries, CHART_HEIGHT, SPARK_HEIGHT,
};
use crate::theme::Accent;
use gtk4::glib;
use gtk4::prelude::*;
use gtk4::subclass::prelude::*;
use gtk4::Snapshot;
use std::cell::RefCell;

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

impl Default for BarChart {
    fn default() -> Self {
        Self::new()
    }
}
