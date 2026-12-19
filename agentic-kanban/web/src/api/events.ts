import { sseStatus } from "@/api/runtimeSignals";

export type SubscribeOptions = {
  onEvent: (type: string, data: unknown) => void;
  onStatus?: (status: "open" | "error" | "closed") => void;
};

// Event types fanned out from the backend bus. Kept in sync with the
// handlers in internal/api/handlers.go that call h.bus.Publish.
export const BOARD_EVENT_TYPES = [
  "ticket_created",
  "ticket_updated",
  "ticket_moved",
  "ticket_archived",
  "ticket_unarchived",
  "ticket_deleted",
  "session_updated",
  "board_updated",
  "ready",
] as const;

type MultiplexListener = {
  boardID: number;
  onEvent: (type: string, data: unknown) => void;
  onStatus?: (status: "open" | "error" | "closed") => void;
};

// boardEventManager keeps a single EventSource open for the union of board
// ids any consumer is currently listening on, and demultiplexes incoming
// events by board_id. The dedicated /api/boards/{id}/events endpoint still
// works for one-off callers, but the multiplexed /api/events?boards=… stream
// avoids saturating the browser's HTTP/1.1 per-origin connection pool (6
// connections on Chrome/Firefox) when Overview subscribes to many boards at
// once. Without this, a freshly-started session's WebSocket handshake gets
// queued behind the SSE streams and never opens — the terminal hangs on a
// blank cursor until the user refreshes.
// See REGRESSIONS.md: "Per-origin SSE streams starve the WebSocket pool".
class BoardEventManager {
  private listeners = new Set<MultiplexListener>();
  private es: EventSource | null = null;
  private currentKey = "";
  private syncQueued = false;

  subscribe(l: MultiplexListener): () => void {
    this.listeners.add(l);
    this.scheduleSync();
    return () => {
      this.listeners.delete(l);
      this.scheduleSync();
    };
  }

  // Coalesces rapid add/remove sequences (e.g. BoardTree mounting subscribers
  // for N boards in one render) into one EventSource open instead of N.
  private scheduleSync(): void {
    if (this.syncQueued) return;
    this.syncQueued = true;
    queueMicrotask(() => {
      this.syncQueued = false;
      this.sync();
    });
  }

  private sync(): void {
    const ids = Array.from(new Set(Array.from(this.listeners, (l) => l.boardID))).sort(
      (a, b) => a - b,
    );
    const key = ids.join(",");
    if (key === this.currentKey) return;
    if (this.es) {
      this.es.close();
      this.es = null;
      sseStatus.set("closed");
    }
    this.currentKey = key;
    if (ids.length === 0) return;

    const es = new EventSource(`/api/events?boards=${key}`);
    const handler = (e: MessageEvent) => {
      let parsed: unknown;
      try {
        parsed = JSON.parse(e.data);
      } catch {
        return;
      }
      if (!parsed || typeof parsed !== "object") return;
      const obj = parsed as { board_id?: unknown; data?: unknown };
      const boardID = typeof obj.board_id === "number" ? obj.board_id : null;
      if (boardID == null) return;
      const data = obj.data;
      for (const l of this.listeners) {
        if (l.boardID === boardID) l.onEvent(e.type, data);
      }
    };
    for (const t of BOARD_EVENT_TYPES) {
      es.addEventListener(t, handler as EventListener);
    }
    es.onopen = () => {
      sseStatus.set("open");
      for (const l of this.listeners) l.onStatus?.("open");
    };
    es.onerror = () => {
      sseStatus.set("error");
      for (const l of this.listeners) l.onStatus?.("error");
    };
    this.es = es;
  }
}

const boardEventManager = new BoardEventManager();

export function subscribeBoard(boardId: number, opts: SubscribeOptions): () => void {
  const cleanup = boardEventManager.subscribe({
    boardID: boardId,
    onEvent: opts.onEvent,
    onStatus: opts.onStatus,
  });
  return () => {
    cleanup();
    opts.onStatus?.("closed");
  };
}
