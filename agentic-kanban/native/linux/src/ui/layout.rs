use super::director::{clamp_director_height, DIRECTOR_DEFAULT_HEIGHT};
use super::widgets::set_active;
use super::{
    clamp_ticket_sidebar_width, ticket_sidebar_rect, ticket_sidebar_view_width, MainView,
    StudioWindow, TopView, TICKET_SIDEBAR_DEFAULT_WIDTH,
};
use gtk4::glib;
use gtk4::prelude::*;
use std::cell::Cell;
use std::rc::Rc;
use std::time::Duration;

impl StudioWindow {
    /// Switches the main section between Board view and Sidebar + ticket view.
    pub(super) fn set_main_view(self: &Rc<Self>, view: MainView) {
        let was_fullscreen = {
            let mut st = self.state.borrow_mut();
            st.main_view = view;
            st.director_fullscreen
        };
        set_active(
            &[self.view_board_btn.clone(), self.view_ticket_btn.clone()],
            Some(match view {
                MainView::Board => 0,
                MainView::Ticket => 1,
            }),
        );
        self.sync_board_search_visibility();
        self.apply_main_view_layout();
        if was_fullscreen {
            self.set_director_fullscreen(false);
        }
        self.render_tickets_list();
    }

    /// Places the overview/board and floating ticket sidebar for the current
    /// main view. Board view hides the sidebar when closed and docks it over
    /// the board's right edge with a left-edge drag handle when open; Ticket
    /// view keeps the overview list in the fixed left column and the ticket
    /// fills the area beside it.
    pub(super) fn apply_main_view_layout(self: &Rc<Self>) {
        let (view, sidebar_open) = {
            let st = self.state.borrow();
            (st.main_view, st.ticket_sidebar_open)
        };
        match view {
            MainView::Board => {
                self.main_left_stack
                    .set_visible_child_name(MainView::Board.page_name());
                self.sidebar_root.set_visible(sidebar_open);
                self.ticket.root.set_visible(sidebar_open);
                self.ticket.expand_btn.set_visible(sidebar_open);
                self.sidebar_handle.set_visible(true);
                if sidebar_open {
                    self.apply_sidebar_width();
                } else {
                    self.set_sidebar_alloc_width(0);
                }
            }
            MainView::Ticket => {
                self.main_left_stack
                    .set_visible_child_name(MainView::Ticket.page_name());
                self.sidebar_root.set_visible(true);
                self.ticket.root.set_visible(true);
                self.ticket.expand_btn.set_visible(false);
                self.sidebar_handle.set_visible(false);
                self.apply_ticket_view_width();
            }
        }
        self.main_overlay.queue_allocate();
    }

    /// Width the ticket sidebar should have: remembered, or the default.
    fn wanted_ticket_sidebar_width(&self) -> i32 {
        self.state
            .borrow()
            .config
            .ticket_sidebar_width
            .unwrap_or(TICKET_SIDEBAR_DEFAULT_WIDTH)
    }

    /// Stores the exact right-docked width for the overlay child and queues a
    /// new allocation; the child's natural width never overrides this.
    fn set_sidebar_alloc_width(&self, width: i32) {
        let width = width.max(0);
        let changed = self.sidebar_alloc_width.replace(width) != width;
        self.sidebar_root.set_size_request(-1, -1);
        if changed {
            self.sidebar_root.queue_resize();
            self.main_overlay.queue_allocate();
        }
    }

    /// Sizes the floating sidebar to its remembered width, clamped so the
    /// board remains usable beside it.
    pub(super) fn apply_sidebar_width(&self) {
        let total = self.main_overlay.width();
        if total <= 0 {
            return;
        }
        let width = ticket_sidebar_view_width(
            MainView::Board,
            true,
            total,
            self.wanted_ticket_sidebar_width(),
        );
        self.set_sidebar_alloc_width(width);
    }

    /// Sizes the ticket pane beside the fixed overview column in Ticket view.
    fn apply_ticket_view_width(&self) {
        let total = self.main_overlay.width();
        if total <= 0 {
            return;
        }
        let width = ticket_sidebar_view_width(
            MainView::Ticket,
            true,
            total,
            self.wanted_ticket_sidebar_width(),
        );
        self.set_sidebar_alloc_width(width);
    }

    /// Re-applies the current view's width when the main area resizes.
    fn reapply_main_view_widths(&self) {
        let (view, sidebar_open) = {
            let st = self.state.borrow();
            (st.main_view, st.ticket_sidebar_open)
        };
        match view {
            MainView::Board if sidebar_open => self.apply_sidebar_width(),
            MainView::Ticket => self.apply_ticket_view_width(),
            _ => {}
        }
    }

