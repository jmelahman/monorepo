import { useQueries } from "@tanstack/react-query";
import { useMemo } from "react";
import type { Board, Ticket } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { fetchBoardStructure, ticketStore, useEntityStoreRevision } from "@/store";
import { collectBoardFilterOptions } from "./boardFilter";

export function useBoardFilterOptions(boards: Board[], selectedProject: string, enabled: boolean) {
  const visible = useMemo(() => {
    const one = boards.filter((b) => String(b.id) === selectedProject);
    return one.length > 0 ? one : boards;
  }, [boards, selectedProject]);
  return collectBoardFilterOptions(useBoardTickets(visible, enabled));
}

// Shares StudioBoard's queries and ticket store, including SSE updates.
export function useBoardTickets(boards: Board[], enabled: boolean): Ticket[] {
  const structures = useQueries({
    queries: boards.map((b) => ({
      queryKey: queryKeys.board(b.id),
      queryFn: () => fetchBoardStructure(b.id),
      enabled,
    })),
  });
  // Subscribing re-renders the caller when any ticket's labels/reporter change.
  useEntityStoreRevision(ticketStore);
  const tickets: Ticket[] = [];
  if (!enabled) return tickets;
  for (const { data: structure } of structures) {
    if (!structure) continue;
    for (const col of structure.columns) {
      for (const tid of structure.ticketIdsByColumn[col.id] ?? []) {
        const t = ticketStore.get(tid);
        if (t && t.column_id === col.id && t.archived_at == null) tickets.push(t);
      }
    }
  }
  return tickets;
}
