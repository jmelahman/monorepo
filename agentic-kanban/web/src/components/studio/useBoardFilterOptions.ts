import { useQueries } from "@tanstack/react-query";
import { useMemo } from "react";
import type { Board, Ticket } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { fetchBoardStructure, ticketStore, useEntityStoreRevision } from "@/store";
import {
  type BoardTicketFilters,
  collectBoardFilterOptions,
  ticketMatchesFilters,
  ticketMatchesSearch,
} from "./boardFilter";

// useBoardFilterOptions lists the labels and reporters on the tickets of the
// project boards the project filter shows, for the header's label and
// reporter menus. It shares the board structure queries StudioBoard reads.
export function useBoardFilterOptions(
  boards: Board[],
  selectedProject: string,
  enabled: boolean,
  filters: BoardTicketFilters,
  search: string,
): { labels: string[]; reporters: string[]; matchCount: number } {
  const visible = useMemo(() => {
    const one = boards.filter((b) => String(b.id) === selectedProject);
    return one.length > 0 ? one : boards;
  }, [boards, selectedProject]);
  const structures = useQueries({
    queries: visible.map((b) => ({
      queryKey: queryKeys.board(b.id),
      queryFn: () => fetchBoardStructure(b.id),
      enabled,
    })),
  });
  // Subscribing re-renders the caller when any ticket's labels/reporter change.
  useEntityStoreRevision(ticketStore);
  const tickets: Ticket[] = [];
  if (!enabled) return { labels: [], reporters: [], matchCount: 0 };
  for (const { data: structure } of structures) {
    if (!structure) continue;
    for (const col of structure.columns) {
      for (const tid of structure.ticketIdsByColumn[col.id] ?? []) {
        const t = ticketStore.get(tid);
        if (t && t.column_id === col.id && t.archived_at == null) tickets.push(t);
      }
    }
  }
  const staff = boards.flatMap((b) => b.staff ?? []);
  const matchCount = search.trim()
    ? tickets.filter(
        (t) => ticketMatchesFilters(t, filters, staff) && ticketMatchesSearch(t, search),
      ).length
    : 0;
  return { ...collectBoardFilterOptions(tickets), matchCount };
}
