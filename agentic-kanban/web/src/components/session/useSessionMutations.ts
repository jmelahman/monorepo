import type { Dispatch, SetStateAction } from "react";
import { useEffect, useRef } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, type Session } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { useShortcut } from "@/keys/useShortcut";
import { requestAgentSpawn, sessionStore } from "@/store";
import { useToast } from "@/toast";
import { sessionIsLive } from "../studio/ticketPane";
import type { MergeStrategy, SyncStrategy } from "./sessionTabs";

type UseSessionMutationsArgs = {
  ticketId: number;
  boardId: number;
  studioMode: boolean;
  session: Session | null;
  sessionId: number | null;
  baseBranch: string;
  shortcutsEnabled: boolean;
  onClose: () => void;
  setSyncMenuOpen: Dispatch<SetStateAction<boolean>>;
  setMergeMenuOpen: Dispatch<SetStateAction<boolean>>;
};

export function useSessionMutations({
  ticketId,
  boardId,
  studioMode,
  session,
  sessionId,
  baseBranch,
  shortcutsEnabled,
  onClose,
  setSyncMenuOpen,
  setMergeMenuOpen,
}: UseSessionMutationsArgs) {
  const qc = useQueryClient();
  const toast = useToast();
  const boardKey = queryKeys.board(boardId);
  const autoStartedRef = useRef<number | null>(null);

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
  const reconcileFromStartResponse = (sess: typeof session) => {
    if (!sess) return;
    const cur = sessionStore.get(sess.id);
    if (!cur || cur.status === "starting") sessionStore.set(sess.id, sess);
  };

  const startMut = useMutation({
    mutationFn: (id: number) => api.startSession(id),
    onMutate: (id) => optimisticStatus(id, "starting"),
    onSuccess: (sess) => {
      requestAgentSpawn(sess.id);
      reconcileFromStartResponse(sess);
    },
    onError: (_err, id, ctx) => rollbackStatus(id, ctx?.prev ?? null),
  });
  // No onError reset of autoStartedRef: doing so combined with `ensureMut` in
  // the auto-start effect's deps produces an infinite POST loop on persistent
  // errors (every error rerenders the mutation object, the effect re-runs,
  // sees a null ref, fires again). The error banner below + the manual
  // "create session" button cover retry; ticket switching resets via the
  // `ref !== ticketId` check.
  const ensureMut = useMutation({
    mutationFn: () => api.ensureSession(ticketId),
    onSuccess: (created) => {
      sessionStore.set(created.id, created);
      qc.invalidateQueries({ queryKey: boardKey });
      if (sessionIsLive(created.status)) {
        requestAgentSpawn(created.id);
      } else {
        startMut.mutate(created.id);
      }
    },
  });
  useEffect(() => {
    // Opening a ticket in Studio never creates or starts a session.
    // See REGRESSIONS.md: "Opening a ticket starts its agent".
    if (studioMode) return;
    if (session) return;
    if (autoStartedRef.current === ticketId) return;
    autoStartedRef.current = ticketId;
    ensureMut.mutate();
  }, [studioMode, ticketId, session, ensureMut]);

  const handleStartSession = () => {
    if (!session) {
      ensureMut.mutate();
    } else if (!sessionIsLive(session.status)) {
      startMut.mutate(session.id);
    } else {
      // Live sandbox whose agent exited: ask TerminalsRoot to open the agent
      // socket without ?attach=existing so the server relaunches the agent.
      requestAgentSpawn(session.id);
    }
  };

  // Active recovery for stuck "starting" or "stopping". The layered defenses
  // (SSE filter, reconcileFromStartResponse, fetchBoardStructure self-heal)
  // each cover a failure mode but compose only if a refetch is *ever*
  // triggered after the server's lifecycle advance. In Overview the structure
  // query goes idle after ensureMut.onSuccess's one-shot invalidate — nothing
  // forces another refetch, so if the {idle} SSE drops and
  // startMut.onSuccess didn't fire (observer detached, response error, etc.)
  // we stay pinned at "starting" until the user navigates away. The same
  // happens for an optimistic "stopping" if the session_updated carrying
  // stopped_at is dropped. Poll the structure every few seconds while either
  // pending status is stuck; fetchBoardStructure's lifecycleAdvanced check
  // flips the entry the moment the server has actually moved forward, and is
  // a no-op otherwise.
  // Depend on `boardId` (stable primitive), not `boardKey` — queryKeys.board
  // returns a fresh array each call, so listing boardKey in deps would tear
  // down and rebuild the interval every render and it would never tick.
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
  const stopMut = useMutation({
    mutationFn: () => api.stopSession(session!.id),
    onMutate: () => (session ? optimisticStatus(session.id, "stopping") : { prev: null }),
    onSuccess: () => {
      // The stop endpoint returns 204 with no session body. Refetch board
      // state so the session's stopped_at/status reconcile even if the
      // session_updated SSE was dropped.
      qc.invalidateQueries({ queryKey: boardKey });
    },
    onError: (_err, _vars, ctx) => {
      if (session) rollbackStatus(session.id, ctx?.prev ?? null);
    },
  });
  const restartMut = useMutation({
    mutationFn: () => api.restartSession(session!.id),
    onMutate: () => (session ? optimisticStatus(session.id, "starting") : { prev: null }),
    onSuccess: (sess) => {
      reconcileFromStartResponse(sess);
      toast.push("success", "container restarted");
    },
    onError: (_err, _vars, ctx) => {
      if (session) rollbackStatus(session.id, ctx?.prev ?? null);
    },
  });
  const archiveMut = useMutation({
    mutationFn: (id: number) => api.archiveTicket(id),
    onSuccess: (_data, archivedId) => {
      qc.invalidateQueries({ queryKey: boardKey });
      // The pane may have switched to a different ticket while the request was
      // in flight; only close if we're still viewing the ticket that was archived.
      if (archivedId === ticketId) onClose();
    },
  });
  useShortcut("ticket.archive", () => archiveMut.mutate(ticketId), { enabled: shortcutsEnabled });
  const syncMut = useMutation({
    mutationFn: (strategy: SyncStrategy) => api.syncTicket(ticketId, strategy),
    onSuccess: (_data, strategy) => {
      setSyncMenuOpen(false);
      toast.push("success", `${strategy} from ${baseBranch} succeeded`);
      qc.invalidateQueries({ queryKey: boardKey });
    },
    onError: () => {
      setSyncMenuOpen(false);
    },
  });
  const mergeMut = useMutation({
    mutationFn: (strategy: MergeStrategy) => api.mergeTicket(ticketId, strategy),
    onSuccess: (_data, strategy) => {
      setMergeMenuOpen(false);
      toast.push("success", `${strategy} into ${baseBranch} succeeded`);
      qc.invalidateQueries({ queryKey: boardKey });
    },
    onError: () => {
      setMergeMenuOpen(false);
    },
  });
  const doneMut = useMutation({
    mutationFn: (id: number) => api.doneTicket(id),
    onSuccess: (_data, doneId) => {
      qc.invalidateQueries({ queryKey: boardKey });
      // The pane may have switched to a different ticket while the request was
      // in flight; only close if we're still viewing the ticket that was finished.
      if (doneId === ticketId) onClose();
    },
  });

  // Per-ticket transient UI state. Switching tickets resets these so that
  // an in-flight action on the previous ticket doesn't leave the new
  // ticket's button stuck in its spinner state. Mutation handles are stable
  // for the lifetime of this component; listing them as deps would re-fire
  // on every render.
  useEffect(() => {
    setSyncMenuOpen(false);
    setMergeMenuOpen(false);
    startMut.reset();
    ensureMut.reset();
    stopMut.reset();
    restartMut.reset();
    archiveMut.reset();
    syncMut.reset();
    mergeMut.reset();
    doneMut.reset();
    // oxlint-disable-next-line react-hooks/exhaustive-deps
  }, [ticketId]);

  return {
    startMut,
    ensureMut,
    stopMut,
    restartMut,
    archiveMut,
    syncMut,
    mergeMut,
    doneMut,
    handleStartSession,
  };
}
