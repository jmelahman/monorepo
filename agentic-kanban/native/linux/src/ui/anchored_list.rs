//! Keep the first surviving visible row in place when content above it changes.
use gtk4::glib;
use gtk4::prelude::*;
use gtk4::subclass::prelude::*;
use std::cell::RefCell;

struct Anchor {
    row: gtk4::Widget,
    y: f64,
    scroll_top: f64,
}

mod imp {
    use super::*;

    #[derive(Default)]
    pub struct AnchoredList {
        pub(super) anchor: RefCell<Option<Anchor>>,
    }

    #[glib::object_subclass]
    impl ObjectSubclass for AnchoredList {
        const NAME: &'static str = "KanbanAnchoredList";
        type Type = super::AnchoredList;
        type ParentType = gtk4::Widget;
    }

    impl ObjectImpl for AnchoredList {
        fn dispose(&self) {
            if let Some(child) = self.obj().first_child() {
                child.unparent();
            }
        }
    }

    impl WidgetImpl for AnchoredList {
        fn request_mode(&self) -> gtk4::SizeRequestMode {
            gtk4::SizeRequestMode::HeightForWidth
        }

        fn measure(&self, orientation: gtk4::Orientation, for_size: i32) -> (i32, i32, i32, i32) {
            self.obj()
                .first_child()
                .map(|child| child.measure(orientation, for_size))
                .unwrap_or((0, 0, -1, -1))
        }

        fn size_allocate(&self, width: i32, height: i32, baseline: i32) {
            let list = self.obj();
            if let Some(child) = list.first_child() {
                child.allocate(width, height, baseline, None);
            }
            // Compare real row allocations, not estimated heights or a saved
            // scrollbar value. A zero delta leaves GTK's ongoing scroll alone.
            if let Some(anchor) = self.anchor.borrow_mut().take() {
                if let (Some(bounds), Some(adjustment)) =
                    (anchor.row.compute_bounds(&*list), list.adjustment())
                {
                    let delta = f64::from(bounds.y()) - anchor.y;
                    if delta != 0.0 {
                        let live_top = adjustment.value();
                        let end = adjustment.upper() - adjustment.page_size();
                        // The viewport updates its range before allocating the
                        // rows. Don't apply the same shrink twice if it
                        // already clamped the previous position to the end.
                        let top = if live_top >= end && anchor.scroll_top > end {
                            anchor.scroll_top
                        } else {
                            live_top
                        };
                        adjustment.set_value(top + delta);
                    }
                }
            }
        }
    }
}

glib::wrapper! {
    pub struct AnchoredList(ObjectSubclass<imp::AnchoredList>)
        @extends gtk4::Widget,
        @implements gtk4::Accessible, gtk4::Buildable, gtk4::ConstraintTarget;
}

impl AnchoredList {
    pub(super) fn new(rows: &gtk4::Box) -> Self {
        let list: Self = glib::Object::new();
        rows.set_parent(&list);
        list
    }

    pub(super) fn adjustment(&self) -> Option<gtk4::Adjustment> {
        self.parent()?
            .downcast::<gtk4::Viewport>()
            .ok()?
            .vadjustment()
    }

    pub(super) fn preserve(&self, surviving: impl IntoIterator<Item = gtk4::Widget>) {
        let mut anchor = self.imp().anchor.borrow_mut();
        // Several updates can arrive before GTK lays out the first one.
        let mut surviving = surviving.into_iter();
        if let Some(current) = anchor.as_ref() {
            let rows: Vec<_> = surviving.collect();
            if rows.contains(&current.row) {
                return;
            }
            *anchor = None;
            self.capture(&mut anchor, rows);
            return;
        }
        self.capture(&mut anchor, &mut surviving);
    }

    fn capture(
        &self,
        anchor: &mut Option<Anchor>,
        surviving: impl IntoIterator<Item = gtk4::Widget>,
    ) {
        let Some(adjustment) = self.adjustment() else {
            return;
        };
        let top = adjustment.value();
        // At the start of a list, newly arriving rows should be visible.
        if top <= 0.0 {
            return;
        }
        *anchor = surviving.into_iter().find_map(|row| {
            let bounds = row.compute_bounds(self)?;
            let y = f64::from(bounds.y());
            (y + f64::from(bounds.height()) > top).then_some(Anchor {
                row,
                y,
                scroll_top: top,
            })
        });
        if anchor.is_some() {
            self.queue_allocate();
        }
    }
}

/// Reorder without unparenting retained widgets (which would drop focus).
pub(super) fn place_after(
    container: &gtk4::Box,
    row: &impl IsA<gtk4::Widget>,
    previous: Option<&gtk4::Widget>,
) {
    if row.parent().is_none() {
        container.insert_child_after(row, previous);
    } else if row.prev_sibling().as_ref() != previous {
        container.reorder_child_after(row, previous);
    }
}
