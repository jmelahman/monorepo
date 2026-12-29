use crate::api::attachment_path;
use crate::ui::progress::group_stills_by_caption;
use crate::ui::progress::BoardProgressStill;
use crate::ui::progress::{
    clamp_thumb_zoom, classify_thumb_visibility, index_after_delete, progress_delete_order,
    zoom_key_step, LazyThumb, ThumbVisibility, ZoomKey, DEFAULT_THUMB_ZOOM, THUMB_ZOOM_STEPS,
};
use crate::ui::progress_compare::{self, CompareMode, ComparePair, DiffStyle};
use crate::ui::{StudioWindow, TopView};
use gtk4::prelude::*;
use gtk4::{gdk, gio, glib};
use std::collections::{HashMap, HashSet};
use std::rc::Rc;

/// Which two attachment paths a compare pair is for: (A, B).
type PairKey = (String, String);

/// Computed compare pairs, most recently used last, so stepping back and
/// forth between versions reuses them.
#[derive(Default)]
pub struct PairCache {
    entries: Vec<(PairKey, Rc<ComparePair>)>,
    in_flight: HashSet<PairKey>,
    failed: HashSet<PairKey>,
}

const PAIR_CACHE_SIZE: usize = 3;
const PAIR_FAILED_MAX_ENTRIES: usize = 64;

impl PairCache {
    fn get(&mut self, key: &PairKey) -> Option<Rc<ComparePair>> {
        let pos = self.entries.iter().position(|(k, _)| k == key)?;
        let entry = self.entries.remove(pos);
        let pair = entry.1.clone();
        self.entries.push(entry);
        Some(pair)
    }

    fn insert(&mut self, key: PairKey, pair: Rc<ComparePair>) {
        self.entries.retain(|(k, _)| k != &key);
        self.entries.push((key, pair));
        if self.entries.len() > PAIR_CACHE_SIZE {
            self.entries.remove(0);
        }
    }

    pub fn clear(&mut self) {
        self.entries.clear();
        self.in_flight.clear();
        self.failed.clear();
    }
}

