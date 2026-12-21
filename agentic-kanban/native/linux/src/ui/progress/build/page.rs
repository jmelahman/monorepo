use crate::ui::confirm_modal::build_confirm_modal;
use crate::ui::progress_compare::{self, CompareDraw, CompareMode};
use crate::ui::research::RESEARCH_SIDEBAR_WIDTH;
use gtk4::prelude::*;
use std::cell::{Cell, RefCell};
use std::rc::Rc;

use super::super::layout::{PreviewFrame, PreviewPair};
use super::super::selection::Selection;
use super::super::{PairCache, ProgressWidgets, DEFAULT_THUMB_ZOOM, THUMB_ZOOM_STEPS};
use super::{
    build_empty_state, compare_tag, labeled_scale, screen_header, scroll_page, segmented,
    version_dropdown,
};

pub fn build_progress_page() -> ProgressWidgets {
    let root = gtk4::Stack::builder()
        .transition_type(gtk4::StackTransitionType::None)
        .hhomogeneous(false)
        .vhomogeneous(false)
        .hexpand(true)
        .vexpand(true)
        .css_classes(["pane-progress"])
        .build();

    // Overview: every camera's preview pair at once.
    let grid_content = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(16)
        .hexpand(true)
        .vexpand(true)
        .css_classes(["progress-content"])
        .build();
    let grid_title = gtk4::Label::builder()
        .label("Progress")
        .css_classes(["screen-title"])
        .halign(gtk4::Align::Start)
        .build();
    let grid_header = screen_header(&grid_title);
    let grid_spacer = gtk4::Box::builder().hexpand(true).build();
    let grid_count_label = gtk4::Label::builder()
        .label("")
        .css_classes(["mono", "text-dim"])
        .build();
    grid_header.append(&grid_spacer);
    grid_header.append(&grid_count_label);

    let pairs_box = gtk4::Grid::builder()
        .column_spacing(16)
        .row_spacing(16)
        .column_homogeneous(true)
        .row_homogeneous(false)
        .hexpand(true)
        .halign(gtk4::Align::Fill)
        .valign(gtk4::Align::Start)
        .build();

    grid_content.append(&grid_header);
    grid_content.append(&pairs_box);

    // Detail: one camera large, with its whole timeline.
    let content = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(16)
        .hexpand(true)
        .vexpand(true)
        .css_classes(["progress-content"])
        .build();

    let title_label = gtk4::Label::builder()
        .label("Progress")
        .css_classes(["screen-title"])
        .halign(gtk4::Align::Start)
        .build();
    let header_row = screen_header(&title_label);
    let back_btn = gtk4::Button::builder()
        .label("← All cameras")
        .css_classes(["studio-btn", "progress-back-btn"])
        .tooltip_text("All cameras (Esc or Backspace)")
        .valign(gtk4::Align::Center)
        .build();
    header_row.prepend(&back_btn);

    // Stage row: fitted main still on top, metadata + prev/next below
    let stage_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(16)
        .hexpand(true)
        .vexpand(true)
        .build();

    let (stage, stage_overlay, stage_picture) = PreviewFrame::new(DEFAULT_THUMB_ZOOM);
    stage.set_fit(true);
    stage.set_vexpand(true);
    stage.follow_picture_ratio(&stage_picture);

    let check_slot = || {
        gtk4::Box::builder()
            .halign(gtk4::Align::End)
            .valign(gtk4::Align::Start)
            .build()
    };
    let stage_check = check_slot();
    stage_overlay.add_overlay(&stage_check);

    let stage_empty_label = gtk4::Label::builder()
        .label("Loading still…")
        .css_classes(["mono", "text-dim"])
        .halign(gtk4::Align::Center)
        .valign(gtk4::Align::Center)
        .build();

    let stage_badge = gtk4::Label::builder()
        .label("")
        .css_classes(["image-caption-overlay", "mono"])
        .halign(gtk4::Align::Fill)
        .valign(gtk4::Align::End)
        .xalign(0.0)
        .build();

    stage_overlay.add_overlay(&stage_empty_label);
    stage_overlay.add_overlay(&stage_badge);
    stage_overlay.set_tooltip_text(Some(
        "Click the left or right side for the previous or next version (or ← →)",
    ));

    // Stacked: A and B each letterboxed in their own box.
    let side_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(10)
        .hexpand(true)
        .build();
    let (side_a, side_a_overlay, side_a_picture) = PreviewFrame::new(DEFAULT_THUMB_ZOOM);
    let (side_b, side_b_overlay, side_b_picture) = PreviewFrame::new(DEFAULT_THUMB_ZOOM);
    side_a.follow_picture_ratio(&side_a_picture);
    side_b.follow_picture_ratio(&side_b_picture);
    let side_a_tag = compare_tag(gtk4::Align::Start);
    let side_b_tag = compare_tag(gtk4::Align::Start);
    side_a_overlay.add_overlay(&side_a_tag);
    side_b_overlay.add_overlay(&side_b_tag);
    let side_a_check = check_slot();
    let side_b_check = check_slot();
    side_a_overlay.add_overlay(&side_a_check);
    side_b_overlay.add_overlay(&side_b_check);
    side_row.append(&side_a);
    side_row.append(&side_b);

    // Wipe and Difference: one box, drawn with cairo from the computed pair.
    let (overlay_preview, overlay_box, overlay_picture) = PreviewFrame::new(DEFAULT_THUMB_ZOOM);
    overlay_picture.set_visible(false);
    let overlay_area = gtk4::DrawingArea::builder()
        .hexpand(true)
        .vexpand(true)
        .build();
    let compare_draw = Rc::new(RefCell::new(CompareDraw::default()));
    {
        let state = compare_draw.clone();
        overlay_area.set_draw_func(move |_, cr, w, h| progress_compare::draw(&state, cr, w, h));
    }
    let overlay_status = gtk4::Label::builder()
        .label("Computing difference…")
        .css_classes(["mono", "text-dim"])
        .halign(gtk4::Align::Center)
        .valign(gtk4::Align::Center)
        .build();
    let overlay_a_tag = compare_tag(gtk4::Align::Start);
    let overlay_b_tag = compare_tag(gtk4::Align::End);
    let overlay_checks = gtk4::Box::builder()
        .halign(gtk4::Align::Start)
        .valign(gtk4::Align::End)
        .margin_start(4)
        .margin_bottom(4)
        .build();
    let overlay_a_check = check_slot();
    let overlay_b_check = check_slot();
    overlay_checks.append(&overlay_a_check);
    overlay_checks.append(&overlay_b_check);
    overlay_box.add_overlay(&overlay_checks);
    let overlay_info = gtk4::Label::builder()
        .css_classes(["progress-compare-tag", "mono"])
        .halign(gtk4::Align::End)
        .valign(gtk4::Align::End)
        .margin_end(8)
        .margin_bottom(8)
        .build();
    overlay_box.add_overlay(&overlay_area);
    overlay_box.add_overlay(&overlay_status);
    overlay_box.add_overlay(&overlay_a_tag);
    overlay_box.add_overlay(&overlay_b_tag);
    overlay_box.add_overlay(&overlay_info);
    for tag in [&overlay_a_tag, &overlay_b_tag, &overlay_info] {
        tag.set_can_target(false);
    }
    overlay_status.set_can_target(false);

    let stage_stack = gtk4::Stack::builder()
        .transition_type(gtk4::StackTransitionType::None)
        .hhomogeneous(false)
        .vhomogeneous(false)
        .hexpand(true)
        .vexpand(true)
        .build();
    stage_stack.add_named(&stage, Some("single"));
    stage_stack.add_named(&side_row, Some("stacked"));
    stage_stack.add_named(&overlay_preview, Some("overlay"));

    let meta_col = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(8)
        .valign(gtk4::Align::Start)
        .hexpand(true)
        .css_classes(["progress-meta-col"])
        .build();

    let meta_version_label = gtk4::Label::builder()
        .label("")
        .css_classes(["mono", "text-secondary"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .build();

    let meta_title_label = gtk4::Label::builder()
        .label("")
        .css_classes(["progress-meta-title"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .build();

    let meta_date_label = gtk4::Label::builder()
        .label("")
        .css_classes(["mono", "text-dim"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .build();

    let meta_slug_label = gtk4::Label::builder()
        .label("")
        .css_classes(["mono-tag"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .build();

    let nav_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(8)
        .margin_top(12)
        .build();
    let prev_btn = gtk4::Button::builder()
        .label("← Prev")
        .css_classes(["studio-btn"])
        .build();
    let next_btn = gtk4::Button::builder()
        .label("Next →")
        .css_classes(["studio-btn"])
        .build();
    nav_row.append(&prev_btn);
    nav_row.append(&next_btn);
    meta_col.append(&meta_version_label);
    meta_col.append(&meta_title_label);
    meta_col.append(&meta_date_label);
    meta_col.append(&meta_slug_label);
    meta_col.append(&nav_row);
    let hint_label = gtk4::Label::builder()
        .label("")
        .css_classes(["mono", "text-dim", "progress-hint"])
        .halign(gtk4::Align::Start)
        .xalign(0.0)
        .wrap(true)
        .max_width_chars(36)
        .build();
    meta_col.append(&hint_label);

    stage_row.append(&stage_stack);
    stage_row.append(&meta_col);

    // Version scrubber row
    let scrubber_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(12)
        .valign(gtk4::Align::Center)
        .css_classes(["progress-scrubber-row"])
        .build();

    let scrubber_label = gtk4::Label::builder()
        .label("TIMELINE")
        .css_classes(["mono-tag"])
        .build();

    let scrubber = gtk4::Scale::with_range(gtk4::Orientation::Horizontal, 0.0, 1.0, 1.0);
    scrubber.set_draw_value(false);
    scrubber.set_hexpand(true);
    scrubber.set_round_digits(0);
    scrubber.add_css_class("studio-scale");

    let scrubber_count_label = gtk4::Label::builder()
        .label("1 / 1")
        .css_classes(["mono", "text-dim"])
        .build();

    scrubber_row.append(&scrubber_label);
    scrubber_row.append(&scrubber);
    scrubber_row.append(&scrubber_count_label);

    // Filmstrip: every version in one scrollable row.
    let thumbs_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(10)
        .halign(gtk4::Align::Start)
        .valign(gtk4::Align::Start)
        .build();
    let thumbs_scroll = gtk4::ScrolledWindow::builder()
        .hexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::Automatic)
        .vscrollbar_policy(gtk4::PolicyType::Never)
        .propagate_natural_height(true)
        .child(&thumbs_box)
        .css_classes(["progress-filmstrip"])
        .build();

    // Compare toolbar: mode, then A/B pickers and the mode's own controls.
    let mode_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(12)
        .valign(gtk4::Align::Center)
        .build();
    let (mode_seg, mode_toggle_btns) = segmented(&CompareMode::ALL.map(CompareMode::label));
    let mode_btns: Vec<(CompareMode, gtk4::ToggleButton)> =
        CompareMode::ALL.into_iter().zip(mode_toggle_btns).collect();
    let compare_controls = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(6)
        .valign(gtk4::Align::Center)
        .build();
    let (a_dropdown, a_model) = version_dropdown();
    let (b_dropdown, b_model) = version_dropdown();
    let swap_btn = gtk4::Button::builder()
        .label("⇄")
        .tooltip_text("Swap A and B")
        .css_classes(["studio-btn"])
        .build();
    let tag = |text: &str| {
        gtk4::Label::builder()
            .label(text)
            .css_classes(["mono", "text-dim"])
            .build()
    };
    compare_controls.append(&tag("A"));
    compare_controls.append(&a_dropdown);
    compare_controls.append(&swap_btn);
    compare_controls.append(&tag("B"));
    compare_controls.append(&b_dropdown);
    let diff_controls = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(12)
        .valign(gtk4::Align::Center)
        .build();
    let (style_seg, style_btns) = segmented(&["Delta", "Tint over B"]);
    let delta_btn = style_btns[0].clone();
    let tint_btn = style_btns[1].clone();
    delta_btn.set_active(true);
    let (gain_row, gain_scale) = labeled_scale("Amplify", 1.0, 16.0, 4.0, 120);
    diff_controls.append(&style_seg);
    diff_controls.append(&gain_row);
    let (wipe_controls, wipe_scale) = labeled_scale("Wipe", 0.0, 100.0, 50.0, 160);
    mode_row.append(&mode_seg);
    mode_row.append(&compare_controls);
    mode_row.append(&diff_controls);
    mode_row.append(&wipe_controls);

    content.append(&header_row);
    content.append(&mode_row);
    content.append(&stage_row);
    content.append(&scrubber_row);
    content.append(&thumbs_scroll);

    // Sidebar: "All cameras", then one row per camera, like Research's.
    let sidebar = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(0)
        .width_request(RESEARCH_SIDEBAR_WIDTH)
        .hexpand(false)
        .vexpand(true)
        .css_classes(["pane-overview", "research-sidebar"])
        .build();
    let sidebar_header = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .height_request(44)
        .css_classes(["pane-header", "research-sidebar-header"])
        .build();
    sidebar_header.append(
        &gtk4::Label::builder()
            .label("CAMERAS")
            .css_classes(["section-label"])
            .halign(gtk4::Align::Start)
            .valign(gtk4::Align::Center)
            .build(),
    );
    let camera_list_box = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .spacing(0)
        .margin_top(8)
        .margin_bottom(16)
        .css_classes(["research-list"])
        .build();
    let list_scroll = gtk4::ScrolledWindow::builder()
        .vexpand(true)
        .hscrollbar_policy(gtk4::PolicyType::Never)
        .vscrollbar_policy(gtk4::PolicyType::Automatic)
        .min_content_height(0)
        .child(&camera_list_box)
        .build();
    let zoom_row = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(6)
        .css_classes(["progress-zoom-row"])
        .build();
    let zoom_controls = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(6)
        .valign(gtk4::Align::Center)
        .build();
    let zoom_btn = |label: &str, tip: &str, name: &str| {
        let b = gtk4::Button::builder()
            .label(label)
            .tooltip_text(tip)
            .valign(gtk4::Align::Center)
            .css_classes(["studio-btn", "progress-zoom-btn"])
            .build();
        b.update_property(&[gtk4::accessible::Property::Label(name)]);
        b
    };
    let zoom_out_btn = zoom_btn("−", "Smaller previews (−)", "Smaller previews");
    let zoom_in_btn = zoom_btn("+", "Larger previews (+)", "Larger previews");
    let zoom_scale = gtk4::Scale::with_range(
        gtk4::Orientation::Horizontal,
        0.0,
        f64::from(THUMB_ZOOM_STEPS - 1),
        1.0,
    );
    zoom_scale.set_draw_value(false);
    zoom_scale.set_round_digits(0);
    zoom_scale.set_width_request(112);
    for step in 0..THUMB_ZOOM_STEPS {
        zoom_scale.add_mark(f64::from(step), gtk4::PositionType::Bottom, None);
    }
    zoom_scale.set_value(f64::from(DEFAULT_THUMB_ZOOM));
    zoom_scale.set_tooltip_text(Some("Preview scale (Ctrl+scroll, + / −, Ctrl+0 resets)"));
    zoom_scale.update_property(&[gtk4::accessible::Property::Label("Preview scale")]);
    zoom_controls.append(
        &gtk4::Label::builder()
            .label("Preview scale")
            .css_classes(["mono", "text-dim"])
            .build(),
    );
    zoom_controls.append(&zoom_out_btn);
    zoom_controls.append(&zoom_scale);
    zoom_controls.append(&zoom_in_btn);
    zoom_row.append(&zoom_controls);
    zoom_row.append(&gtk4::Box::builder().hexpand(true).build());
    let select_btn = gtk4::ToggleButton::builder()
        .label("Select")
        .css_classes(["studio-btn"])
        .build();
    let cancel_select_btn = gtk4::Button::builder()
        .label("Cancel")
        .css_classes(["studio-btn"])
        .visible(false)
        .build();
    let delete_btn = gtk4::Button::builder()
        .label("Delete 0")
        .css_classes(["studio-btn", "studio-btn-danger-outline"])
        .visible(false)
        .build();
    zoom_row.append(&select_btn);
    zoom_row.append(&cancel_select_btn);
    zoom_row.append(&delete_btn);
    sidebar.append(&sidebar_header);
    sidebar.append(&list_scroll);

    let view_stack = gtk4::Stack::builder()
        .transition_type(gtk4::StackTransitionType::None)
        .hhomogeneous(false)
        .vhomogeneous(false)
        .hexpand(true)
        .vexpand(true)
        .build();
    view_stack.add_named(&scroll_page(&grid_content), Some("grid"));
    view_stack.add_named(&scroll_page(&content), Some("detail"));

    let split = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Horizontal)
        .spacing(0)
        .hexpand(true)
        .vexpand(true)
        .build();
    split.append(&sidebar);
    let preview_pane = gtk4::Box::builder()
        .orientation(gtk4::Orientation::Vertical)
        .hexpand(true)
        .build();
    preview_pane.append(&zoom_row);
    preview_pane.append(&view_stack);
    split.append(&preview_pane);

    root.add_named(&build_empty_state(), Some("empty"));
    root.add_named(&split, Some("content"));
    root.set_visible_child_name("empty");

    ProgressWidgets {
        root,
        view_stack,
        camera_list_box,
        grid_count_label,
        pairs_box,
        title_label,
        back_btn,
        last_camera: RefCell::new(None),
        stage_picture,
        stage_badge,
        stage_empty_label,
        meta_version_label,
        meta_title_label,
        meta_date_label,
        meta_slug_label,
        prev_btn,
        next_btn,
        select_btn,
        cancel_select_btn,
        delete_btn,
        selection: Selection::default(),
        deleting: Cell::new(false),
        stage_check,
        side_a_check,
        side_b_check,
        overlay_a_check,
        overlay_b_check,
        delete_modal: build_confirm_modal(),
        pending_delete: RefCell::default(),
        scrubber_row,
        scrubber,
        scrubber_count_label,
        thumbs_scroll,
        thumbs_box,
        zoom_row,
        zoom_controls,
        zoom: Cell::new(DEFAULT_THUMB_ZOOM),
        zoom_scale,
        zoom_out_btn,
        zoom_in_btn,
        updating_zoom: Cell::new(false),
        grid_previews: RefCell::new(Vec::new()),
        grid_cards: RefCell::new(Vec::new()),
        grid_cols: Cell::new(0),
        grid_attached: Cell::new(false),
        stage_preview: stage,
        compare_previews: PreviewPair {
            row: side_row,
            frames: vec![side_a, side_b],
        },
        overlay_preview,
        mode_row,
        mode_btns,
        compare_controls,
        a_dropdown,
        a_model,
        b_dropdown,
        b_model,
        swap_btn,
        diff_controls,
        delta_btn,
        tint_btn,
        gain_scale,
        wipe_controls,
        wipe_scale,
        stage_stack,
        stage_overlay,
        side_a_picture,
        side_b_picture,
        side_a_tag,
        side_b_tag,
        overlay_area,
        overlay_status,
        overlay_a_tag,
        overlay_b_tag,
        overlay_info,
        hint_label,
        compare_draw,
        compare_cache: RefCell::new(PairCache::default()),
        compare_mode: Cell::new(CompareMode::Single),
        compare_a: Cell::new(None),
        compare_labels: RefCell::new(Vec::new()),
        updating_compare: Cell::new(false),
    }
}