    /// Keeps the Settings panel fitted to the window while it is open.
    pub(super) fn wire_settings_fit(self: &Rc<Self>) {
        for prop in ["width", "height"] {
            let weak = Rc::downgrade(self);
            self.settings
                .backdrop
                .connect_notify_local(Some(prop), move |backdrop, _| {
                    let Some(s) = weak.upgrade() else { return };
                    if backdrop.is_visible() {
                        s.settings
                            .fit_to_window(backdrop.width(), backdrop.height());
                    }
                });
        }
    }

    /// Keeps the floating ticket sidebar at its remembered width as the
    /// window resizes, and remembers a new width only when the user drags the
    /// sidebar's left-edge handle.
    pub(super) fn wire_sidebar_divider(self: &Rc<Self>) {
        let weak = Rc::downgrade(self);
        self.main_overlay
            .connect_get_child_position(move |overlay, _widget| {
                let s = weak.upgrade()?;
                Some(ticket_sidebar_rect(
                    overlay.width(),
                    overlay.height(),
                    s.sidebar_alloc_width.get(),
                ))
            });

        let weak = Rc::downgrade(self);
        self.main_overlay
            .connect_notify_local(Some("width"), move |overlay, _| {
                let Some(s) = weak.upgrade() else { return };
                if overlay.width() <= 0 {
                    return;
                }
                let weak = Rc::downgrade(&s);
                glib::idle_add_local_once(move || {
                    if let Some(s) = weak.upgrade() {
                        s.reapply_main_view_widths();
                    }
                });
            });

        let drag = gtk4::GestureDrag::new();
        let start_width = Rc::new(Cell::new(0));
        {
            let weak = Rc::downgrade(self);
            let start_width = Rc::clone(&start_width);
            drag.connect_drag_begin(move |_, _, _| {
                let Some(s) = weak.upgrade() else { return };
                let (view, sidebar_open) = {
                    let st = s.state.borrow();
                    (st.main_view, st.ticket_sidebar_open)
                };
                if view != MainView::Board || !sidebar_open {
                    return;
                }
                let wanted = s.wanted_ticket_sidebar_width();
                let total = s.main_overlay.width();
                let current = s.sidebar_alloc_width.get();
                start_width.set(if current > 0 {
                    current
                } else if total > 0 {
                    clamp_ticket_sidebar_width(wanted, total)
                } else {
                    wanted
                });
            });
        }
        {
            let weak = Rc::downgrade(self);
            let start_width = Rc::clone(&start_width);
            drag.connect_drag_update(move |_, offset_x, _| {
                let Some(s) = weak.upgrade() else { return };
                let (view, sidebar_open, top_view) = {
                    let st = s.state.borrow();
                    (st.main_view, st.ticket_sidebar_open, st.top_view)
                };
                if view != MainView::Board || !sidebar_open || top_view != TopView::Board {
                    return;
                }
                let total = s.main_overlay.width();
                if total <= 0 {
                    return;
                }
                let raw = start_width.get() - offset_x.round() as i32;
                let width = clamp_ticket_sidebar_width(raw, total);
                s.set_sidebar_alloc_width(width);
                if s.state.borrow().config.ticket_sidebar_width == Some(width) {
                    return;
                }
                s.state.borrow_mut().config.ticket_sidebar_width = Some(width);
                s.schedule_sidebar_width_save();
            });
        }
        self.sidebar_handle.add_controller(drag);
    }

    fn schedule_sidebar_width_save(self: &Rc<Self>) {
        if let Some(id) = self.sidebar_width_save.borrow_mut().take() {
            id.remove();
        }
        let weak = Rc::downgrade(self);
        let id = glib::timeout_add_local_once(Duration::from_millis(400), move || {
            let Some(s) = weak.upgrade() else { return };
            s.sidebar_width_save.borrow_mut().take();
            let _ = s.state.borrow().config.save();
        });
        *self.sidebar_width_save.borrow_mut() = Some(id);
    }

    /// Updates the active project filter and keeps both the top-bar dropdown
    /// and the overview sidebar filter links in sync.
    pub(super) fn set_project_filter(self: &Rc<Self>, chosen: Option<i64>) {
        {
            let mut st = self.state.borrow_mut();
            if st.selected_project_filter == chosen {
                return;
            }
            st.selected_project_filter = chosen;
            st.queue_summary = None;
        }
        *self.updating_filter.borrow_mut() = true;
        let idx = self
            .project_filter_ids
            .borrow()
            .iter()
            .position(|id| *id == chosen)
            .unwrap_or(0);
        self.project_filter_dropdown.set_selected(idx as u32);
        *self.updating_filter.borrow_mut() = false;
        self.render_filter_summary();

        self.render_queue_chip();
        self.render_tickets_list();
        self.render_progress_page();
        self.render_labs_page();
        self.render_insights_page();
        self.render_research_page();
        self.render_director();
        if self.state.borrow().top_view == TopView::Insights {
            self.refresh_insights();
        }
        if self.state.borrow().top_view == TopView::Research {
            self.refresh_research();
        }
        self.refresh_director_and_inbox();
    }

