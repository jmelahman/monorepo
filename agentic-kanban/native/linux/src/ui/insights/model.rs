use super::formatting::{
    distribution_text, format_tokens_per_landed_ticket, join_models, model_duration,
};
use super::sections::{metric_row, section_card};
use crate::api::{format_human_duration, InsightsResponse, ModelComparison};
use crate::ui::widgets::studio_dropdown;
use crate::ui::{clear_box, StudioWindow, TopView};
use gtk4::prelude::*;
use std::collections::BTreeSet;
use std::rc::Rc;

impl StudioWindow {
    pub(super) fn build_model_comparisons(self: &Rc<Self>, resp: &InsightsResponse) -> gtk4::Box {
        let (card, body) = section_card("MODEL EFFICIENCY & TURNAROUND", Some("Landed cohort"));
        let evidence = &resp.model_efficiency;
        let Some(groups) = evidence.comparisons.as_ref() else {
            model_note(&body, "Model comparisons are unavailable on this server.");
            return card;
        };
        model_note(
            &body,
            &format!(
                "{} landed · {} with turns · {} mixed-model (landed or unfinished) · {} unfinished",
                evidence.landed_tickets,
                evidence.tickets_with_turn_evidence,
                evidence.mixed_model_tickets,
                evidence.unfinished_tickets,
            ),
        );
        if groups.is_empty() {
            model_note(&body, "No tickets landed in this window.");
            return card;
        }
        model_note(&body, "Compare only within a project, category and window. Median / p90 (n = measured tickets).");
        model_note(&body, "Waiting is elapsed time not covered by observed activity. Token averages include known usage only.");
        let categories: Vec<_> = groups
            .iter()
            .map(|g| g.task_category.as_str())
            .collect::<BTreeSet<_>>()
            .into_iter()
            .map(str::to_string)
            .collect();
        let mut options = vec!["All categories (shown separately)"];
        options.extend(categories.iter().map(String::as_str));
        let dropdown = studio_dropdown(&options);
        dropdown.set_tooltip_text(Some("Task category"));
        dropdown.update_property(&[gtk4::accessible::Property::Label("Task category")]);
        let selected = self.insights.model_category.borrow().clone();
        dropdown.set_selected(
            categories
                .iter()
                .position(|c| c == &selected)
                .map_or(0, |index| index as u32 + 1),
        );
        body.append(&dropdown);

        let content = gtk4::Box::new(gtk4::Orientation::Vertical, 12);
        body.append(&content);
        let groups = groups.clone();
        let category = self.insights.model_category.clone();
        let weak = Rc::downgrade(self);
        let render = move |dropdown: &gtk4::DropDown| {
            clear_box(&content);
            let filter = dropdown
                .selected()
                .checked_sub(1)
                .and_then(|index| categories.get(index as usize))
                .map(String::as_str);
            *category.borrow_mut() = filter.unwrap_or_default().to_string();
            let Some(s) = weak.upgrade() else { return };
            for group in groups
                .iter()
                .filter(|g| filter.is_none_or(|c| c == g.task_category))
            {
                content.append(&s.model_comparison_card(group));
            }
        };
        render(&dropdown);
        dropdown.connect_selected_notify(render);
        card
    }

