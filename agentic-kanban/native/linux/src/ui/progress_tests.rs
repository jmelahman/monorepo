#[cfg(test)]
mod progress {
    use crate::api::{attachment_path, ProgressStill};
    use crate::ui::progress::index_after_delete;
    use crate::ui::progress::STILL_FIT;
    use crate::ui::progress::{
        camera_pairs, format_short_date, group_stills_by_caption, sidebar_entries, version_label,
        BoardProgressStill,
    };
    use crate::ui::progress::{
        clamp_thumb_zoom, classify_thumb_visibility, fit_size, flow_layout, grid_card_columns,
        grid_card_width, grid_columns, grid_focus_target, zoom_key_step, GridSlot, ThumbVisibility,
        ZoomKey, GRID_CARD_MIN_WIDTH, GRID_GAP, THUMB_ZOOM_STEPS,
    };
    use crate::ui::progress_actions::{arrow_step, drop_missing_stills, CompareTarget, PairCache};
    use gtk4::gdk;

    #[test]
    fn preview_scale_steps_columns_from_five_to_one() {
        let columns = (0..THUMB_ZOOM_STEPS)
            .map(|step| grid_card_columns(step))
            .collect::<Vec<_>>();
        assert_eq!(columns, [5, 4, 3, 2, 1]);
        assert_eq!(grid_card_columns(THUMB_ZOOM_STEPS - 1), 1);
        // A 1129px preview column: each card is (1129 - gaps) / columns.
        let widths = (0..THUMB_ZOOM_STEPS)
            .map(|step| grid_card_width(1129, step))
            .collect::<Vec<_>>();
        assert_eq!(widths, [213, 270, 365, 556, 1129]);
        assert!(widths.windows(2).all(|pair| pair[1] > pair[0]));
        let fitted = (0..THUMB_ZOOM_STEPS)
            .map(|step| grid_columns(step, 1129))
            .collect::<Vec<_>>();
        assert_eq!(fitted, [5, 4, 3, 2, 1]);
        assert_eq!(grid_columns(THUMB_ZOOM_STEPS - 1, 1129), 1);
        // The 120px minimum makes a narrow window fit fewer columns than asked.
        assert_eq!(grid_columns(0, 400), 3);
        assert_eq!(grid_columns(0, 0), 1);
        assert_eq!(grid_card_width(200, 0), GRID_CARD_MIN_WIDTH);
        assert_eq!(grid_card_width(80, THUMB_ZOOM_STEPS - 1), 80);
        assert_eq!(grid_card_width(0, 0), 0);
        assert_eq!(clamp_thumb_zoom(-1), 0);
        assert_eq!(clamp_thumb_zoom(99), THUMB_ZOOM_STEPS - 1);
    }

    #[test]
    fn overview_grid_reflows_on_resize_and_keeps_few_cards_at_scale_width() {
        // At the largest scale a card fills the single column.
        let (one, total) = flow_layout(1129, THUMB_ZOOM_STEPS - 1, &[120]);
        assert_eq!(
            one,
            [GridSlot {
                x: 0,
                y: 0,
                width: grid_card_width(1129, THUMB_ZOOM_STEPS - 1),
                height: 120,
            }]
        );
        assert_eq!(one[0].width, 1129);
        assert_eq!(total, 120);

        // At the two-column step, three cards: two on the first row, the
        // third below. Each card keeps its own height rather than the row's
        // tallest height.
        let step = 3;
        let (slots, total) = flow_layout(1129, step, &[100, 300, 120]);
        let card = grid_card_width(1129, step);
        assert_eq!(card, 556);
        assert_eq!(
            slots,
            [
                GridSlot {
                    x: 0,
                    y: 0,
                    width: card,
                    height: 100
                },
                GridSlot {
                    x: card + GRID_GAP,
                    y: 0,
                    width: card,
                    height: 300
                },
                GridSlot {
                    x: 0,
                    y: 300 + GRID_GAP,
                    width: card,
                    height: 120
                },
            ]
        );
        assert_eq!(total, 300 + GRID_GAP + 120);
    }

