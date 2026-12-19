use super::dialogs::SetupWidgets;
use super::director_prefs;
use super::insights::insights_window_hours;
use super::{DirectorTab, MainView, StudioWindow, TicketTab, TopView, SHORTCUT_MODIFIERS};
use crate::config::normalize_server_url;
use crate::shortcuts;
use gtk4::gdk;
use gtk4::gio;
use gtk4::glib;
use gtk4::prelude::*;
use std::rc::Rc;

impl StudioWindow {
    pub(super) fn wire_actions(self: &Rc<Self>, app: &gtk4::Application) {
        // Preferences / Settings: Ctrl+Shift+P
        let act_prefs = gio::SimpleAction::new("preferences", None);
        {
            let weak = Rc::downgrade(self);
            act_prefs.connect_activate(move |_, _| {
                if let Some(s) = weak.upgrade() {
                    s.show_settings();
                }
            });
        }
        self.window.add_action(&act_prefs);

        // Close selected ticket: Ctrl+Shift+W
        let act_close = gio::SimpleAction::new("close-ticket", None);
        {
            let weak = Rc::downgrade(self);
            act_close.connect_activate(move |_, _| {
                if let Some(s) = weak.upgrade() {
                    s.close_ticket();
                }
            });
        }
        self.window.add_action(&act_close);

        // Refresh / reconnect: Ctrl+Shift+R
        let act_refresh = gio::SimpleAction::new("refresh", None);
        {
            let weak = Rc::downgrade(self);
            act_refresh.connect_activate(move |_, _| {
                if let Some(s) = weak.upgrade() {
                    s.refresh_all();
                }
            });
        }
        self.window.add_action(&act_refresh);

        // Open in browser
        let act_browser = gio::SimpleAction::new("open-browser", None);
        {
            let weak = Rc::downgrade(self);
            act_browser.connect_activate(move |_, _| {
                if let Some(s) = weak.upgrade() {
                    s.open_in_browser();
                }
            });
        }
        self.window.add_action(&act_browser);

        // Toggle Board view / Sidebar + ticket view: Ctrl+Shift+B
        let act_view = gio::SimpleAction::new("toggle-main-view", None);
        {
            let weak = Rc::downgrade(self);
            act_view.connect_activate(move |_, _| {
                if let Some(s) = weak.upgrade() {
                    let next = s.state.borrow().main_view.toggled();
                    s.set_top_view(TopView::Board);
                    s.set_main_view(next);
                }
            });
        }
        self.window.add_action(&act_view);

        // Hide / show the director: Ctrl+Shift+D
        let act_director = gio::SimpleAction::new("toggle-director", None);
        {
            let weak = Rc::downgrade(self);
            act_director.connect_activate(move |_, _| {
                if let Some(s) = weak.upgrade() {
                    let folded = s.state.borrow().director_folded;
                    s.set_director_folded(!folded);
                }
            });
        }
        self.window.add_action(&act_director);

        // Fullscreen / restore the director: Ctrl+Shift+F
        let act_director_fs = gio::SimpleAction::new("toggle-director-fullscreen", None);
        {
            let weak = Rc::downgrade(self);
            act_director_fs.connect_activate(move |_, _| {
                if let Some(s) = weak.upgrade() {
                    s.set_top_view(TopView::Board);
                    let fullscreen = s.state.borrow().director_fullscreen;
                    s.set_director_fullscreen(!fullscreen);
                }
            });
        }
        self.window.add_action(&act_director_fs);

        // Next / previous ticket tab: Ctrl+Alt+PageDown / PageUp
        let act_next_tab = gio::SimpleAction::new("next-tab", None);
        {
            let weak = Rc::downgrade(self);
            act_next_tab.connect_activate(move |_, _| {
                if let Some(s) = weak.upgrade() {
                    s.cycle_ticket_tab(1);
                }
            });
        }
        self.window.add_action(&act_next_tab);

        let act_prev_tab = gio::SimpleAction::new("prev-tab", None);
        {
            let weak = Rc::downgrade(self);
            act_prev_tab.connect_activate(move |_, _| {
                if let Some(s) = weak.upgrade() {
                    s.cycle_ticket_tab(-1);
                }
            });
        }
        self.window.add_action(&act_prev_tab);

        // New ticket: N (bare key; guarded by the key controller)
        let act_new_ticket = gio::SimpleAction::new("new-ticket", None);
        {
            let weak = Rc::downgrade(self);
            act_new_ticket.connect_activate(move |_, _| {
                if let Some(s) = weak.upgrade() {
                    s.open_new_ticket_modal();
                }
            });
        }
        self.window.add_action(&act_new_ticket);

        // New board: B (bare key; guarded by the key controller)
        let act_new_board = gio::SimpleAction::new("new-board", None);
        {
            let weak = Rc::downgrade(self);
            act_new_board.connect_activate(move |_, _| {
                if let Some(s) = weak.upgrade() {
                    s.open_new_board_modal();
                }
            });
        }
        self.window.add_action(&act_new_board);

        // Archive the open ticket: A (bare key; guarded by the key controller)
        let act_archive = gio::SimpleAction::new("archive-ticket", None);
        {
            let weak = Rc::downgrade(self);
            act_archive.connect_activate(move |_, _| {
                if let Some(s) = weak.upgrade() {
                    s.archive_selected_ticket();
                }
            });
        }
        self.window.add_action(&act_archive);

        // Register every non-bare accelerator from the shared action table so
        // the Settings list and real bindings cannot drift.
        for shortcut in &shortcuts::ACTIONS {
            let Some(action) = shortcut.action else {
                continue;
            };
            if shortcut.binding.is_bare() {
                continue;
            }
            let accel = shortcut.binding.gtk_accel();
            app.set_accels_for_action(&format!("win.{action}"), &[accel.as_str()]);
        }
    }

