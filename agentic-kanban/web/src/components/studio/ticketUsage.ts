import type { TicketUsage, UsageSplit, UsageTotals } from "@/api/client";
import { formatTokens } from "./shell";

// What the Info tab says about a ticket's tokens. The Linux app says the same:
// native/linux/src/api/ticket_usage.rs.

export type UsageRow = {
  label: string;
  // The total this row belongs to: a model can be in both.
  group: string;
  // A total, or one model's part of the total above it.
  total: boolean;
  // New input, cache reads, cache writes, output.
  tokens: [string, string, string, string];
  cost: string;
};

// The cost comes first: the sidebar cuts off the last columns.
export const USAGE_COLUMNS = ["Est. cost", "New input", "Cache read", "Cache written", "Output"];

export function dollars(usd: number): string {
  return `$${usd.toFixed(usd > 0 && usd < 0.01 ? 4 : 2)}`;
}

// partial says that some tokens are not on record.
export function costText(t: UsageTotals, partial: boolean): string {
  if (t.cost_usd == null) return "no list price";
  return `${partial || t.unpriced_tokens > 0 ? "at least " : ""}${dollars(t.cost_usd)}`;
}

function row(group: string, label: string, t: UsageTotals, partial: boolean): UsageRow {
  return {
    label,
    group,
    total: label === group,
    tokens: [
      formatTokens(t.input_tokens),
      formatTokens(t.cache_read_tokens),
      formatTokens(t.cache_write_tokens),
      formatTokens(t.output_tokens),
    ],
    cost: costText(t, partial),
  };
}

export function usageRows(u: TicketUsage): UsageRow[] {
  if (u.known === "unknown") return [];
  const split = (label: string, s: UsageSplit) =>
    s.models.length === 0
      ? []
      : [
          row(label, label, s, false),
          ...s.models.map((m) => row(label, m.model || "unknown model", m, false)),
        ];
  return [
    row("Whole ticket", "Whole ticket", u.total, u.known === "partial"),
    ...split("Work", u.work),
    ...split("Automatic reviews", u.reviews),
  ];
}

// The lines under the table: what is missing, and what the cost means.
export function usageNotes(u: TicketUsage): string[] {
  const notes = u.note ? [u.note] : [];
  if (u.known === "unknown") return notes;
  if (u.running) notes.push("A worker is still running. Its tokens are added when a turn ends.");
  if (u.backfilled) notes.push("Some of this was filled in later from the harnesses' own logs.");
  notes.push(
    `Costs are estimates at public API list prices of ${u.prices_checked}, not what you pay.`,
  );
  return notes;
}
