import type { Ticket } from "@/api/client";

// Default label taxonomy suggested for tickets.
export const DEFAULT_LABEL_TAXONOMY = [
  "feature",
  "bug",
  "productivity",
  "performance",
  "chore",
] as const;

export type BoardTicketFilters = {
  label: string;
  reporter: string;
};

const BUILTIN_AGENT_ACTORS = new Set([
  "director",
  "staff",
  "worker",
  "auto-review",
  "auto_review",
  "kanban",
]);

// reporterKind classifies a ticket's reporter actor as user or agent, given
// the board's configured staff names when known.
export function reporterKind(
  reporter: string | undefined,
  staff: readonly string[] = [],
): "user" | "agent" {
  const actor = (reporter ?? "").trim().toLowerCase();
  if (!actor) return "user";
  if (BUILTIN_AGENT_ACTORS.has(actor)) return "agent";
  if (staff.some((name) => name.trim().toLowerCase() === actor)) return "agent";
  return "user";
}

// reporterMatches applies a reporter filter: "", "all", "user", "agent" or an
// actor name (case-insensitive).
export function reporterMatches(
  reporter: string | undefined,
  filter: string,
  staff: readonly string[] = [],
): boolean {
  const f = filter.trim().toLowerCase();
  if (!f || f === "all") return true;
  if (f === "user") return reporterKind(reporter, staff) === "user";
  if (f === "agent" || f === "agents") return reporterKind(reporter, staff) === "agent";
  return (reporter ?? "").trim().toLowerCase() === f;
}

export function ticketMatchesFilters(
  ticket: Pick<Ticket, "labels" | "reporter">,
  filters: BoardTicketFilters,
  staff: readonly string[] = [],
): boolean {
  const label = filters.label.trim().toLowerCase();
  if (label && label !== "all") {
    if (!(ticket.labels ?? []).some((l) => l.trim().toLowerCase() === label)) return false;
  }
  return reporterMatches(ticket.reporter, filters.reporter, staff);
}

// Search is a case-insensitive substring of a text field, or a full ticket ID.
export function ticketMatchesSearch(
  ticket: Pick<Ticket, "title" | "body" | "slug" | "id">,
  query: string,
): boolean {
  const term = query.trim().toLowerCase();
  if (!term) return true;
  if (term.replace(/^#/, "") === String(ticket.id)) return true;
  return [ticket.title, ticket.body, ticket.slug].some((field) =>
    field.toLowerCase().includes(term),
  );
}

// collectBoardFilterOptions returns the labels and reporters on a set of
// tickets for populating filter menus.
// specificReporterOptions drops the pseudo-filters (user/agent) from a
// dynamic reporter option list so they don't duplicate the fixed menu entries.
export function specificReporterOptions(reporters: readonly string[]): string[] {
  return reporters.filter((r) => {
    const lower = r.trim().toLowerCase();
    return lower !== "user" && lower !== "agent" && lower !== "agents";
  });
}

export function collectBoardFilterOptions(
  tickets: readonly Pick<Ticket, "labels" | "reporter">[],
): {
  labels: string[];
  reporters: string[];
} {
  const labels = new Set<string>();
  const reporters = new Set<string>();
  for (const t of tickets) {
    for (const l of t.labels ?? []) {
      const v = l.trim();
      if (v) labels.add(v);
    }
    const r = (t.reporter ?? "").trim();
    if (r) reporters.add(r);
  }
  return {
    labels: [...labels].sort((a, b) => a.localeCompare(b)),
    reporters: [...reporters].sort((a, b) => a.localeCompare(b)),
  };
}

// activeFilterCount counts the set filters among the composite header
// filter's project, label and reporter values ("all" or empty is unset).
export function activeFilterCount(values: readonly (string | undefined)[]): number {
  return values.filter((v) => {
    const f = (v ?? "").trim().toLowerCase();
    return f !== "" && f !== "all";
  }).length;
}

// filterSummaryLabel is the composite filter button's label.
export function filterSummaryLabel(active: number): string {
  return active > 0 ? `Filters · ${active}` : "Filters";
}
