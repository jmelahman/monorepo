use serde::Deserialize;

use super::format_tokens;

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct UsageTotals {
    pub input_tokens: i64,
    pub cache_read_tokens: i64,
    pub cache_write_tokens: i64,
    pub output_tokens: i64,
    pub cost_usd: Option<f64>,
    pub unpriced_tokens: i64,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct ModelUsage {
    pub model: String,
    #[serde(flatten)]
    pub totals: UsageTotals,
}

#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct UsageSplit {
    pub models: Vec<ModelUsage>,
    #[serde(flatten)]
    pub totals: UsageTotals,
}

/// The body of `GET /api/tickets/{id}/usage`.
#[derive(Debug, Clone, Default, Deserialize, PartialEq)]
#[serde(default)]
pub struct TicketUsage {
    pub known: String,
    pub note: String,
    pub running: bool,
    pub backfilled: bool,
    pub total: UsageTotals,
    pub work: UsageSplit,
    pub reviews: UsageSplit,
    pub prices_checked: String,
}

/// The cost comes first: a narrow ticket pane cuts off the last columns.
pub const USAGE_COLUMNS: [&str; 5] = [
    "Est. cost",
    "New input",
    "Cache read",
    "Cache written",
    "Output",
];

/// One line of the Info tab's table. The web app says the same:
/// `web/src/components/studio/ticketUsage.ts`.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct UsageRow {
    pub label: String,
    /// A total, or one model's part of the total above it.
    pub total: bool,
    /// Cost, new input, cache reads, cache writes and output.
    pub cells: [String; 5],
}

pub fn dollars(usd: f64) -> String {
    if usd > 0.0 && usd < 0.01 {
        format!("${usd:.4}")
    } else {
        format!("${usd:.2}")
    }
}

/// `partial` says that some tokens are not on record.
pub fn cost_text(t: &UsageTotals, partial: bool) -> String {
    match t.cost_usd {
        None => "no list price".into(),
        Some(usd) if partial || t.unpriced_tokens > 0 => format!("at least {}", dollars(usd)),
        Some(usd) => dollars(usd),
    }
}

fn row(label: &str, total: bool, t: &UsageTotals, partial: bool) -> UsageRow {
    UsageRow {
        label: label.into(),
        total,
        cells: [
            cost_text(t, partial),
            format_tokens(t.input_tokens),
            format_tokens(t.cache_read_tokens),
            format_tokens(t.cache_write_tokens),
            format_tokens(t.output_tokens),
        ],
    }
}

impl TicketUsage {
    pub fn rows(&self) -> Vec<UsageRow> {
        if self.known == "unknown" {
            return Vec::new();
        }
        let mut rows = vec![row(
            "Whole ticket",
            true,
            &self.total,
            self.known == "partial",
        )];
        for (label, split) in [("Work", &self.work), ("Automatic reviews", &self.reviews)] {
            if split.models.is_empty() {
                continue;
            }
            rows.push(row(label, true, &split.totals, false));
            for m in &split.models {
                let name = if m.model.is_empty() {
                    "unknown model"
                } else {
                    &m.model
                };
                rows.push(row(name, false, &m.totals, false));
            }
        }
        rows
    }

    /// The lines under the table: what is missing, and what the cost means.
    pub fn notes(&self) -> Vec<String> {
        let mut notes = Vec::new();
        if !self.note.is_empty() {
            notes.push(self.note.clone());
        }
        if self.known == "unknown" {
            return notes;
        }
        if self.running {
            notes.push("A worker is still running. Its tokens are added when a turn ends.".into());
        }
        if self.backfilled {
            notes.push("Some of this was filled in later from the harnesses' own logs.".into());
        }
        notes.push(format!(
            "Costs are estimates at public API list prices of {}, not what you pay.",
            self.prices_checked
        ));
        notes
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    // The web has the same cases in web/tests/unit/ticketUsage.test.ts.
    #[test]
    fn rows_keep_reviews_apart_and_never_price_a_model_without_a_price() {
        let u: TicketUsage = serde_json::from_str(
            r#"{"known":"full","note":"","attempts":2,"prices_checked":"2026-12-22",
            "total":{"input_tokens":1500,"output_tokens":40,"cost_usd":6.2,"unpriced_tokens":40},
            "work":{"input_tokens":1500,"cache_read_tokens":2000000,"cost_usd":6.2,"models":[
              {"model":"claude-opus-5-6","input_tokens":1500,"cache_read_tokens":2000000,"cost_usd":6.2}]},
            "reviews":{"output_tokens":40,"unpriced_tokens":40,"cost_usd":null,"models":[
              {"model":"","output_tokens":40,"unpriced_tokens":40,"cost_usd":null}]}}"#,
        )
        .unwrap();
        let rows = u.rows();
        let got: Vec<_> = rows
            .iter()
            .map(|r| (r.label.as_str(), r.total, r.cells[0].as_str()))
            .collect();
        assert_eq!(
            got,
            [
                ("Whole ticket", true, "at least $6.20"),
                ("Work", true, "$6.20"),
                ("claude-opus-5-6", false, "$6.20"),
                ("Automatic reviews", true, "no list price"),
                ("unknown model", false, "no list price"),
            ]
        );
        assert_eq!(rows[2].cells[1..], ["1.5k", "2.0M", "0", "0"]);
    }

    #[test]
    fn a_partly_known_ticket_costs_at_least_its_figure() {
        let total = UsageTotals {
            cost_usd: Some(0.004),
            ..UsageTotals::default()
        };
        assert_eq!(cost_text(&total, false), "$0.0040");
        let u = TicketUsage {
            known: "partial".into(),
            note: "Partly known.".into(),
            total,
            ..TicketUsage::default()
        };
        assert_eq!(u.rows()[0].cells[0], "at least $0.0040");
        assert_eq!(u.notes()[0], "Partly known.");
        assert!(u.notes().last().unwrap().contains("not what you pay"));
    }

    #[test]
    fn an_unknown_ticket_has_no_figures() {
        let u = TicketUsage {
            known: "unknown".into(),
            note: "The logs are gone.".into(),
            ..TicketUsage::default()
        };
        assert!(u.rows().is_empty());
        assert_eq!(u.notes(), ["The logs are gone."]);
    }
}
