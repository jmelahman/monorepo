use super::BoardProgressStill;
use crate::ui::StudioWindow;
use gtk4::glib;
use gtk4::prelude::*;
use std::cell::{Cell, RefCell};
use std::collections::{HashMap, HashSet};
use std::rc::Rc;

/// Checkboxes on the overview, stage and filmstrip all share one selection.
/// Keyed by widget pointer (with weak refs) for O(1) upsert when persistent
/// cards are rebound across version switches; dead entries are pruned on sync.
#[derive(Default)]
pub(crate) struct Selection {
    pub(crate) active: Cell<bool>,
    pub(crate) selected: RefCell<HashSet<BoardProgressStill>>,
    syncing: Cell<bool>,
    checks: RefCell<HashMap<usize, (glib::WeakRef<gtk4::CheckButton>, BoardProgressStill)>>,
    /// Preview cards that outline while their still is selected. Cards are
    /// the pointer click target in select mode; the checkbox stays the
    /// focusable indicator.
    cards: RefCell<HashMap<usize, (glib::WeakRef<gtk4::Widget>, BoardProgressStill)>>,
}

fn upsert_weak<W: IsA<gtk4::Widget>>(
    map: &mut HashMap<usize, (glib::WeakRef<W>, BoardProgressStill)>,
    widget: &W,
    item: BoardProgressStill,
) {
    let key = widget.as_ptr() as usize;
    map.insert(key, (widget.downgrade(), item));
}

impl Selection {
    /// Toggles one still's membership, returning whether it is now
    /// selected. Callers keep this behind `active`.
    pub(crate) fn toggle(&self, item: &BoardProgressStill) -> bool {
        let mut selected = self.selected.borrow_mut();
        if selected.remove(item) {
            false
        } else {
            selected.insert(item.clone());
            true
        }
    }

    pub(crate) fn register_check(&self, check: &gtk4::CheckButton, item: &BoardProgressStill) {
        let mut checks = self.checks.borrow_mut();
        upsert_weak(&mut checks, check, item.clone());
    }

    pub(crate) fn register_card(&self, card: &gtk4::Widget, item: &BoardProgressStill) {
        let mut cards = self.cards.borrow_mut();
        upsert_weak(&mut cards, card, item.clone());
    }

    /// The still whose checkbox fills `slot`, so a click on the card around
    /// it toggles the same still the checkbox shows.
    pub(crate) fn item_in_slot(&self, slot: &gtk4::Box) -> Option<BoardProgressStill> {
        let child = slot.first_child()?;
        let key = child.as_ptr() as usize;
        self.checks.borrow().get(&key).and_then(|(weak, item)| {
            weak.upgrade()
                .filter(|check| check.upcast_ref::<gtk4::Widget>() == &child)
                .map(|_| item.clone())
        })
    }

    pub(crate) fn sync(&self) {
        self.syncing.set(true);
        let selected = self.selected.borrow();
        let active = self.active.get();
        self.checks.borrow_mut().retain(|_, (weak, item)| {
            let Some(check) = weak.upgrade() else {
                return false;
            };
            check.set_visible(active);
            check.set_active(selected.contains(item));
            true
        });
        self.cards.borrow_mut().retain(|_, (weak, item)| {
            let Some(card) = weak.upgrade() else {
                return false;
            };
            if selected.contains(item) {
                card.add_css_class("progress-card-selected");
            } else {
                card.remove_css_class("progress-card-selected");
            }
            true
        });
        self.syncing.set(false);
    }
}

impl StudioWindow {
    pub(crate) fn progress_checkbox(
        self: &Rc<Self>,
        card: Option<&gtk4::Widget>,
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
        selection.register_check(&check, item);
        if let Some(card) = card {
            selection.register_card(card, item);
        }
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
        card: Option<&gtk4::Widget>,
        item: &BoardProgressStill,
        version: &str,
    ) {
        if let Some(child) = slot.first_child() {
            let key = child.as_ptr() as usize;
            let selection = &self.progress.selection;
            if selection
                .checks
                .borrow()
                .get(&key)
                .is_some_and(|(weak, k)| {
                    k == item
                        && weak
                            .upgrade()
                            .is_some_and(|check| check.upcast::<gtk4::Widget>() == child)
                })
            {
                return;
            }
            slot.remove(&child);
        }
        slot.append(&self.progress_checkbox(card, item, version));
    }

