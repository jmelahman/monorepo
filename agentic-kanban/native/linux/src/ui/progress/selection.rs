use super::BoardProgressStill;
use crate::ui::StudioWindow;
use gtk4::glib;
use gtk4::prelude::*;
use std::cell::{Cell, RefCell};
use std::collections::HashSet;
use std::rc::Rc;

/// Checkboxes on the overview, stage and filmstrip all share one selection.
/// Keep weak widget references so replacing a camera's previews doesn't keep
/// the widgets (or callbacks) alive.
#[derive(Default)]
pub(crate) struct Selection {
    pub(crate) active: Cell<bool>,
    pub(crate) selected: RefCell<HashSet<BoardProgressStill>>,
    syncing: Cell<bool>,
    checks: RefCell<Vec<(glib::WeakRef<gtk4::CheckButton>, BoardProgressStill)>>,
}

impl Selection {
    pub(crate) fn sync(&self) {
        self.syncing.set(true);
        let selected = self.selected.borrow();
        self.checks.borrow_mut().retain(|(weak, item)| {
            let Some(check) = weak.upgrade() else {
                return false;
            };
            check.set_visible(self.active.get());
            check.set_active(selected.contains(item));
            true
        });
        self.syncing.set(false);
    }
}

impl StudioWindow {
    pub(crate) fn progress_checkbox(
        self: &Rc<Self>,
        item: &BoardProgressStill,
        version: &str,
    ) -> gtk4::CheckButton {
        let selection = &self.progress.selection;
        let check = gtk4::CheckButton::builder()
            .halign(gtk4::Align::End)
            .valign(gtk4::Align::Start)
            .margin_top(4)
            .margin_end(4)
            .css_classes(["progress-select-check"])
            .visible(selection.active.get())
            .active(selection.selected.borrow().contains(item))
            .build();
        check.update_property(&[gtk4::accessible::Property::Label(&format!(
            "Select {} ({version})",
            item.still.caption
        ))]);
        selection
            .checks
            .borrow_mut()
            .push((check.downgrade(), item.clone()));
        let (weak, item) = (Rc::downgrade(self), item.clone());
        check.connect_toggled(move |check| {
            let Some(studio) = weak.upgrade() else { return };
            let selection = &studio.progress.selection;
            if selection.syncing.get() {
                return;
            }
            if check.is_active() {
                selection.selected.borrow_mut().insert(item.clone());
            } else {
                selection.selected.borrow_mut().remove(&item);
            }
            studio.sync_progress_selection();
        });
        check
    }

    pub(super) fn bind_progress_checkbox(
        self: &Rc<Self>,
        slot: &gtk4::Box,
        item: &BoardProgressStill,
        version: &str,
    ) {
        if let Some(child) = slot.first_child() {
            let selection = &self.progress.selection;
            if selection.checks.borrow().iter().any(|(weak, key)| {
                key == item
                    && weak
                        .upgrade()
                        .is_some_and(|check| check.upcast::<gtk4::Widget>() == child)
            }) {
                return;
            }
            slot.remove(&child);
        }
        slot.append(&self.progress_checkbox(item, version));
    }

    pub(crate) fn sync_progress_selection(&self) {
        let p = &self.progress;
        p.selection.sync();
        let count = p.selection.selected.borrow().len();
        p.delete_btn.set_label(&format!("Delete {count}"));
        p.delete_btn.set_sensitive(count > 0);
        p.delete_btn.set_visible(p.selection.active.get());
        p.cancel_select_btn.set_visible(p.selection.active.get());
    }
}

/// Deleting an attachment shifts higher indices within the same ticket.
/// Ordering by index across all targets is sufficient even when cameras
/// mix multiple tickets. See REGRESSIONS.md: "Bulk progress deletion must work from the highest index down".
pub(crate) fn progress_delete_order(
    selected: &HashSet<BoardProgressStill>,
) -> Vec<BoardProgressStill> {
    let mut ordered = selected.iter().cloned().collect::<Vec<_>>();
    ordered.sort_unstable_by_key(|item| std::cmp::Reverse(item.still.index));
    ordered
}