    #[test]
    fn overview_grid_reflows_when_width_changes() {
        let heights = [100, 300, 120];
        let step = 3; // asks for two columns
        let wide = flow_layout(1129, step, &heights);
        let narrow = flow_layout(200, step, &heights);
        assert_eq!(wide.0[1].x, grid_card_width(1129, step) + GRID_GAP);
        // At 200px the 120px minimum allows only one column even though the
        // step asks for two.
        assert_eq!(narrow.0[0].width, GRID_CARD_MIN_WIDTH);
        assert!(narrow.0.iter().all(|slot| slot.x == 0));
        assert_eq!(narrow.0[2].y, 100 + GRID_GAP + 300 + GRID_GAP);
        assert!(narrow.0[0].width < wide.0[0].width);
        assert_eq!(flow_layout(1129, 0, &[]).0, Vec::new());
    }

    #[test]
    fn arrow_keys_move_focus_between_overview_cards() {
        // Three cards in a two-column grid: 0 1 / 2.
        assert_eq!(grid_focus_target(0, 3, 2, gdk::Key::Right), Some(1));
        assert_eq!(grid_focus_target(1, 3, 2, gdk::Key::Left), Some(0));
        assert_eq!(grid_focus_target(0, 3, 2, gdk::Key::Down), Some(2));
        assert_eq!(grid_focus_target(2, 3, 2, gdk::Key::Up), Some(0));
        assert_eq!(grid_focus_target(2, 3, 2, gdk::Key::End), Some(2));
        assert_eq!(grid_focus_target(2, 3, 2, gdk::Key::Home), Some(0));
        // Past an edge there is nowhere to move.
        assert_eq!(grid_focus_target(0, 3, 2, gdk::Key::Left), None);
        assert_eq!(grid_focus_target(1, 3, 2, gdk::Key::Down), None);
        assert_eq!(grid_focus_target(0, 0, 2, gdk::Key::Right), None);
        assert_eq!(grid_focus_target(0, 3, 2, gdk::Key::a), None);
    }

    #[test]
    fn detail_fit_keeps_ratio_and_fits_both_axes() {
        let (w, h) = fit_size(1000, 500, 4.0);
        assert_eq!((w, h), (1000, 250));
        let (w, h) = fit_size(1000, 500, 0.5);
        assert_eq!((w, h), (250, 500));
        assert_eq!(fit_size(0, 500, 2.0), (0, 0));
        assert_eq!(fit_size(1000, 0, 2.0), (0, 0));
        let (w, h) = fit_size(1000, 500, f64::NAN);
        assert!(w > 0 && h > 0);
        assert!((f64::from(w) / f64::from(h) - 16.0 / 9.0).abs() < 0.01);
    }

    #[test]
    fn plus_minus_and_ctrl_zero_zoom_previews() {
        let ctrl = gdk::ModifierType::CONTROL_MASK;
        let shift = gdk::ModifierType::SHIFT_MASK;
        assert_eq!(
            zoom_key_step(gdk::Key::plus, ctrl | shift),
            Some(ZoomKey::By(1))
        );
        assert_eq!(zoom_key_step(gdk::Key::equal, ctrl), Some(ZoomKey::By(1)));
        assert_eq!(zoom_key_step(gdk::Key::minus, ctrl), Some(ZoomKey::By(-1)));
        assert_eq!(zoom_key_step(gdk::Key::_0, ctrl), Some(ZoomKey::Reset));
        assert_eq!(zoom_key_step(gdk::Key::plus, shift), Some(ZoomKey::By(1)));
        assert_eq!(
            zoom_key_step(gdk::Key::minus, gdk::ModifierType::empty()),
            Some(ZoomKey::By(-1))
        );
        assert_eq!(
            zoom_key_step(gdk::Key::_0, gdk::ModifierType::empty()),
            None
        );
        assert_eq!(
            zoom_key_step(gdk::Key::minus, ctrl | gdk::ModifierType::ALT_MASK),
            None
        );
        assert_eq!(zoom_key_step(gdk::Key::a, ctrl), None);
    }

