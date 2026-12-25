//! A row that wraps onto more lines, like CSS `flex-wrap`, for board cards.
//! A child with `halign` End sits at the right edge of its line.
//!
//! Its minimum width is that of its widest child's minimum, so long content
//! never widens a board column (the columns all share one width). A `FlowBox`
//! also wraps, but lines its children up in a grid.

use gtk4::glib;
use gtk4::prelude::*;
use gtk4::subclass::prelude::*;

pub fn wrap_row(column_spacing: i32, row_spacing: i32) -> gtk4::Box {
    let layout: WrapLayout = glib::Object::new();
    layout.imp().spacing.set((column_spacing, row_spacing));
    let row = gtk4::Box::new(gtk4::Orientation::Horizontal, 0);
    row.set_layout_manager(Some(layout));
    row
}

/// Splits children of the given natural widths into lines no wider than
/// `width`, returning each line's child count. A child wider than that gets a
/// line of its own.
fn line_lengths(widths: &[i32], width: i32, spacing: i32) -> Vec<usize> {
    let mut lines = Vec::new();
    let (mut used, mut count) = (0, 0);
    for &w in widths {
        if count > 0 && used + spacing + w > width {
            lines.push(count);
            (used, count) = (0, 0);
        }
        used += if count > 0 { spacing } else { 0 } + w;
        count += 1;
    }
    if count > 0 {
        lines.push(count);
    }
    lines
}

fn children(widget: &gtk4::Widget) -> Vec<gtk4::Widget> {
    std::iter::successors(widget.first_child(), |c| c.next_sibling())
        .filter(|c| c.should_layout())
        .collect()
}

/// Each line's children with their widths, and the line's height.
fn lines(widget: &gtk4::Widget, width: i32, spacing: i32) -> Vec<(Vec<(gtk4::Widget, i32)>, i32)> {
    let children = children(widget);
    let widths: Vec<i32> = children
        .iter()
        .map(|c| c.measure(gtk4::Orientation::Horizontal, -1).1)
        .collect();
    let mut rest = children.into_iter().zip(widths.iter().copied());
    line_lengths(&widths, width, spacing)
        .into_iter()
        .map(|len| {
            let line: Vec<_> = rest
                .by_ref()
                .take(len)
                .map(|(c, natural)| {
                    let min = c.measure(gtk4::Orientation::Horizontal, -1).0;
                    let w = natural.min(width).max(min);
                    (c, w)
                })
                .collect();
            let height = line
                .iter()
                .map(|(c, w)| c.measure(gtk4::Orientation::Vertical, *w).1)
                .max()
                .unwrap_or(0);
            (line, height)
        })
        .collect()
}

mod imp {
    use super::*;
    use std::cell::Cell;

    #[derive(Default)]
    pub struct WrapLayout {
        pub spacing: Cell<(i32, i32)>,
    }

    #[glib::object_subclass]
    impl ObjectSubclass for WrapLayout {
        const NAME: &'static str = "KanbanWrapLayout";
        type Type = super::WrapLayout;
        type ParentType = gtk4::LayoutManager;
    }

    impl ObjectImpl for WrapLayout {}

    impl LayoutManagerImpl for WrapLayout {
        fn request_mode(&self, _widget: &gtk4::Widget) -> gtk4::SizeRequestMode {
            gtk4::SizeRequestMode::HeightForWidth
        }

        fn measure(
            &self,
            widget: &gtk4::Widget,
            orientation: gtk4::Orientation,
            for_size: i32,
        ) -> (i32, i32, i32, i32) {
            let (column, row) = self.spacing.get();
            if orientation == gtk4::Orientation::Horizontal {
                let sizes: Vec<(i32, i32)> = children(widget)
                    .iter()
                    .map(|c| {
                        let (min, natural, _, _) = c.measure(orientation, -1);
                        (min, natural)
                    })
                    .collect();
                let min = sizes.iter().map(|s| s.0).max().unwrap_or(0);
                let gaps = column * sizes.len().saturating_sub(1) as i32;
                let natural = sizes.iter().map(|s| s.1).sum::<i32>() + gaps;
                return (min, natural.max(min), -1, -1);
            }
            let width = if for_size < 0 { i32::MAX / 2 } else { for_size };
            let lines = lines(widget, width, column);
            let gaps = row * lines.len().saturating_sub(1) as i32;
            let height = lines.iter().map(|l| l.1).sum::<i32>() + gaps;
            (height, height, -1, -1)
        }

        fn allocate(&self, widget: &gtk4::Widget, width: i32, _height: i32, _baseline: i32) {
            let (column, row) = self.spacing.get();
            let mut y = 0;
            for (line, height) in lines(widget, width, column) {
                let mut x = 0;
                for (child, w) in line {
                    if child.halign() == gtk4::Align::End {
                        x = x.max(width - w);
                    }
                    child.size_allocate(&gtk4::Allocation::new(x, y, w, height), -1);
                    x += w + column;
                }
                y += height + row;
            }
        }
    }
}

glib::wrapper! {
    pub struct WrapLayout(ObjectSubclass<imp::WrapLayout>)
        @extends gtk4::LayoutManager;
}

#[cfg(test)]
mod tests {
    use super::line_lengths;

    #[test]
    fn wraps_only_what_does_not_fit() {
        assert_eq!(line_lengths(&[60, 100], 170, 10), vec![2]);
        assert_eq!(line_lengths(&[60, 101], 170, 10), vec![1, 1]);
        assert_eq!(line_lengths(&[300, 40, 40], 190, 6), vec![1, 2]);
        assert_eq!(line_lengths(&[], 190, 6), Vec::<usize>::new());
    }
}
