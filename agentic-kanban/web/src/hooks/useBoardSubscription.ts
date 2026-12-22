import { useQueryClient } from "@tanstack/react-query";
import { useEffect } from "react";
import { type Session, subscribeBoard, type Ticket } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { sessionStore, ticketStore } from "@/store";

export type StreamStatus = "open" | "error" | "closed";

// Subscribes to one board's SSE stream and routes events into the relevant
// caches. Safe to call from multiple components and across many board ids:
// all subscribers share a single underlying EventSource via the multiplexed
// /api/events?boards=… endpoint, so the browser's HTTP/1.1 per-origin
// connection pool (6 connections on Chrome/Firefox) never saturates — even
// when the Studio sidebar is showing dozens of boards at once.
export function useBoardSubscription(
  boardId: number | null,
  onStatus?: (s: StreamStatus) => void,
): void {
  const qc = useQueryClient();
  useEffect(() => {
    if (boardId == null) return;
    const key = queryKeys.board(boardId);
    return subscribeBoard(boardId, {
      onEvent: (type, data) => {
        applyBoardEvent(type, data, () => qc.invalidateQueries({ queryKey: key }));
        if (type === "board_updated") {
          qc.invalidateQueries({ queryKey: queryKeys.boards });
          qc.invalidateQueries({ queryKey: queryKeys.progress(boardId) });
          qc.invalidateQueries({ queryKey: ["fileTicket", boardId] });
        }
        if (type === "ticket_updated" || type === "ticket_created") {
          const t = data as Ticket | null;
          if (t?.slug) {
            qc.invalidateQueries({ queryKey: queryKeys.fileTicket(boardId, t.slug) });
          }
          if (t?.id) qc.invalidateQueries({ queryKey: queryKeys.ticketUsage(t.id) });
          qc.invalidateQueries({ queryKey: queryKeys.progress(boardId) });
        }
      },
      onStatus: onStatus,
    });
  }, [boardId, qc, onStatus]);
}

// Routes an SSE event to the right cache. Per-id content updates flow
// straight to the entity stores (no cascade). Structural changes — anything
// that adds, removes, or reorders ticket-ids in a column — invalidate the
// boardStructure query so it refetches and rebuilds the index.
// Some ticket event payloads (e.g. filesync mirroring an external edit) are
// built from database rows without the server-derived progress object. Keep
// the last known progress, but drop column-specific Doing time and wait phrase
// if the ticket changed columns; the structural refetch for moves fills in the
// authoritative value.
function withPreservedProgress(t: Ticket): Ticket {
  if (t.progress) return t;
  const existing = ticketStore.get(t.id);
  if (!existing?.progress) return t;
  const progress =
    existing.column_id === t.column_id
      ? existing.progress
      : { ...existing.progress, doing_since: undefined, wait: undefined };
  return { ...t, progress };
}

export function applyBoardEvent(
  type: string,
  data: unknown,
  invalidateStructure: () => void,
): void {
  switch (type) {
    case "ticket_updated": {
      const t = data as Ticket | null;
      if (t) {
        // A filesync-origin payload normally arrives decorated by the server;
        // if a raw update lacks progress while we hold derived progress for
        // this ticket, refetch board state rather than leaving Doing time /
        // review round stale behind the preserved chip.
        const hadProgress = Boolean(ticketStore.get(t.id)?.progress);
        ticketStore.set(t.id, withPreservedProgress(t));
        if (!t.progress && hadProgress) invalidateStructure();
      }
      return;
    }
    case "ticket_created":
    case "ticket_moved":
    case "ticket_unarchived": {
      const t = data as Ticket | null;
      if (t) ticketStore.set(t.id, withPreservedProgress(t));
      invalidateStructure();
      return;
    }
    case "ticket_archived":
    case "ticket_deleted": {
      invalidateStructure();
      return;
    }
    case "board_updated": {
      // External .board/ edits can rename/reorder/remove columns or change
      // the board itself; refetch the structural query (and boards list /
      // file-backed views handled by the subscriber).
      invalidateStructure();
      return;
    }
    case "session_updated": {
      const s = data as Session | null;
      if (!s) return;
      const prev = sessionStore.get(s.id);
      // Filter stale events that would clobber an optimistic
      // "starting"/"stopping" with a status the server has already moved
      // past. Two known publishers send these:
      //  - Claude Code status hooks or the GitHub PR poller firing out of
      //    the dying container during a Restart's Stop phase, before
      //    manager.Stop clears container_id (manager.go:289-309). They
      //    publish session_updated{status: idle, container_id: OLD}.
      //  - The ensure endpoint publishing {status: stopped, container_id:""}
      //    immediately before startMut sets optimistic "starting"; if SSE
      //    delivers the ensure event after the optimistic flip it would
      //    revert us to "stopped".
      // Both are distinguishable from real lifecycle progress: a real
      // Manager.Start advances started_at, a real Manager.Stop advances
      // stopped_at. Stale events keep both markers where they were. Trust
      // the optimistic state until a marker actually moves.
      if (
        prev &&
        (prev.status === "starting" || prev.status === "stopping") &&
        s.status !== prev.status &&
        (s.started_at ?? 0) <= (prev.started_at ?? 0) &&
        (s.stopped_at ?? 0) <= (prev.stopped_at ?? 0)
      ) {
        return;
      }
      sessionStore.set(s.id, s);
      // New session: ticket → session map needs rebuild.
      if (!prev) invalidateStructure();
      return;
    }
    default:
      // "ready" and any unknown event types — no state to update.
      return;
  }
}