    /// Clicking a still preview card in select mode toggles that still —
    /// the checkbox on the card stays the visible, keyboard-accessible
    /// indicator, and its own clicks never reach the card handler.
    pub(crate) fn toggle_progress_still(self: &Rc<Self>, item: &BoardProgressStill) {
        let selection = &self.progress.selection;
        if !selection.active.get() {
            return;
        }
        selection.toggle(item);
        self.sync_progress_selection();
    }

    pub(crate) fn sync_progress_selection(&self) {
        let p = &self.progress;
        p.selection.sync();
        let count = p.selection.selected.borrow().len();
        let active = p.selection.active.get();
        // The detail view has no scale slider or Select button; while a
        // selection is active it still shows Cancel and Delete.
        let grid = self.state.borrow().progress_selected_camera.is_none();
        p.zoom_controls.set_visible(grid);
        p.zoom_row.set_visible(grid || active);
        p.delete_btn.set_label(&format!("Delete {count}"));
        p.delete_btn.set_sensitive(count > 0);
        // While selecting, the toolbar shows only Cancel and Delete N;
        // Cancel brings Select back.
        p.select_btn.set_visible(grid && !active);
        p.delete_btn.set_visible(active);
        p.cancel_select_btn.set_visible(active);
    }
}

/// Deleting an attachment shifts higher indices within the same ticket.
/// Ordering by index across all targets is sufficient even when cameras
/// mix multiple tickets.
pub(crate) fn progress_delete_order(
    selected: &HashSet<BoardProgressStill>,
) -> Vec<BoardProgressStill> {
    let mut ordered = selected.iter().cloned().collect::<Vec<_>>();
    ordered.sort_unstable_by_key(|item| std::cmp::Reverse(item.still.index));
    ordered
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::api::ProgressStill;

    fn still(index: usize) -> BoardProgressStill {
        BoardProgressStill {
            board_id: 1,
            still: ProgressStill {
                slug: "ticket".into(),
                title: format!("Still {index}"),
                index,
                caption: "cam".into(),
                group: String::new(),
                added: String::new(),
                width: None,
                height: None,
                hash: format!("h{index}"),
                media: String::new(),
            },
        }
    }

    #[test]
    fn rebinding_persistent_card_and_check_replaces_in_place() {
        if std::env::var_os("DISPLAY").is_none() && std::env::var_os("WAYLAND_DISPLAY").is_none() {
            let require_display = std::env::var_os("KANBAN_REQUIRE_DISPLAY")
                .is_some_and(|v| !v.is_empty() && v != "0");
            assert!(
                !require_display,
                "GTK selection test requires a display (KANBAN_REQUIRE_DISPLAY is set)"
            );
            eprintln!("GTK selection test requires a display (run ./native/linux/scripts/test.sh)");
            return;
        }
        gtk4::test_synced(|| {
            let selection = Selection::default();
            let card: gtk4::Widget = gtk4::Box::new(gtk4::Orientation::Vertical, 0).upcast();
            let check = gtk4::CheckButton::new();
            for i in 0..20 {
                let item = still(i);
                selection.register_card(&card, &item);
                selection.register_check(&check, &item);
            }
            assert_eq!(selection.cards.borrow().len(), 1);
            assert_eq!(
                selection
                    .cards
                    .borrow()
                    .get(&(card.as_ptr() as usize))
                    .map(|(_, s)| s.still.index),
                Some(19)
            );
            assert_eq!(selection.checks.borrow().len(), 1);
            assert_eq!(
                selection
                    .checks
                    .borrow()
                    .get(&(check.as_ptr() as usize))
                    .map(|(_, s)| s.still.index),
                Some(19)
            );

            // Dead weak refs are pruned on sync.
            let temp: gtk4::Widget = gtk4::Box::new(gtk4::Orientation::Vertical, 0).upcast();
            selection.register_card(&temp, &still(99));
            drop(temp);
            assert_eq!(selection.cards.borrow().len(), 2);
            selection.sync();
            assert_eq!(selection.cards.borrow().len(), 1);
        });
    }
}