    #[test]
    fn sidebar_selection_change_keeps_the_rows() {
        let stills = vec![
            sample_still(1, "a", "Hero", ""),
            sample_still(1, "b", "Map", ""),
            sample_still(1, "c", "Map", ""),
        ];
        let groups = group_stills_by_caption(&stills);
        let all = sidebar_entries(&groups, None);
        let map = sidebar_entries(&groups, Some("map"));
        assert_ne!(all, map);
        assert!(
            all.same_rows(&map),
            "a new selection must not rebuild the list"
        );
        assert_eq!(map.selection().collect::<Vec<_>>(), [false, false, true]);

        // A new version changes the rows, so the list is rebuilt.
        let mut more = stills.clone();
        more.push(sample_still(1, "d", "Hero", ""));
        let more = sidebar_entries(&group_stills_by_caption(&more), Some("map"));
        assert!(!map.same_rows(&more));
    }

    #[test]
    fn index_after_delete_keeps_a_choice_on_the_same_still() {
        // Five versions, delete index 2 (four left).
        assert_eq!(index_after_delete(None, 2, 4), None);
        assert_eq!(index_after_delete(Some(1), 2, 4), Some(1));
        assert_eq!(index_after_delete(Some(3), 2, 4), Some(2));
        // The deleted one itself falls to its next neighbour...
        assert_eq!(index_after_delete(Some(2), 2, 4), Some(2));
        // ...or to the new last when it was last.
        assert_eq!(index_after_delete(Some(4), 4, 4), Some(3));
        assert_eq!(index_after_delete(Some(0), 0, 0), None);
    }

    fn sample_still(board_id: i64, slug: &str, caption: &str, group: &str) -> BoardProgressStill {
        BoardProgressStill {
            board_id,
            still: ProgressStill {
                slug: slug.to_string(),
                title: format!("Title {slug}"),
                index: 0,
                caption: caption.to_string(),
                group: group.to_string(),
                added: "2026-12-15T20:10:00Z".to_string(),
                width: None,
                height: None,
                hash: String::new(),
                media: String::new(),
            },
        }
    }

    #[test]
    fn bulk_delete_deduplicates_and_orders_indices_high_to_low() {
        use crate::ui::progress::progress_delete_order;
        use std::collections::HashSet;

        let mut a = sample_still(1, "same-ticket", "one camera", "v1");
        a.still.index = 1;
        let mut b = sample_still(1, "same-ticket", "other camera", "v2");
        b.still.index = 4;
        let other = sample_still(2, "same-ticket", "one camera", "v1");
        let selected = HashSet::from([a.clone(), a.clone(), b.clone(), other.clone()]);
        assert_eq!(progress_delete_order(&selected), [b, a, other]);
    }

    /// Clicking anywhere on a preview card toggles its still through the
    /// same `Selection::toggle` the checkbox and card handlers share. The
    /// widget side (checkbox slots, card outlines) is GTK-bound and stays
    /// with the handlers.
    #[test]
    fn selection_toggle_flips_membership_and_accumulates() {
        use crate::ui::progress::Selection;

        let sel = Selection::default();
        sel.active.set(true);
        let a = sample_still(1, "a", "Cam", "v1");
        let b = sample_still(1, "b", "Cam", "v2");

        assert!(sel.toggle(&a), "the first toggle selects");
        assert!(sel.selected.borrow().contains(&a));
        assert!(!sel.toggle(&a), "toggling again deselects");
        assert!(sel.selected.borrow().is_empty());
        sel.toggle(&a);
        sel.toggle(&b);
        assert_eq!(sel.selected.borrow().len(), 2);
        // Distinct stills stay distinct even in the same camera.
        sel.toggle(&a);
        assert_eq!(sel.selected.borrow().len(), 1);
        assert!(sel.selected.borrow().contains(&b));
    }

    #[test]
    fn groups_stills_case_insensitively_and_skips_blank_captions() {
        let stills = vec![
            sample_still(1, "a", "Coast descent", "v1"),
            sample_still(1, "b", "   ", "v1"),
            sample_still(1, "c", "coast descent ", "v2"),
            sample_still(2, "d", "Harbour overlook", "v1"),
        ];
        let groups = group_stills_by_caption(&stills);
        assert_eq!(groups.len(), 2);
        assert_eq!(groups[0].key, "coast descent");
        assert_eq!(groups[0].label, "Coast descent");
        assert_eq!(groups[0].items.len(), 2);
        assert_eq!(groups[1].key, "harbour overlook");
        assert_eq!(groups[1].items.len(), 1);
    }

