use gtk4::glib;
use gtk4::graphene;
use gtk4::pango;
use gtk4::prelude::*;
use gtk4::subclass::prelude::*;
use std::cell::RefCell;

mod imp {
    use super::*;

    #[derive(Default)]
    pub struct VerticalLabel {
        pub text: RefCell<String>,
    }

    #[glib::object_subclass]
    impl ObjectSubclass for VerticalLabel {
        const NAME: &'static str = "StudioVerticalLabel";
        type Type = super::VerticalLabel;
        type ParentType = gtk4::Widget;
    }

    impl ObjectImpl for VerticalLabel {}

    impl WidgetImpl for VerticalLabel {
        fn measure(&self, orientation: gtk4::Orientation, _for_size: i32) -> (i32, i32, i32, i32) {
            let layout = self.make_layout();
            let (w, h) = layout.pixel_size();
            match orientation {
                gtk4::Orientation::Horizontal => (h, h, -1, -1),
                gtk4::Orientation::Vertical => (w, w, -1, -1),
                _ => (0, 0, -1, -1),
            }
        }

        fn snapshot(&self, snapshot: &gtk4::Snapshot) {
            let obj = self.obj();
            let layout = self.make_layout();
            let (w, h) = layout.pixel_size();
            let alloc_w = obj.width() as f32;
            let alloc_h = obj.height() as f32;
            let color = obj.color();

            snapshot.save();
            // Rotate 90 deg clockwise (writing-mode: vertical-rl) centered in allocation.
            let x = (alloc_w + h as f32) * 0.5;
            let y = ((alloc_h - w as f32) * 0.5).max(0.0);
            snapshot.translate(&graphene::Point::new(x, y));
            snapshot.rotate(90.0);
            snapshot.append_layout(&layout, &color);
            snapshot.restore();
        }
    }

    impl VerticalLabel {
        fn make_layout(&self) -> pango::Layout {
            let obj = self.obj();
            let text = self.text.borrow();
            let layout = obj.create_pango_layout(Some(&text));
            let attrs = pango::AttrList::new();
            attrs.insert(pango::AttrInt::new_letter_spacing(1200));
            layout.set_attributes(Some(&attrs));
            layout
        }
    }
}

glib::wrapper! {
    /// Renders a label rotated 90 degrees clockwise (`writing-mode: vertical-rl`).
    pub struct VerticalLabel(ObjectSubclass<imp::VerticalLabel>)
        @extends gtk4::Widget,
        @implements gtk4::Accessible, gtk4::Buildable, gtk4::ConstraintTarget;
}

impl VerticalLabel {
    pub fn new(text: &str) -> Self {
        let obj: Self = glib::Object::new();
        obj.set_text(text);
        obj
    }

    pub fn set_text(&self, text: &str) {
        *self.imp().text.borrow_mut() = text.to_string();
        self.queue_resize();
        self.queue_draw();
    }
}
