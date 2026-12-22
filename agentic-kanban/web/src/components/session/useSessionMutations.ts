import { useEffect } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, type Session } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { useShortcut } from "@/keys/useShortcut";
import { requestAgentSpawn, sessionStore } from "@/store";
import { sessionIsLive } from "../studio/ticketPane";

type UseSessionMutationsArgs = {
  ticketId: number;
  boardId: number;
  session: Session | null;
  sessionId: number | null;
  onClose: () => void;
};

export function useSessionMutations({
  ticketId,
  boardId,
  session,
  sessionId,
  onClose,
}: UseSessionMutationsArgs) {
  const qc = useQueryClient();
  const boardKey = queryKeys.board(boardId);

  // Optimistic status updates flow straight into the session entity store —
  // only `Ticket`s for this session re-render. Returns the snapshot to roll
  // back on error.
  const optimisticStatus = (id: number, status: string) => {
    const prev = sessionStore.get(id);
    if (!prev) return { prev: null };
    sessionStore.set(id, { ...prev, status });
    return { prev };
  };
  const rollbackStatus = (id: number, prev: typeof session) => {
    if (prev) sessionStore.set(id, prev);
  };

  // Defensive `onSuccess`: the bus drops events when its 16-slot per-subscriber
  // channel fills up mid-start. Without this, a dropped `session_updated("idle")` would leave
  // the entry stuck at the optimistic "starting" forever — only a page refresh
  // (which empties the store and reseeds from the server) would fix it. Apply
  // the response only when the store is still on our optimistic "starting" so
  // we don't clobber a newer SSE update (e.g. "working" from the agent hook).
  const reconcileFromStartResponse = (sess: Session | null) => {
    if (!sess) return;
    const cur = sessionStore.get(sess.id);
    if (!cur || cur.status === "starting") sessionStore.set(sess.id, sess);
  };

  const startMut = useMutation({
    // A live sandbox only needs its agent. Ask first either way: the terminal
    // socket is refused when a limit across all boards is full, but the browser
    // can't read why, so the button would seem to do nothing.
    mutationFn: async ({ id, live }: { id: number; live: boolean }) => {
      await api.checkAgentStart(id);
      return live ? null : api.startSession(id);
    },
    onMutate: ({ id, live }) => (live ? { prev: null } : optimisticStatus(id, "starting")),
    onSuccess: (sess, { id }) => {
      // Opens the agent socket without ?attach=existing, so the server
      // launches the agent.
      requestAgentSpawn(id);
      reconcileFromStartResponse(sess);
    },
    onError: (_err, { id }, ctx) => rollbackStatus(id, ctx?.prev ?? null),
  });
  const ensureMut = useMutation({
    mutationFn: () => api.ensureSession(ticketId),
    onSuccess: (created) => {
      sessionStore.set(created.id, created);
      qc.invalidateQueries({ queryKey: boardKey });
      startMut.mutate({ id: created.id, live: sessionIsLive(created.status) });
    },
  });
  // Only the idle state's Start Session button creates or starts a session.
  // See REGRESSIONS.md: "Opening a ticket starts its agent".
  const handleStartSession = () => {
    if (!session) {
      ensureMut.mutate();
    } else {
      startMut.mutate({ id: session.id, live: sessionIsLive(session.status) });
    }
  };

  // A dropped lifecycle SSE (or a lost start response) can leave a session
  // stuck on a pending status. Refetch board state while it's pending so
  // fetchBoardStructure can reconcile it with the server.
  useEffect(() => {
    if (session?.status !== "starting" && session?.status !== "stopping") return;
    if (sessionId == null) return;
    const pendingStatus = session.status;
    const t = setInterval(() => {
      if (sessionStore.get(sessionId)?.status === pendingStatus) {
        qc.invalidateQueries({ queryKey: queryKeys.board(boardId) });
      }
    }, 5_000);
    return () => clearInterval(t);
  }, [session?.status, sessionId, qc, boardId]);
  const archiveMut = useMutation({
    mutationFn: (id: number) => api.archiveTicket(id),
    onSuccess: (_data, archivedId) => {
      qc.invalidateQueries({ queryKey: boardKey });
      // The pane may have switched to a different ticket while the request was
      // in flight; only close if we're still viewing the ticket that was archived.
      if (archivedId === ticketId) onClose();
    },
  });
  useShortcut("ticket.archive", () => archiveMut.mutate(ticketId));

  // Per-ticket transient UI state. Switching tickets resets these so that
  // an in-flight start on the previous ticket doesn't leave the new
  // ticket stuck in its loading or error state.
  useEffect(() => {
    startMut.reset();
    ensureMut.reset();
    // oxlint-disable-next-line react-hooks/exhaustive-deps
  }, [ticketId]);

  return {
    startMut,
    ensureMut,
    handleStartSession,
  };
}