    #[test]
    fn groups_cameras_newest_first_by_latest_still() {
        let mut old = sample_still(1, "old", "Harbour", "v1");
        old.still.added = "2026-12-10T10:00:00Z".into();
        let mut old_latest = sample_still(1, "old-latest", "Harbour", "v2");
        old_latest.still.added = "2026-12-11T10:00:00Z".into();
        let mut new = sample_still(2, "new", "Coast", "v1");
        new.still.added = "2026-12-12T10:00:00Z".into();
        let groups = group_stills_by_caption(&[old, old_latest, new]);
        assert_eq!(groups.len(), 2);
        assert_eq!(groups[0].label, "Coast");
        assert_eq!(groups[0].items[0].still.slug, "new");
        assert_eq!(groups[1].label, "Harbour");
        assert_eq!(
            groups[1]
                .items
                .iter()
                .map(|i| i.still.slug.as_str())
                .collect::<Vec<_>>(),
            ["old", "old-latest"]
        );
    }

    #[test]
    fn groups_cameras_by_fractional_seconds_within_one_second() {
        let mut early = sample_still(1, "early", "Harbour", "v1");
        early.still.added = "2026-12-12T10:00:00.100Z".into();
        let mut late = sample_still(2, "late", "Coast", "v1");
        late.still.added = "2026-12-12T10:00:00.900Z".into();
        let groups = group_stills_by_caption(&[early, late]);
        assert_eq!(groups.len(), 2);
        assert_eq!(groups[0].label, "Coast");
        assert_eq!(groups[1].label, "Harbour");
    }

    #[test]
    fn drops_stills_whose_file_is_missing() {
        let a = sample_still(1, "a", "Coast", "v1");
        let b = sample_still(1, "b", "Coast", "v2");
        let gone = attachment_path(1, "a", 0);
        let kept = drop_missing_stills(vec![a, b.clone()], |p| p == gone);
        assert_eq!(kept, vec![b]);
    }

    #[test]
    fn version_label_falls_back_to_v_index() {
        let s1 = sample_still(1, "a", "cam", "v12").still;
        assert_eq!(version_label(&s1, 0), "v12");
        let s2 = sample_still(1, "a", "cam", "  ").still;
        assert_eq!(version_label(&s2, 2), "v3");
    }

    #[test]
    fn format_short_date_handles_rfc3339_and_invalid() {
        assert_eq!(format_short_date("2026-12-15T20:10:00Z"), "Dec 15, 2026");
        assert_eq!(format_short_date("2026-01-05"), "Jan 5, 2026");
        assert_eq!(format_short_date("not-a-date"), "");
    }

    #[test]
    fn camera_pairs_put_first_still_before_latest() {
        let stills = vec![
            sample_still(1, "a", "Coast descent", "v1"),
            sample_still(1, "b", "coast descent", "v2"),
            sample_still(1, "c", "Coast descent", "v4"),
            sample_still(2, "d", "Harbour overlook", ""),
        ];
        let pairs = camera_pairs(&group_stills_by_caption(&stills));
        assert_eq!(pairs.len(), 2, "one pair per camera");

        assert_eq!(pairs[0].label, "Coast descent");
        assert_eq!(pairs[0].versions, 3);
        let before = pairs[0].before.as_ref().expect("coast has a before");
        assert_eq!((before.slug.as_str(), before.version.as_str()), ("a", "v1"));
        assert_eq!(
            (
                pairs[0].after.slug.as_str(),
                pairs[0].after.version.as_str()
            ),
            ("c", "v4")
        );

        assert_eq!(pairs[1].versions, 1);
        assert!(pairs[1].before.is_none(), "a lone still has no before");
        assert_eq!(pairs[1].after.slug, "d");
        assert_eq!(pairs[1].after.version, "v1");
    }