    /// Updates the Board view's label filter and re-renders open views.
    pub(super) fn set_label_filter(self: &Rc<Self>, chosen: Option<String>) {
        {
            let mut st = self.state.borrow_mut();
            if st.selected_label_filter == chosen {
                return;
            }
            st.selected_label_filter = chosen;
        }
        self.sync_dropdowns();
        self.render_tickets_list();
    }

    /// Updates the Board view's reporter filter and re-renders open views.
    pub(super) fn set_reporter_filter(self: &Rc<Self>, chosen: Option<String>) {
        {
            let mut st = self.state.borrow_mut();
            if st.selected_reporter_filter == chosen {
                return;
            }
            st.selected_reporter_filter = chosen;
        }
        self.sync_dropdowns();
        self.render_tickets_list();
    }

    pub(super) fn sync_board_search_visibility(&self) {
        let st = self.state.borrow();
        let visible = st.top_view == TopView::Board && st.main_view == MainView::Board;
        self.board_search_entry.set_visible(visible);
        self.board_search_count
            .set_visible(visible && !self.board_search_entry.text().trim().is_empty());
    }

    /// Re-renders the currently visible board/overview view. Hidden tabs and
    /// subviews are skipped until the user switches back to them.
    pub(super) fn render_tickets_list(self: &Rc<Self>) {
        let (top_view, main_view) = {
            let st = self.state.borrow();
            (st.top_view, st.main_view)
        };
        if top_view != TopView::Board {
            return;
        }
        match main_view {
            MainView::Board => self.render_board_view(),
            MainView::Ticket => self.render_overview_list(),
        }
    }

    /// Bottom height the director should have: remembered, or the default.
    fn wanted_director_height(&self) -> i32 {
        self.state
            .borrow()
            .config
            .director_height
            .unwrap_or(DIRECTOR_DEFAULT_HEIGHT)
    }

    /// Moves the divider so the director is its remembered height.
    pub(super) fn apply_director_height(&self) {
        let total = self.studio_paned.height();
        if total <= 0 {
            return;
        }
        let height = clamp_director_height(self.wanted_director_height(), total);
        self.director_paned_height.set(total);
        self.director_height_applying.set(true);
        self.studio_paned.set_position(total - height);
        self.director_height_applying.set(false);
    }

    /// Keeps the director at its remembered height as the window resizes,
    /// and remembers a new height only when the user drags the divider.
    pub(super) fn wire_director_divider(self: &Rc<Self>) {
        let weak = Rc::downgrade(self);
        self.studio_paned
            .connect_notify_local(Some("max-position"), move |paned, _| {
                let Some(s) = weak.upgrade() else { return };
                {
                    let st = s.state.borrow();
                    if paned.height() <= 0 || st.director_folded || st.director_fullscreen {
                        return;
                    }
                }
                // Defer: a position set inside size-allocate is applied next frame.
                let weak = Rc::downgrade(&s);
                glib::idle_add_local_once(move || {
                    if let Some(s) = weak.upgrade() {
                        let should_apply = {
                            let st = s.state.borrow();
                            !st.director_folded && !st.director_fullscreen
                        };
                        if should_apply {
                            s.apply_director_height();
                        }
                    }
                });
            });

        let weak = Rc::downgrade(self);
        self.studio_paned.connect_position_notify(move |paned| {
            let Some(s) = weak.upgrade() else { return };
            let total = paned.height();
            // Only a drag moves the divider without the paned changing
            // height; startup sizing and window resizes must not be saved.
            let (folded, fullscreen) = {
                let st = s.state.borrow();
                (st.director_folded, st.director_fullscreen)
            };
            if s.director_height_applying.get()
                || total <= 0
                || total != s.director_paned_height.get()
                || folded
                || fullscreen
                || !s.director.expanded_pane.is_visible()
                || !s.main_overlay.is_visible()
            {
                return;
            }
            let height = clamp_director_height(total - paned.position(), total);
            if s.state.borrow().config.director_height == Some(height) {
                return;
            }
            s.state.borrow_mut().config.director_height = Some(height);
            s.schedule_director_height_save();
        });
    }

    fn schedule_director_height_save(self: &Rc<Self>) {
        if let Some(id) = self.director_height_save.borrow_mut().take() {
            id.remove();
        }
        let weak = Rc::downgrade(self);
        let id = glib::timeout_add_local_once(Duration::from_millis(400), move || {
            let Some(s) = weak.upgrade() else { return };
            s.director_height_save.borrow_mut().take();
            let _ = s.state.borrow().config.save();
        });
        *self.director_height_save.borrow_mut() = Some(id);
    }
}