    fn model_comparison_card(self: &Rc<Self>, g: &ModelComparison) -> gtk4::Box {
        let project = {
            let st = self.state.borrow();
            st.boards.iter().find(|b| b.id == g.board_id).map_or_else(
                || format!("Board {}", g.board_id),
                |b| crate::protocol::project_label(b, st.director_board.as_ref()),
            )
        };
        let (card, body) = section_card(&format!("{project} / {}", g.task_category), None);
        let driver = if g.mixed_harness {
            "Mixed harnesses"
        } else {
            g.harness.as_deref().unwrap_or("Unknown harness")
        };
        let model = if g.mixed_model {
            "Mixed models"
        } else {
            g.observed_model.as_deref().unwrap_or("Unattributed model")
        };
        let small = if g.small_sample {
            " · Small sample"
        } else {
            ""
        };
        metric_row(
            &body,
            &format!("{driver} · {model}"),
            &format!("{} landed{small}", g.sample_size),
            None,
        );
        model_note(
            &body,
            &format!(
                "{}/{} reviewed · {}/{} reviewer timeouts · {}/{} needed rework",
                g.reviewed_tickets,
                g.sample_size,
                g.reviewer_timeouts,
                g.reviewed_tickets,
                g.changes_requested,
                g.reviewed_tickets,
            ),
        );
        model_note(&body, &format!(
            "{} without turns · {} missing some/all model evidence · {} missing some/all token evidence",
            g.missing_turn_evidence_tickets, g.incomplete_model_tickets, g.incomplete_token_tickets,
        ));
        for (label, d, render) in [
            (
                "Dispatch → landed",
                &g.turnaround_seconds,
                format_human_duration as fn(f64) -> String,
            ),
            ("Active", &g.active_seconds, format_human_duration),
            ("Waiting", &g.waiting_seconds, format_human_duration),
            ("Review rounds", &g.review_rounds, |n| format!("{n}")),
        ] {
            metric_row(&body, label, &distribution_text(d, render), None);
        }
        metric_row(
            &body,
            "Tokens per landed ticket",
            &format_tokens_per_landed_ticket(g.tokens_per_landed_ticket),
            Some(&format!("{}/{} with usage", g.token_tickets, g.sample_size)),
        );

        let expander =
            gtk4::Expander::new(Some(&format!("Supporting tickets ({})", g.sample_size)));
        let weak = Rc::downgrade(self);
        let tickets = g.tickets.clone();
        let board_id = g.board_id;
        expander.connect_expanded_notify(move |expander| {
            if !expander.is_expanded() || expander.child().is_some() {
                return;
            }
            let rows = gtk4::Box::new(gtk4::Orientation::Vertical, 6);
            for ticket in &tickets {
                let slug = ticket.slug.clone();
                let ticket_id = weak.upgrade().and_then(|s| {
                    let st = s.state.borrow();
                    st.board_states.get(&board_id)?.tickets.iter().find(|t| t.slug == slug).map(|t| t.id)
                });
                if let Some(ticket_id) = ticket_id {
                    let link = gtk4::Button::with_label(&slug);
                    link.set_halign(gtk4::Align::Start);
                    let weak = weak.clone();
                    link.connect_clicked(move |_| {
                        if let Some(s) = weak.upgrade() {
                            s.set_top_view(TopView::Board);
                            s.open_ticket(board_id, ticket_id, Some(super::super::TicketTab::Info));
                        }
                    });
                    rows.append(&link);
                } else {
                    model_note(&rows, &slug);
                }
                model_note(&rows, &format!(
                    "{} → {}  |  Wall {} · active {} · waiting {} · rounds {}{}{}",
                    ticket.first_dispatch_at.as_deref().unwrap_or("Dispatch unavailable"),
                    ticket.landed_at, model_duration(ticket.turnaround_seconds), model_duration(ticket.active_seconds),
                    model_duration(ticket.waiting_seconds),
                    ticket.review_rounds.map_or_else(|| "unreviewed".into(), |n| n.to_string()),
                    if ticket.reviewer_timeout { " · Timeout" } else { "" },
                    if ticket.changes_requested { " · Rework" } else { "" },
                ));
                model_note(&rows, &format!(
                    "Requested: {} · Observed: {} · Tokens: {} ({}/{} turns) · {}/{} turns lack model",
                    join_models(&ticket.requested_models), join_models(&ticket.observed_models),
                    ticket.total_tokens.map_or_else(|| "—".into(), |n| n.to_string()),
                    ticket.turns_with_tokens, ticket.turns, ticket.turns_without_model, ticket.turns,
                ));
            }
            expander.set_child(Some(&rows));
        });
        body.append(&expander);
        card
    }
}

fn model_note(body: &gtk4::Box, text: &str) {
    body.append(
        &gtk4::Label::builder()
            .label(text)
            .halign(gtk4::Align::Start)
            .xalign(0.0)
            .wrap(true)
            .selectable(true)
            .css_classes(["mono", "text-dim", "insights-row"])
            .build(),
    );
}