    #[test]
    fn sidebar_selects_all_cameras_unless_a_camera_is_open() {
        let stills = vec![
            sample_still(1, "a", "Coast descent", "v1"),
            sample_still(1, "b", "coast descent", "v2"),
            sample_still(2, "d", "Harbour overlook", ""),
        ];
        let groups = group_stills_by_caption(&stills);

        let all = sidebar_entries(&groups, None);
        assert!(all.all_selected);
        assert_eq!(all.cameras.len(), 2);
        assert!(all.cameras.iter().all(|c| !c.selected));
        assert_eq!(all.cameras[0].label, "Coast descent");
        assert_eq!(all.cameras[0].versions, 2);
        assert_eq!(all.cameras[0].latest.slug, "b", "thumbnail is the latest");
        assert_eq!(all.cameras[1].latest.version, "v1");

        let one = sidebar_entries(&groups, Some("harbour overlook"));
        assert!(!one.all_selected);
        assert_eq!(
            one.cameras.iter().map(|c| c.selected).collect::<Vec<_>>(),
            [false, true]
        );

        let gone = sidebar_entries(&groups, Some("missing"));
        assert!(gone.all_selected, "an unknown camera falls back to All");
    }

    #[test]
    fn arrows_move_b_and_shift_arrows_move_a_while_comparing() {
        assert_eq!(
            arrow_step(false, false, false),
            Some((CompareTarget::B, -1))
        );
        assert_eq!(arrow_step(true, false, true), Some((CompareTarget::B, 1)));
        assert_eq!(arrow_step(true, true, true), Some((CompareTarget::A, 1)));
        assert_eq!(arrow_step(true, true, false), None);
    }

    #[test]
    fn pair_cache_keeps_the_most_recent_pairs() {
        let mut cache = PairCache::default();
        assert!(cache.get(&("a".into(), "b".into())).is_none());
        assert!(cache.in_flight.insert(("a".into(), "b".into())));
        assert!(!cache.in_flight.insert(("a".into(), "b".into())));
    }

    #[test]
    fn progress_stills_letterbox_instead_of_cropping() {
        assert_eq!(STILL_FIT, gtk4::ContentFit::Contain);
        let src = concat!(
            include_str!("progress/mod.rs"),
            include_str!("progress/model.rs"),
            include_str!("progress/layout.rs"),
            include_str!("progress/widgets.rs"),
            include_str!("progress/render.rs"),
        );
        let cover = ["ContentFit", "::Cover"].concat();
        assert!(
            !src.contains(&cover),
            "Progress stills must use STILL_FIT; Cover crops before and after differently"
        );
        let builder_fit = [".content_fit(", "gtk4::"].concat();
        assert!(
            !src.contains(&builder_fit),
            "set every Progress still's fit through STILL_FIT"
        );
    }

    #[test]
    fn thumb_visibility_loads_viewport_keeps_margin_and_unloads_offscreen() {
        let vp = 800.0; // prefetch = 200, keep = 600
                        // Unsized viewport never eagerly fetches.
        assert_eq!(
            classify_thumb_visibility(0.0, 100.0, 0.0),
            ThumbVisibility::Unload
        );
        assert_eq!(
            classify_thumb_visibility(0.0, 100.0, f64::NAN),
            ThumbVisibility::Unload
        );
        // Inside viewport and prefetch margin -> Load.
        assert_eq!(
            classify_thumb_visibility(100.0, 200.0, vp),
            ThumbVisibility::Load
        );
        assert_eq!(
            classify_thumb_visibility(950.0, 200.0, vp),
            ThumbVisibility::Load
        );
        assert_eq!(
            classify_thumb_visibility(-300.0, 150.0, vp),
            ThumbVisibility::Load
        );
        // Between prefetch and keep margins -> Keep (no fetch, no unload).
        assert_eq!(
            classify_thumb_visibility(1100.0, 200.0, vp),
            ThumbVisibility::Keep
        );
        assert_eq!(
            classify_thumb_visibility(-600.0, 100.0, vp),
            ThumbVisibility::Keep
        );
        // Beyond keep margin -> Unload (releases texture and cancels queued fetch).
        assert_eq!(
            classify_thumb_visibility(1500.0, 200.0, vp),
            ThumbVisibility::Unload
        );
        assert_eq!(
            classify_thumb_visibility(-1000.0, 200.0, vp),
            ThumbVisibility::Unload
        );
    }
}