/// The step a Left/Right key makes in the detail view: B (the shown version)
/// by default, A with Shift while comparing. `None` leaves the key alone.
pub(super) fn arrow_step(
    right: bool,
    shift: bool,
    comparing: bool,
) -> Option<(CompareTarget, isize)> {
    let delta = if right { 1 } else { -1 };
    match (shift, comparing) {
        (false, _) => Some((CompareTarget::B, delta)),
        (true, true) => Some((CompareTarget::A, delta)),
        (true, false) => None,
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(super) enum CompareTarget {
    A,
    B,
}

/// Whether (x, y) in `parent`'s coordinate space falls within `child`'s
/// bounds — used to leave a checkbox's own clicks to the checkbox, so a
/// select-mode card click never toggles the still twice.
fn within_child(
    parent: &impl IsA<gtk4::Widget>,
    child: &impl IsA<gtk4::Widget>,
    x: f64,
    y: f64,
) -> bool {
    child.compute_bounds(parent).is_some_and(|b| {
        let (bx, by) = (f64::from(b.x()), f64::from(b.y()));
        x >= bx && x < bx + f64::from(b.width()) && y >= by && y < by + f64::from(b.height())
    })
}

/// Drops stills whose attachment the server answered is missing. The server
/// already leaves out stills whose file is gone; this covers one removed after
/// the list was fetched.
pub(super) fn drop_missing_stills(
    stills: Vec<BoardProgressStill>,
    is_missing: impl Fn(&str) -> bool,
) -> Vec<BoardProgressStill> {
    stills
        .into_iter()
        .filter(|s| !is_missing(&attachment_path(s.board_id, &s.still.slug, s.still.index)))
        .collect()
}

#[cfg(test)]
#[path = "progress_tests.rs"]
mod tests;

impl StudioWindow {
    /// Returns all progress stills visible under the current project filter,
    /// leaving out any whose file the server reported missing.
    pub(super) fn visible_progress_stills(&self) -> Vec<BoardProgressStill> {
        let st = self.state.borrow();
        let projects = st.project_boards();
        let mut out = Vec::new();
        for b in projects {
            if let Some(fid) = st.selected_project_filter {
                if b.id != fid {
                    continue;
                }
            }
            if let Some(stills) = st.progress_by_board.get(&b.id) {
                for s in stills {
                    out.push(BoardProgressStill {
                        board_id: b.id,
                        still: s.clone(),
                    });
                }
            }
        }
        drop(st);
        let cache = self.image_cache.borrow();
        drop_missing_stills(out, |path| cache.is_missing(path))
    }

    /// Opens one camera large, at its latest version.
    pub(super) fn open_progress_camera(self: &Rc<Self>, key: Option<String>) {
        // Reopening the camera last left with the back button shows the
        // image it was on.
        let restored = match (&key, self.progress.last_camera.borrow().as_ref()) {
            (Some(k), Some((last, version, a))) if k == last => Some((*version, *a)),
            _ => None,
        };
        {
            let mut st = self.state.borrow_mut();
            st.progress_selected_camera = key;
            st.progress_selected_version = restored.map(|(v, _)| v);
        }
        self.progress.compare_a.set(restored.and_then(|(_, a)| a));
        self.render_progress_page();
    }

    /// Leaves the open camera for the all-cameras overview, remembering
    /// where it was. The sidebar only moves its selection, so it keeps its
    /// scroll position.
    pub(super) fn progress_back_to_all(self: &Rc<Self>) {
        let (camera, version) = {
            let st = self.state.borrow();
            (
                st.progress_selected_camera.clone(),
                st.progress_selected_version,
            )
        };
        let Some(camera) = camera else { return };
        *self.progress.last_camera.borrow_mut() = Some((
            camera.clone(),
            version.unwrap_or(usize::MAX),
            self.progress.compare_a.get(),
        ));
        self.open_progress_camera(None);
        // Land on the camera just left, so the grid shows where you were
        // and Enter opens it again.
        let idx = self
            .last_rendered_progress_pairs
            .borrow()
            .as_ref()
            .and_then(|pairs| pairs.iter().position(|p| p.key == camera));
        if let Some(idx) = idx {
            self.progress.pairs_box.focus_card(idx);
        }
    }

    /// Shows the computed pair for the current A and B in the overlay box,
    /// computing it on a worker thread the first time.
    pub(super) fn ensure_compare_pair(self: &Rc<Self>) {
        let p = &self.progress;
        if !p.compare_mode.get().is_overlay()
            || p.stage_stack.visible_child_name().as_deref() != Some("overlay")
        {
            return;
        }
        let texture = |pic: &gtk4::Picture| pic.paintable().and_downcast::<gdk::Texture>();
        let key: PairKey = (
            p.side_a_picture.widget_name().to_string(),
            p.side_b_picture.widget_name().to_string(),
        );
        let (Some(ta), Some(tb)) = (texture(&p.side_a_picture), texture(&p.side_b_picture)) else {
            p.compare_draw.borrow_mut().pair = None;
            p.overlay_status.set_text("Loading stills…");
            p.overlay_status.set_visible(true);
            p.overlay_info.set_visible(false);
            p.overlay_area.queue_draw();
            return;
        };
        p.overlay_preview
            .set_ratio(f64::from(ta.width()) / f64::from(ta.height()));
        let hit = p.compare_cache.borrow_mut().get(&key);
        {
            let mut draw = p.compare_draw.borrow_mut();
            draw.mode = p.compare_mode.get();
            draw.pair = hit.clone();
        }
        p.overlay_area.queue_draw();
        if let Some(pair) = hit {
            p.overlay_status.set_visible(false);
            p.overlay_info.set_text(&format!(
                "{:.1}% changed · {}×{}",
                pair.changed * 100.0,
                pair.width,
                pair.height
            ));
            p.overlay_info
                .set_visible(p.compare_mode.get() == CompareMode::Difference);
            return;
        }
        p.overlay_info.set_visible(false);
        p.overlay_status.set_visible(true);
        let mut cache = p.compare_cache.borrow_mut();
        if cache.failed.contains(&key) {
            p.overlay_status.set_text("Difference unavailable");
            return;
        }
        p.overlay_status.set_text("Computing difference…");
        if !cache.in_flight.insert(key.clone()) {
            return;
        }
        drop(cache);
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = gio::spawn_blocking(move || progress_compare::compute_pair(&ta, &tb)).await;
            let Some(s) = weak.upgrade() else { return };
            {
                let mut cache = s.progress.compare_cache.borrow_mut();
                cache.in_flight.remove(&key);
                match res.ok().and_then(ComparePair::from_pixels) {
                    Some(pair) => cache.insert(key, Rc::new(pair)),
                    None => {
                        if cache.failed.len() >= PAIR_FAILED_MAX_ENTRIES {
                            cache.failed.clear();
                        }
                        cache.failed.insert(key);
                    }
                }
            }
            s.ensure_compare_pair();
        });
    }

    fn step_progress_compare_a(self: &Rc<Self>, delta: isize) {
        let stills = self.visible_progress_stills();
        let groups = group_stills_by_caption(&stills);
        let active_key = self.state.borrow().progress_selected_camera.clone();
        let Some(len) = active_key
            .as_deref()
            .and_then(|k| groups.iter().find(|g| g.key == k))
            .map(|g| g.items.len())
            .filter(|&n| n > 0)
        else {
            return;
        };
        let cur = self.progress.compare_a.get().unwrap_or(0).min(len - 1);
        let next = (cur as isize + delta).clamp(0, (len - 1) as isize) as usize;
        if next != cur {
            self.progress.compare_a.set(Some(next));
            self.render_progress_page();
        }
    }

    /// Whether Left/Right should go to the focused widget instead (a slider
    /// or dropdown handles arrows itself).
    fn focus_takes_arrows(&self) -> bool {
        let mut cur = gtk4::prelude::GtkWindowExt::focus(&self.window);
        while let Some(w) = cur {
            if w.is::<gtk4::Scale>() || w.is::<gtk4::DropDown>() || w.is::<gtk4::Popover>() {
                return true;
            }
            cur = w.parent();
        }
        false
    }

    /// Wires the compare toolbar, the overlay's wipe drag, the stage's click
    /// targets and Left/Right keys.
    pub(super) fn wire_progress_compare(self: &Rc<Self>) {
        let p = &self.progress;
        self.wire_progress_zoom();
        self.wire_progress_thumb_sync();
        {
            let weak = Rc::downgrade(self);
            p.back_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.progress_back_to_all();
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            p.select_btn.connect_toggled(move |btn| {
                let Some(s) = weak.upgrade() else { return };
                let selection = &s.progress.selection;
                selection.active.set(btn.is_active());
                if !btn.is_active() {
                    selection.selected.borrow_mut().clear();
                }
                s.sync_progress_selection();
            });
            let weak = Rc::downgrade(self);
            p.cancel_select_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.cancel_progress_delete();
                }
            });
            let weak = Rc::downgrade(self);
            p.delete_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.ask_delete_progress_selection();
                }
            });
            let weak = Rc::downgrade(self);
            p.delete_modal.cancel_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.cancel_progress_delete();
                }
            });
            let weak = Rc::downgrade(self);
            p.delete_modal.confirm_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.confirm_progress_delete();
                }
            });
        }
        for (mode, btn) in &p.mode_btns {
            let weak = Rc::downgrade(self);
            let mode = *mode;
            btn.connect_toggled(move |b| {
                let Some(s) = weak.upgrade() else { return };
                if s.progress.updating_compare.get() || !b.is_active() {
                    return;
                }
                s.progress.compare_mode.set(mode);
                s.progress.compare_draw.borrow_mut().mode = mode;
                s.render_progress_page();
            });
        }
        {
            let weak = Rc::downgrade(self);
            p.a_dropdown.connect_selected_notify(move |dd| {
                let Some(s) = weak.upgrade() else { return };
                if s.progress.updating_compare.get() || dd.selected() == gtk4::INVALID_LIST_POSITION
                {
                    return;
                }
                s.progress.compare_a.set(Some(dd.selected() as usize));
                s.render_progress_page();
            });
        }
        {
            let weak = Rc::downgrade(self);
            p.b_dropdown.connect_selected_notify(move |dd| {
                let Some(s) = weak.upgrade() else { return };
                if s.progress.updating_compare.get() || dd.selected() == gtk4::INVALID_LIST_POSITION
                {
                    return;
                }
                s.state.borrow_mut().progress_selected_version = Some(dd.selected() as usize);
                s.render_progress_page();
            });
        }
        {
            let weak = Rc::downgrade(self);
            p.swap_btn.connect_clicked(move |_| {
                let Some(s) = weak.upgrade() else { return };
                let b = s.state.borrow().progress_selected_version;
                let a = s.progress.compare_a.get();
                s.progress.compare_a.set(b);
                s.state.borrow_mut().progress_selected_version = a;
                s.render_progress_page();
            });
        }
        for (btn, style) in [
            (&p.delta_btn, DiffStyle::Delta),
            (&p.tint_btn, DiffStyle::Tint),
        ] {
            let weak = Rc::downgrade(self);
            btn.connect_toggled(move |b| {
                let Some(s) = weak.upgrade() else { return };
                if b.is_active() {
                    s.progress.compare_draw.borrow_mut().style = style;
                    s.progress.overlay_area.queue_draw();
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            p.gain_scale.connect_value_changed(move |sc| {
                let Some(s) = weak.upgrade() else { return };
                s.progress.compare_draw.borrow_mut().gain = sc.value().round().max(1.0) as u32;
                s.progress.overlay_area.queue_draw();
            });
        }
        {
            let weak = Rc::downgrade(self);
            p.wipe_scale.connect_value_changed(move |sc| {
                let Some(s) = weak.upgrade() else { return };
                s.progress.compare_draw.borrow_mut().wipe = sc.value() / 100.0;
                s.progress.overlay_area.queue_draw();
            });
        }

        // Dragging over the wipe moves the split. In select mode a press on
        // the stage instead toggles the side it hit: left of the split is
        // A, right is B.
        {
            let drag = gtk4::GestureDrag::new();
            let set_wipe = {
                let weak = Rc::downgrade(self);
                move |x: f64| {
                    let Some(s) = weak.upgrade() else { return };
                    let p = &s.progress;
                    if p.compare_mode.get() != CompareMode::Wipe || p.selection.active.get() {
                        return;
                    }
                    let area = &p.overlay_area;
                    let rect = progress_compare::pair_rect(
                        &p.compare_draw.borrow(),
                        f64::from(area.width()),
                        f64::from(area.height()),
                    );
                    if let Some((rx, _, rw, _)) = rect.filter(|r| r.2 > 0.0) {
                        p.wipe_scale
                            .set_value(((x - rx) / rw).clamp(0.0, 1.0) * 100.0);
                    }
                }
            };
            let begin = {
                let weak = Rc::downgrade(self);
                let set_wipe = set_wipe.clone();
                move |x: f64| {
                    let Some(s) = weak.upgrade() else { return };
                    if s.progress.selection.active.get() {
                        s.toggle_progress_compare_side(x);
                    } else {
                        set_wipe(x);
                    }
                }
            };
            drag.connect_drag_begin(move |_, x, _| begin(x));
            drag.connect_drag_update(move |g, dx, _| {
                if let Some((x, _)) = g.start_point() {
                    set_wipe(x + dx);
                }
            });
            p.overlay_area.add_controller(drag);
        }

        // Clicking the left or right third of the single stage steps; in
        // select mode the whole stage toggles the shown still instead.
        {
            let click = gtk4::GestureClick::new();
            let weak = Rc::downgrade(self);
            click.connect_released(move |g, _, x, y| {
                let Some(s) = weak.upgrade() else { return };
                let p = &s.progress;
                if p.selection.active.get() {
                    // The checkbox toggles itself; a press that lands on it
                    // must not toggle the still a second time.
                    if let Some(check) = p.stage_check.first_child() {
                        if within_child(&p.stage_overlay, &check, x, y) {
                            return;
                        }
                    }
                    if let Some(item) = p.selection.item_in_slot(&p.stage_check) {
                        s.toggle_progress_still(&item);
                    }
                    return;
                }
                let Some(w) = g.widget() else { return };
                let width = f64::from(w.width());
                if x < width / 3.0 {
                    s.step_progress_version(-1);
                } else if x > width * 2.0 / 3.0 {
                    s.step_progress_version(1);
                }
            });
            p.stage_overlay.add_controller(click);
        }

        // In select mode, clicking a stacked side toggles that side's still.
        for (picture, slot) in [
            (&p.side_a_picture, &p.side_a_check),
            (&p.side_b_picture, &p.side_b_check),
        ] {
            let click = gtk4::GestureClick::new();
            let weak = Rc::downgrade(self);
            let slot = slot.clone();
            click.connect_released(move |_, _, _, _| {
                let Some(s) = weak.upgrade() else { return };
                if !s.progress.selection.active.get() {
                    return;
                }
                if let Some(item) = s.progress.selection.item_in_slot(&slot) {
                    s.toggle_progress_still(&item);
                }
            });
            picture.add_controller(click);
        }

        // A picture getting its texture may complete a pending pair.
        for pic in [&p.side_a_picture, &p.side_b_picture] {
            let weak = Rc::downgrade(self);
            pic.connect_paintable_notify(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.ensure_compare_pair();
                }
            });
        }

        // Anywhere on the detail view, before GTK's focus navigation takes
        // them: Left/Right step versions, Escape/Backspace go back to every
        // camera.
        let keys = gtk4::EventControllerKey::new();
        keys.set_propagation_phase(gtk4::PropagationPhase::Capture);
        let weak = Rc::downgrade(self);
        keys.connect_key_pressed(move |_, key, _, state| {
            let Some(s) = weak.upgrade() else {
                return glib::Propagation::Proceed;
            };
            let right = match key {
                gdk::Key::Left => Some(false),
                gdk::Key::Right => Some(true),
                gdk::Key::Escape | gdk::Key::BackSpace => None,
                _ => return glib::Propagation::Proceed,
            };
            let in_detail = {
                let st = s.state.borrow();
                st.top_view == TopView::Progress && st.progress_selected_camera.is_some()
            };
            let blocked = gdk::ModifierType::CONTROL_MASK
                | gdk::ModifierType::ALT_MASK
                | gdk::ModifierType::SUPER_MASK
                | gdk::ModifierType::META_MASK;
            if state.intersects(blocked)
                || s.settings.backdrop.is_visible()
                || s.brief_editor.backdrop.is_visible()
                || s.form_modal.is_open()
                || s.progress.delete_modal.is_open()
                || s.focus_kind() != crate::shortcuts::FocusKind::Other
            {
                return glib::Propagation::Proceed;
            }
            if key == gdk::Key::Escape
                && s.progress.selection.active.get()
                && s.state.borrow().top_view == TopView::Progress
            {
                s.cancel_progress_delete();
                return glib::Propagation::Stop;
            }
            if !in_detail || s.focus_takes_arrows() {
                return glib::Propagation::Proceed;
            }
            // Escape and Backspace go back to every camera.
            let Some(right) = right else {
                s.progress_back_to_all();
                return glib::Propagation::Stop;
            };
            let comparing = s.progress.compare_mode.get() != CompareMode::Single;
            let shift = state.contains(gdk::ModifierType::SHIFT_MASK);
            match arrow_step(right, shift, comparing) {
                Some((CompareTarget::A, d)) => s.step_progress_compare_a(d),
                Some((CompareTarget::B, d)) => s.step_progress_version(d),
                None => return glib::Propagation::Proceed,
            }
            glib::Propagation::Stop
        });
        self.window.add_controller(keys);
    }

    /// The preview zoom slider and buttons, Ctrl+scroll over the page,
    /// and + / − (Ctrl+0 to reset) from the keyboard.
    fn wire_progress_zoom(self: &Rc<Self>) {
        let p = &self.progress;
        let saved = self.state.borrow().config.progress_thumb_zoom;
        let start = clamp_thumb_zoom(i32::from(saved.unwrap_or(DEFAULT_THUMB_ZOOM)));
        p.zoom.set(start);
        p.resize_previews(start);
        p.updating_zoom.set(true);
        p.zoom_scale.set_value(f64::from(start));
        p.updating_zoom.set(false);
        p.zoom_out_btn.set_sensitive(start > 0);
        p.zoom_in_btn.set_sensitive(start + 1 < THUMB_ZOOM_STEPS);

        let weak = Rc::downgrade(self);
        p.zoom_scale.connect_value_changed(move |scale| {
            let Some(s) = weak.upgrade() else { return };
            if !s.progress.updating_zoom.get() {
                s.set_progress_zoom(scale.value().round() as i32);
            }
        });
        for (btn, delta) in [(&p.zoom_out_btn, -1), (&p.zoom_in_btn, 1)] {
            let weak = Rc::downgrade(self);
            btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.set_progress_zoom(i32::from(s.progress.zoom.get()) + delta);
                }
            });
        }
        // Ctrl+scroll anywhere on the page, before the lists scroll.
        let wheel = gtk4::EventControllerScroll::new(
            gtk4::EventControllerScrollFlags::VERTICAL | gtk4::EventControllerScrollFlags::DISCRETE,
        );
        wheel.set_propagation_phase(gtk4::PropagationPhase::Capture);
        let weak = Rc::downgrade(self);
        wheel.connect_scroll(move |ctl, _, dy| {
            let Some(s) = weak.upgrade() else {
                return glib::Propagation::Proceed;
            };
            if !ctl
                .current_event_state()
                .contains(gdk::ModifierType::CONTROL_MASK)
                || dy == 0.0
            {
                return glib::Propagation::Proceed;
            }
            let delta = if dy < 0.0 { 1 } else { -1 };
            s.set_progress_zoom(i32::from(s.progress.zoom.get()) + delta);
            glib::Propagation::Stop
        });
        p.root.add_controller(wheel);

        let keys = gtk4::EventControllerKey::new();
        keys.set_propagation_phase(gtk4::PropagationPhase::Capture);
        let weak = Rc::downgrade(self);
        keys.connect_key_pressed(move |_, key, _, state| {
            let Some(s) = weak.upgrade() else {
                return glib::Propagation::Proceed;
            };
            let Some(step) = zoom_key_step(key, state) else {
                return glib::Propagation::Proceed;
            };
            if s.state.borrow().top_view != TopView::Progress
                || s.settings.backdrop.is_visible()
                || s.brief_editor.backdrop.is_visible()
                || s.form_modal.is_open()
                || s.progress.delete_modal.is_open()
                || s.focus_kind() != crate::shortcuts::FocusKind::Other
            {
                return glib::Propagation::Proceed;
            }
            let next = match step {
                ZoomKey::By(d) => i32::from(s.progress.zoom.get()) + d,
                ZoomKey::Reset => i32::from(DEFAULT_THUMB_ZOOM),
            };
            s.set_progress_zoom(next);
            glib::Propagation::Stop
        });
        self.window.add_controller(keys);
    }

    pub(super) fn step_progress_version(self: &Rc<Self>, delta: isize) {
        let stills = self.visible_progress_stills();
        let groups = group_stills_by_caption(&stills);
        let active_key = self.state.borrow().progress_selected_camera.clone();
        let Some(group) = active_key
            .as_deref()
            .and_then(|k| groups.iter().find(|g| g.key == k))
        else {
            return;
        };
        if group.items.is_empty() {
            return;
        }
        let cur = self
            .state
            .borrow()
            .progress_selected_version
            .unwrap_or_else(|| group.items.len() - 1);
        let next = (cur as isize + delta).clamp(0, (group.items.len() - 1) as isize) as usize;
        if next != cur {
            self.state.borrow_mut().progress_selected_version = Some(next);
            self.render_progress_page();
        }
    }

    /// A press on the wipe/difference stage in select mode toggles the side
    /// it hit: the left half is A, the right half is B. The inline
    /// checkboxes stop presses that land on them, so nothing toggles twice.
    pub(super) fn toggle_progress_compare_side(self: &Rc<Self>, x: f64) {
        let p = &self.progress;
        if !p.selection.active.get() {
            return;
        }
        let on_a = x < f64::from(p.overlay_area.width()) / 2.0;
        let slot = if on_a {
            &p.overlay_a_check
        } else {
            &p.overlay_b_check
        };
        if let Some(item) = p.selection.item_in_slot(slot) {
            self.toggle_progress_still(&item);
        }
    }

    fn ask_delete_progress_selection(&self) {
        let p = &self.progress;
        let targets = progress_delete_order(&p.selection.selected.borrow());
        if targets.is_empty() {
            return;
        }
        let count = targets.len();
        *p.pending_delete.borrow_mut() = targets;
        p.delete_modal.open(
            &format!("Delete {count} screenshots?"),
            "The selected screenshots will be removed from Progress and their tickets.",
            "The server’s stored copies will be deleted. This can’t be undone.",
            &format!("Delete {count}"),
        );
    }

    pub(super) fn cancel_progress_delete(&self) {
        let p = &self.progress;
        if p.deleting.get() {
            return;
        }
        p.pending_delete.borrow_mut().clear();
        p.delete_modal.close();
        p.select_btn.set_active(false);
    }

    pub(super) fn confirm_progress_delete(self: &Rc<Self>) {
        let p = &self.progress;
        let targets = p.pending_delete.borrow().clone();
        if targets.is_empty() || p.deleting.get() {
            return;
        }
        let Some(api) = self.state.borrow().api.clone() else {
            return;
        };
        let groups = group_stills_by_caption(&self.visible_progress_stills());
        p.deleting.set(true);
        p.delete_modal.set_busy(true);
        let tokio = self.tokio.clone();
        let weak = Rc::downgrade(self);
        glib::MainContext::default().spawn_local(async move {
            let res = tokio
                .spawn(async move {
                    let boards = targets
                        .iter()
                        .map(|item| item.board_id)
                        .collect::<HashSet<_>>();
                    let mut deleted = Vec::new();
                    let result = async {
                        let mut current = HashMap::new();
                        for &board in &boards {
                            current.insert(board, api.board_progress(board).await?);
                        }
                        if targets
                            .iter()
                            .any(|item| !current[&item.board_id].contains(&item.still))
                        {
                            return Err(
                                "The screenshots changed. Select them again before deleting."
                                    .to_string(),
                            );
                        }
                        for item in targets {
                            api.delete_attachment(
                                item.board_id,
                                &item.still.slug,
                                item.still.index,
                            )
                            .await?;
                            deleted.push(item);
                        }
                        Ok(())
                    }
                    .await;
                    let mut updated = HashMap::new();
                    for board in boards {
                        if let Ok(stills) = api.board_progress(board).await {
                            updated.insert(board, stills);
                        }
                    }
                    (deleted, updated, result)
                })
                .await;
            let Some(s) = weak.upgrade() else { return };
            let p = &s.progress;
            p.deleting.set(false);
            p.pending_delete.borrow_mut().clear();
            let (deleted, updated, result) = match res {
                Ok(outcome) => outcome,
                Err(err) => (Vec::new(), HashMap::new(), Err(err.to_string())),
            };
            for item in &deleted {
                s.forget_attachments_from(item.board_id, &item.still.slug, item.still.index);
            }
            let deleted_keys = deleted.iter().collect::<HashSet<_>>();
            let adjust = |key: &str, mut version: Option<usize>| {
                if let Some(group) = groups.iter().find(|g| g.key == key) {
                    let mut length = group.items.len();
                    for (idx, item) in group.items.iter().enumerate().rev() {
                        if deleted_keys.contains(item) {
                            length -= 1;
                            version = index_after_delete(version, idx, length);
                        }
                    }
                }
                version
            };
            {
                let mut st = s.state.borrow_mut();
                // If a read failed after a successful delete, don't leave
                // stale targets behind with indices that now name other stills.
                for item in &deleted {
                    if let Some(stills) = st.progress_by_board.get_mut(&item.board_id) {
                        stills.retain_mut(|still| {
                            if still.slug != item.still.slug {
                                return true;
                            }
                            if still.index == item.still.index {
                                return false;
                            }
                            if still.index > item.still.index {
                                still.index -= 1;
                            }
                            true
                        });
                    }
                }
                st.progress_by_board.extend(updated);
                if let Some(key) = st.progress_selected_camera.as_deref() {
                    p.compare_a.set(adjust(key, p.compare_a.get()));
                    st.progress_selected_version = adjust(key, st.progress_selected_version);
                }
                let mut last = p.last_camera.borrow_mut();
                if let Some((key, version, a)) = last.as_mut() {
                    *a = adjust(key, *a);
                    if let Some(next) = adjust(key, Some(*version)) {
                        *version = next;
                    } else {
                        *last = None;
                    }
                }
            }
            p.select_btn.set_active(false);
            s.render_progress_page();
            if let Err(err) = result {
                p.delete_modal.show_error(&err);
                p.delete_modal.confirm_btn.set_sensitive(false);
            } else {
                s.cancel_progress_delete();
            }
        });
    }

    /// Wires scroll and resize notifications on all three Progress scroll
    /// areas so only visible (and near-viewport) thumbnails are loaded.
    fn wire_progress_thumb_sync(self: &Rc<Self>) {
        let p = &self.progress;
        let adjs = [
            p.list_scroll.vadjustment(),
            p.grid_scroll.vadjustment(),
            p.thumbs_scroll.hadjustment(),
        ];
        for adj in adjs {
            let weak = Rc::downgrade(self);
            adj.connect_value_changed(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.schedule_progress_thumb_sync();
                }
            });
            let weak = Rc::downgrade(self);
            adj.connect_page_size_notify(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.schedule_progress_thumb_sync();
                }
            });
            let weak = Rc::downgrade(self);
            adj.connect_upper_notify(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.schedule_progress_thumb_sync();
                }
            });
        }
    }

    pub(super) fn schedule_progress_thumb_sync(self: &Rc<Self>) {
        if self.progress.thumb_sync_pending.replace(true) {
            return;
        }
        let weak = Rc::downgrade(self);
        glib::idle_add_local_once(move || {
            let Some(s) = weak.upgrade() else { return };
            s.progress.thumb_sync_pending.set(false);
            s.sync_progress_thumbs();
        });
    }

    fn sync_progress_thumbs(self: &Rc<Self>) {
        if self.state.borrow().top_view != TopView::Progress {
            return;
        }
        let p = &self.progress;
        if p.root.visible_child_name().as_deref() != Some("content") {
            return;
        }
        self.sync_thumb_list(&p.list_scroll, &p.sidebar_thumbs, false);
        match p.view_stack.visible_child_name().as_deref() {
            Some("grid") => self.sync_thumb_list(&p.grid_scroll, &p.grid_thumbs, false),
            Some("detail") => self.sync_thumb_list(&p.thumbs_scroll, &p.film_thumbs, true),
            _ => {}
        }
    }

    fn sync_thumb_list(
        self: &Rc<Self>,
        scroll: &gtk4::ScrolledWindow,
        thumbs: &std::cell::RefCell<Vec<LazyThumb>>,
        horizontal: bool,
    ) {
        let Some(viewport) = scroll.child() else {
            return;
        };
        let viewport_size = f64::from(if horizontal {
            viewport.width()
        } else {
            viewport.height()
        });
        if viewport_size <= 0.0 {
            return;
        }
        // Snapshot the weak targets to avoid holding RefCell across
        // load_image_into_picture (which may borrow other window state).
        let items: Vec<(gtk4::Widget, gtk4::Picture, String)> = thumbs
            .borrow()
            .iter()
            .map(|t| (t.anchor.clone(), t.picture.clone(), t.path.clone()))
            .collect();
        for (anchor, picture, path) in items {
            let vis = match anchor.compute_bounds(&viewport) {
                Some(b) => {
                    let (start, size) = if horizontal {
                        (f64::from(b.x()), f64::from(b.width()))
                    } else {
                        (f64::from(b.y()), f64::from(b.height()))
                    };
                    classify_thumb_visibility(start, size, viewport_size)
                }
                None => ThumbVisibility::Unload,
            };
            match vis {
                ThumbVisibility::Load => self.load_image_into_picture(&path, &picture, None),
                ThumbVisibility::Keep => {}
                ThumbVisibility::Unload => self.unload_image_from_picture(&picture),
            }
        }
    }

    pub(super) fn unload_thumb_list(&self, thumbs: &std::cell::RefCell<Vec<LazyThumb>>) {
        for thumb in thumbs.borrow().iter() {
            self.unload_image_from_picture(&thumb.picture);
        }
    }

    pub(super) fn clear_thumb_list(&self, thumbs: &std::cell::RefCell<Vec<LazyThumb>>) {
        self.unload_thumb_list(thumbs);
        thumbs.borrow_mut().clear();
    }

    pub(super) fn unload_progress_detail_pictures(&self) {
        let p = &self.progress;
        self.unload_image_from_picture(&p.stage_picture);
        self.unload_image_from_picture(&p.side_a_picture);
        self.unload_image_from_picture(&p.side_b_picture);
    }

    /// Releases every Progress texture and cancels unstarted queued fetches
    /// when switching away from the Progress tab or showing the empty state.
    pub(super) fn unload_all_progress_thumbs(&self) {
        let p = &self.progress;
        self.unload_thumb_list(&p.sidebar_thumbs);
        self.unload_thumb_list(&p.grid_thumbs);
        self.unload_thumb_list(&p.film_thumbs);
        self.unload_progress_detail_pictures();
    }

    /// Drops cached images and compare pairs for a ticket's attachments from
    /// `index` on: deleting one shifts the later ones down, so their paths
    /// now name other images.
    fn forget_attachments_from(&self, board_id: i64, slug: &str, index: usize) {
        let prefix = attachment_path(board_id, slug, 0);
        let prefix = prefix.trim_end_matches('0');
        self.image_cache
            .borrow_mut()
            .forget_attachments_from(prefix, index);
        self.progress.compare_cache.borrow_mut().clear();
        *self.last_rendered_progress_thumbs.borrow_mut() = None;
    }
}
