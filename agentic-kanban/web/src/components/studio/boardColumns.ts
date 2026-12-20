import type { Column, Ticket } from "@/api/client";

// Smallest width of one Board view column, matching native/linux/src/ui/board.rs.
export const BOARD_COLUMN_MIN_WIDTH = 240;

// Board view order for a column name: Untriaged, Backlog, Ready, Doing (or
// In Progress), Review, then any other column, then Done.
export function columnRank(name: string): number {
  switch (name.trim().toLowerCase()) {
    case "untriaged":
      return 0;
    case "backlog":
      return 1;
    case "ready":
    case "todo":
    case "to do":
      return 2;
    case "doing":
    case "in progress":
      return 3;
    case "review":
    case "in review":
      return 4;
    case "done":
      return 6;
    default:
      return 5;
  }
}

export type MergeableColumn = Pick<Column, "id" | "name" | "position">;

// Match native: earliest non-Untriaged column by position, or the first
// column when there is no other choice.
export function defaultTicketColumn(
  columns: readonly MergeableColumn[],
): MergeableColumn | undefined {
  let first: MergeableColumn | undefined;
  for (const column of columns) {
    if (column.name.trim().toLowerCase() === "untriaged") continue;
    if (!first || column.position < first.position) first = column;
  }
  return first ?? columns[0];
}

export type MergeableTicket = Pick<Ticket, "id" | "column_id" | "position" | "archived_at">;

export type MergeableBoardState<T extends MergeableTicket = Ticket> = {
  boardId: number;
  columns: readonly MergeableColumn[];
  tickets: readonly T[];
};

export type MergedColumnTicket<T extends MergeableTicket = Ticket> = {
  boardId: number;
  ticket: T;
};

export type MergedColumn<T extends MergeableTicket = Ticket> = {
  name: string;
  tickets: MergedColumnTicket<T>[];
};

// Merges the columns of `states` by case-insensitive name, ordered by
// `columnRank` and then by first-seen column position. Only columns some board
// has are shown; archived tickets are left out. Tickets keep project order,
// then ticket position. Ported from native/linux/src/ui/board.rs.
export function mergeColumns<T extends MergeableTicket = Ticket>(
  states: readonly MergeableBoardState<T>[],
): MergedColumn<T>[] {
  const merged: { rank: number; position: number; column: MergedColumn<T> }[] = [];

  for (const bs of states) {
    const cols = [...bs.columns].sort((a, b) => a.position - b.position);
    for (const col of cols) {
      const name = col.name.trim();
      const key = name.toLowerCase();
      let idx = merged.findIndex((m) => m.column.name.toLowerCase() === key);
      if (idx === -1) {
        merged.push({
          rank: columnRank(name),
          position: col.position,
          column: { name, tickets: [] },
        });
        idx = merged.length - 1;
      }
      const tickets = bs.tickets
        .filter((t) => t.column_id === col.id && t.archived_at == null)
        .sort((a, b) => a.position - b.position);
      for (const ticket of tickets) {
        merged[idx].column.tickets.push({ boardId: bs.boardId, ticket });
      }
    }
  }

  merged.sort((a, b) => a.rank - b.rank || a.position - b.position);
  return merged.map((m) => m.column);
}