    pub(super) fn wire_signals(self: &Rc<Self>, setup: SetupWidgets) {
        // Escape closes dialogs/settings; bare-letter shortcuts come from the
        // shared action table and only fire outside terminals and text fields.
        let key_ctrl = gtk4::EventControllerKey::new();
        {
            let weak = Rc::downgrade(self);
            key_ctrl.connect_key_pressed(move |_, key, _, state| {
                let Some(s) = weak.upgrade() else {
                    return glib::Propagation::Proceed;
                };
                if key == gdk::Key::Escape {
                    if s.form_modal.is_open() {
                        s.form_modal.close();
                        return glib::Propagation::Stop;
                    }
                    if s.progress.delete_modal.is_open() {
                        s.cancel_progress_delete();
                        return glib::Propagation::Stop;
                    }
                    if s.brief_editor_open() {
                        s.close_brief_editor();
                        return glib::Propagation::Stop;
                    }
                    if s.settings.backdrop.is_visible() {
                        s.hide_settings();
                        return glib::Propagation::Stop;
                    }
                    let sidebar_open = {
                        let st = s.state.borrow();
                        st.main_view == MainView::Board
                            && st.ticket_sidebar_open
                            && st.top_view == TopView::Board
                            && !st.director_fullscreen
                    };
                    if sidebar_open
                        && s.sidebar_root.is_visible()
                        && s.ticket.root.is_visible()
                        && s.main_overlay.is_visible()
                        && s.main_overlay.is_mapped()
                        && s.focus_kind() != shortcuts::FocusKind::Terminal
                    {
                        s.close_ticket();
                        return glib::Propagation::Stop;
                    }
                }

                let Some(key_name) = key.name() else {
                    return glib::Propagation::Proceed;
                };
                let mods = state & SHORTCUT_MODIFIERS;
                let action = shortcuts::bare_action_for(
                    key_name.as_str(),
                    mods.contains(gdk::ModifierType::CONTROL_MASK),
                    mods.contains(gdk::ModifierType::ALT_MASK),
                    mods.contains(gdk::ModifierType::SHIFT_MASK),
                    mods.contains(gdk::ModifierType::SUPER_MASK)
                        || mods.contains(gdk::ModifierType::META_MASK),
                );
                if let Some(action) = action {
                    if s.settings.backdrop.is_visible()
                        || s.brief_editor.backdrop.is_visible()
                        || s.form_modal.is_open()
                        || s.progress.delete_modal.is_open()
                    {
                        return glib::Propagation::Proceed;
                    }
                    if shortcuts::bare_shortcut_allowed(s.focus_kind()) {
                        s.activate_shortcut_action(action);
                        return glib::Propagation::Stop;
                    }
                }
                glib::Propagation::Proceed
            });
        }
        self.window.add_controller(key_ctrl);
        self.wire_board_search();

        // Switch the header status chip to its compact label at narrow widths.
        {
            let weak = Rc::downgrade(self);
            self.window
                .connect_notify_local(Some("width"), move |_, _| {
                    let Some(s) = weak.upgrade() else { return };
                    if s.queue_chip_should_compact() != s.queue_chip_compact.get() {
                        s.render_queue_chip();
                    }
                });
        }

        // Top bar tabs
        for (btn, view) in [
            (&self.tab_board_btn, TopView::Board),
            (&self.tab_progress_btn, TopView::Progress),
            (&self.tab_labs_btn, TopView::Labs),
            (&self.tab_insights_btn, TopView::Insights),
            (&self.tab_research_btn, TopView::Research),
        ] {
            let weak = Rc::downgrade(self);
            btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.set_top_view(view);
                }
            });
        }

        // Main section view toggle
        for (btn, view) in [
            (&self.view_board_btn, MainView::Board),
            (&self.view_ticket_btn, MainView::Ticket),
        ] {
            let weak = Rc::downgrade(self);
            btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.set_main_view(view);
                }
            });
        }

        // Queue popover refreshes on open (background polls skip it while closed).
        {
            let weak = Rc::downgrade(self);
            self.queue_popover.connect_show(move |_| {
                let Some(s) = weak.upgrade() else { return };
                *s.last_queue_popover_key.borrow_mut() = None;
                let (summary, usage) = {
                    let st = s.state.borrow();
                    (Self::effective_queue_summary(&st), st.usage.clone())
                };
                s.render_queue_popover(summary.as_ref(), usage.as_ref());
            });
        }

        // Settings button + overlay controls
        {
            let weak = Rc::downgrade(self);
            self.settings_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.show_settings();
                }
            });
        }
        for (tab, btn) in &self.settings.tab_buttons {
            let btn = btn.clone();
            let tab = *tab;
            let weak = Rc::downgrade(self);
            btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.settings.show_tab(tab, true);
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.settings.close_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.hide_settings();
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.form_modal.cancel_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.form_modal.close();
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.form_modal.submit_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.submit_form_modal();
                }
            });
        }

        let apply_settings = {
            let weak = Rc::downgrade(self);
            move || {
                let Some(s) = weak.upgrade() else { return };
                let raw = s.settings.server_entry.text().to_string();
                match normalize_server_url(&raw) {
                    Ok(url) => {
                        s.settings.error_label.set_visible(false);
                        s.hide_settings();
                        s.connect_to_server(url, true);
                    }
                    Err(msg) => {
                        s.settings.error_label.set_text(&msg);
                        s.settings.error_label.set_visible(true);
                    }
                }
            }
        };
        {
            let f = apply_settings.clone();
            self.settings.save_btn.connect_clicked(move |_| f());
        }
        self.settings
            .server_entry
            .connect_activate(move |_| apply_settings());

        // Setup connect button + Enter key
        let trigger_setup = {
            let weak = Rc::downgrade(self);
            let entry = setup.entry.clone();
            let err_lbl = setup.error_label.clone();
            move || {
                let raw = entry.text().to_string();
                match normalize_server_url(&raw) {
                    Ok(url) => {
                        err_lbl.set_visible(false);
                        if let Some(s) = weak.upgrade() {
                            s.connect_to_server(url, true);
                        }
                    }
                    Err(e) => {
                        err_lbl.set_text(&e);
                        err_lbl.set_visible(true);
                    }
                }
            }
        };
        {
            let f = trigger_setup.clone();
            setup.connect_btn.connect_clicked(move |_| f());
        }
        setup.entry.connect_activate(move |_| trigger_setup());

        // Director fullscreen / restore and fold / unfold
        {
            let weak = Rc::downgrade(self);
            self.director.fullscreen_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    let fullscreen = s.state.borrow().director_fullscreen;
                    s.set_director_fullscreen(!fullscreen);
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.director.hide_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.set_director_folded(true);
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.director.strip_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.set_director_folded(false);
                }
            });
        }

        // Project filter dropdown (kept in sync with overview filter links)
        {
            let weak = Rc::downgrade(self);
            self.project_filter_dropdown
                .connect_selected_notify(move |dd| {
                    let Some(s) = weak.upgrade() else { return };
                    if *s.updating_filter.borrow() {
                        return;
                    }
                    let idx = dd.selected() as usize;
                    let chosen = s.project_filter_ids.borrow().get(idx).copied().flatten();
                    s.set_project_filter(chosen);
                });
        }

        // Board label and reporter filters.
        {
            let weak = Rc::downgrade(self);
            self.label_filter_dropdown
                .connect_selected_notify(move |dd| {
                    let Some(s) = weak.upgrade() else { return };
                    if *s.updating_filter.borrow() {
                        return;
                    }
                    let idx = dd.selected() as usize;
                    let chosen = s.label_filter_ids.borrow().get(idx).cloned().flatten();
                    s.set_label_filter(chosen);
                });
        }
        {
            let weak = Rc::downgrade(self);
            self.reporter_filter_dropdown
                .connect_selected_notify(move |dd| {
                    let Some(s) = weak.upgrade() else { return };
                    if *s.updating_filter.borrow() {
                        return;
                    }
                    let idx = dd.selected() as usize;
                    let chosen = s.reporter_filter_ids.borrow().get(idx).cloned().flatten();
                    s.set_reporter_filter(chosen);
                });
        }

        // Director harness switch inside driver chip popover
        for (btn, (id, _)) in self
            .director
            .harness_btns
            .iter()
            .zip(director_prefs::DRIVERS)
        {
            let weak = Rc::downgrade(self);
            btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.switch_director_agent(id);
                }
            });
        }

        // Director start / stop buttons
        {
            let weak = Rc::downgrade(self);
            self.director.start_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.start_director();
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.director.stopped_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.start_director();
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.director.stop_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.stop_director();
                }
            });
        }

        // Director | Terminal switch in the dock header
        for (btn, tab) in [
            (&self.director.tab_director_btn, DirectorTab::Director),
            (&self.director.tab_terminal_btn, DirectorTab::Terminal),
        ] {
            let weak = Rc::downgrade(self);
            btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.set_director_tab(tab.clone());
                }
            });
        }

        // Expand the ticket sidebar to the full-width Ticket view.
        {
            let weak = Rc::downgrade(self);
            self.ticket.expand_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.set_main_view(MainView::Ticket);
                }
            });
        }

        // Ticket tab switcher & explicit session start
        for (btn, tab) in [
            (&self.ticket.tab_agent_btn, TicketTab::Agent),
            (&self.ticket.tab_terminal_btn, TicketTab::Terminal),
            (&self.ticket.tab_diff_btn, TicketTab::Diff),
            (&self.ticket.tab_tasks_btn, TicketTab::Tasks),
            (&self.ticket.tab_info_btn, TicketTab::Info),
        ] {
            let weak = Rc::downgrade(self);
            btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.set_ticket_tab(tab);
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.ticket.start_session_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.start_selected_ticket_session();
                }
            });
        }

        for (button, view) in [
            (&self.insights.retry, TopView::Insights),
            (&self.research.retry, TopView::Research),
        ] {
            let weak = Rc::downgrade(self);
            button.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    if view == TopView::Insights {
                        s.refresh_insights();
                    } else {
                        s.refresh_research();
                    }
                }
            });
        }
        // Ask-project-staff handoff from Research.
        {
            let weak = Rc::downgrade(self);
            self.research.send_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.send_research_question(false);
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.research.retry_send_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.send_research_question(true);
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.research.question_entry.connect_activate(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.send_research_question(false);
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.research.question_entry.connect_changed(move |entry| {
                if let Some(s) = weak.upgrade() {
                    s.research_handoff_draft.borrow_mut().text = entry.text().to_string();
                    s.render_research_handoff_controls();
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.research
                .staff_dropdown
                .connect_selected_notify(move |dd| {
                    let Some(s) = weak.upgrade() else { return };
                    if s.updating_research_staff.get() {
                        return;
                    }
                    s.select_research_staff(dd.selected());
                });
        }
        // Insights window selector: 24h / 7d / 30d / 90d
        {
            let weak = Rc::downgrade(self);
            self.insights
                .window_dropdown
                .connect_selected_notify(move |dd| {
                    let Some(s) = weak.upgrade() else { return };
                    let hours = insights_window_hours(dd.selected());
                    let changed = {
                        let mut st = s.state.borrow_mut();
                        if st.insights_hours == hours {
                            false
                        } else {
                            st.insights_hours = hours;
                            true
                        }
                    };
                    if changed {
                        *s.last_rendered_insights.borrow_mut() = None;
                        s.render_insights_page();
                        s.refresh_insights();
                    }
                });
        }

        // Progress scrubber and Prev/Next buttons
        self.wire_progress_compare();
        {
            let weak = Rc::downgrade(self);
            self.progress.scrubber.connect_value_changed(move |sc| {
                let Some(s) = weak.upgrade() else { return };
                if *s.updating_progress_scrubber.borrow() {
                    return;
                }
                let next_idx = sc.value().round().max(0.0) as usize;
                let changed = {
                    let mut st = s.state.borrow_mut();
                    if st.progress_selected_version == Some(next_idx) {
                        false
                    } else {
                        st.progress_selected_version = Some(next_idx);
                        true
                    }
                };
                if changed {
                    s.render_progress_page();
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.progress.prev_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.step_progress_version(-1);
                }
            });
        }
        {
            let weak = Rc::downgrade(self);
            self.progress.next_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.step_progress_version(1);
                }
            });
        }

        // Labs Render button
        {
            let weak = Rc::downgrade(self);
            self.labs.render_btn.connect_clicked(move |_| {
                if let Some(s) = weak.upgrade() {
                    s.trigger_active_lab_render();
                }
            });
        }
    }

    fn wire_board_search(self: &Rc<Self>) {
        let weak = Rc::downgrade(self);
        self.board_search_entry.connect_changed(move |_| {
            if let Some(s) = weak.upgrade() {
                s.render_tickets_list();
            }
        });

        let escape = gtk4::EventControllerKey::new();
        escape.set_propagation_phase(gtk4::PropagationPhase::Capture);
        let weak = Rc::downgrade(self);
        escape.connect_key_pressed(move |_, key, _, _| {
            if key == gdk::Key::Escape {
                if let Some(s) = weak.upgrade() {
                    s.board_search_entry.set_text("");
                    s.view_board_btn.grab_focus();
                    return glib::Propagation::Stop;
                }
            }
            glib::Propagation::Proceed
        });
        self.board_search_entry.add_controller(escape);

        let Some(trigger) = shortcuts::action_by_id("board.search").and_then(|shortcut| {
            gtk4::ShortcutTrigger::parse_string(&shortcut.binding.gtk_accel())
        }) else {
            eprintln!("Invalid or missing board.search shortcut");
            return;
        };
        // Unlike a global accelerator, this must let VTE and editable widgets
        // receive Ctrl+F unchanged if they own keyboard focus.
        let ctrl = gtk4::ShortcutController::new();
        ctrl.set_propagation_phase(gtk4::PropagationPhase::Capture);
        let weak = Rc::downgrade(self);
        let action = gtk4::CallbackAction::new(move |_, _| {
            if let Some(s) = weak.upgrade() {
                if s.board_search_entry.is_mapped()
                    && s.focus_kind() == shortcuts::FocusKind::Other
                    && !s.settings.backdrop.is_visible()
                    && !s.brief_editor_open()
                    && !s.form_modal.is_open()
                    && !s.progress.delete_modal.is_open()
                    && s.board_search_entry.grab_focus()
                {
                    return glib::Propagation::Stop;
                }
            }
            glib::Propagation::Proceed
        });
        ctrl.add_shortcut(gtk4::Shortcut::new(Some(trigger), Some(action)));
        self.window.add_controller(ctrl);
    }

    pub(super) fn focus_kind(&self) -> shortcuts::FocusKind {
        let focus = gtk4::prelude::GtkWindowExt::focus(&self.window);
        let in_terminal = focus
            .as_ref()
            .is_some_and(|widget| self.focus_is_in_terminal(widget));
        let in_text_input = focus.as_ref().is_some_and(Self::widget_is_text_input);
        shortcuts::classify_focus(in_terminal, in_text_input)
    }

    fn focus_is_in_terminal(&self, focus: &gtk4::Widget) -> bool {
        focus.is_ancestor(self.ticket.terminal.widget())
            || focus.is_ancestor(self.ticket.shell.widget())
            || focus.is_ancestor(self.director.terminal.widget())
            || focus.is_ancestor(self.director.shell.widget())
            || self
                .director
                .staff_tabs
                .borrow()
                .iter()
                .any(|pane| focus.is_ancestor(pane.terminal.widget()))
    }

    fn widget_is_text_input(widget: &gtk4::Widget) -> bool {
        let mut current = Some(widget.clone());
        while let Some(widget) = current {
            if widget.dynamic_cast_ref::<gtk4::Entry>().is_some()
                || widget.dynamic_cast_ref::<gtk4::TextView>().is_some()
                || widget.dynamic_cast_ref::<gtk4::SpinButton>().is_some()
                || widget.dynamic_cast_ref::<gtk4::Text>().is_some()
                || widget.dynamic_cast_ref::<gtk4::SearchEntry>().is_some()
            {
                return true;
            }
            current = widget.parent();
        }
        false
    }

    fn activate_shortcut_action(self: &Rc<Self>, id: &str) {
        let Some(shortcut) = shortcuts::action_by_id(id) else {
            return;
        };
        let Some(action) = shortcut.action else {
            return;
        };
        let qualified = format!("win.{action}");
        let _ = gtk4::prelude::WidgetExt::activate_action(&self.window, &qualified, None);
    }

    fn cycle_ticket_tab(self: &Rc<Self>, delta: i32) {
        let Some(next) = ({
            let st = self.state.borrow();
            st.selected_ticket
                .is_some()
                .then(|| st.ticket_tab.stepped(delta))
        }) else {
            return;
        };
        self.set_ticket_tab(next);
    }

    pub(super) fn set_ticket_tab(self: &Rc<Self>, tab: TicketTab) {
        self.state.borrow_mut().ticket_tab = tab;
        self.sync_ticket_view(matches!(tab, TicketTab::Agent | TicketTab::Terminal));
        self.fetch_active_ticket_tab_data();
    }
}
