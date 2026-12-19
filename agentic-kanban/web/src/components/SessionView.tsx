import { workerModelText } from "@/components/modelInsightsPresentation";
import { useQuery } from "@tanstack/react-query";
import { type ReactNode, useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { api, formatApiError, type MergeConfig, type SyncConfig } from "@/api/client";
import {
  clearAgentSpawn,
  setTerminalSlot,
  useAgentSpawnRequested,
  useSession,
  useTicket,
} from "@/store";
import { useClickOutside } from "@/hooks/useClickOutside";
import { agentAttachable, agentLine, headerTag, sessionIsLive } from "./studio/ticketPane";
import { SessionHeader } from "./session/SessionHeader";
import { SessionTabBar } from "./session/SessionTabBar";
import { SessionTabPanels } from "./session/SessionTabPanels";
import { enabledMergeStrategies, enabledSyncStrategies } from "./session/sessionTabs";
import { useSessionMutations } from "./session/useSessionMutations";
import { useSessionTabs } from "./session/useSessionTabs";

export type SessionViewProps = {
  ticketId: number;
  boardId: number;
  baseBranch: string;
  mergeConfig: MergeConfig;
  syncConfig: SyncConfig;
  sessionIdByTicket: Record<number, number>;
  onClose: () => void;
  // When false, this view's keyboard shortcuts are disabled. Multiple
  // SessionViews can be visible at once (overview canvas) — only the focused
  // one should react to start/stop/tab-cycling shortcuts.
  shortcutsEnabled?: boolean;
  // Trailing controls injected into the header (e.g. a fullscreen toggle in
  // the board pane, or Dock below/right in Studio).
  headerExtras?: ReactNode;
  studioMode?: boolean;
  projectName?: string;
  columnName?: string;
  asking?: boolean;
  directorBoardId?: number;
  requestedTab?: { tab: "info" | "agent"; openLab: boolean; seq: number } | null;
};

// Inner content of the session pane: the action header, tab bar, and tab
// body. Owns its own ticket via props (no activeTicketStore dependency) and
// publishes its terminal slot DOM nodes into the global terminalSlotStore so
// the central TerminalsRoot can portal the right PtyTerminal in.
export function SessionView({
  ticketId,
  boardId,
  baseBranch,
  mergeConfig,
  syncConfig,
  sessionIdByTicket,
  onClose,
  shortcutsEnabled = true,
  headerExtras,
  studioMode = false,
  projectName,
  columnName,
  asking = false,
  directorBoardId,
  requestedTab = null,
}: SessionViewProps) {
  const sessionId = sessionIdByTicket[ticketId] ?? null;
  const session = useSession(sessionId) ?? null;
  const spawnRequested = useAgentSpawnRequested(sessionId);
  const ticket = useTicket(ticketId);
  const { tab, setTab, hasPlans, hasWorktree, fileTicketQ } = useSessionTabs({
    boardId,
    ticketSlug: ticket?.slug,
    sessionId,
    session,
    studioMode,
    asking,
    requestedTab,
    shortcutsEnabled,
  });
  const [syncMenuOpen, setSyncMenuOpen] = useState(false);
  const syncMenuRef = useRef<HTMLDivElement | null>(null);
  const [mergeMenuOpen, setMergeMenuOpen] = useState(false);
  const mergeMenuRef = useRef<HTMLDivElement | null>(null);

  const [compact, setCompact] = useState(false);
  const headerRef = useRef<HTMLDivElement | null>(null);
  const headerGhostRef = useRef<HTMLDivElement | null>(null);

  // Clear any user-requested agent spawn flag when closing/switching tickets
  // so reopening a ticket later attaches passively with ?attach=existing.
  useEffect(() => {
    return () => {
      if (sessionId != null) clearAgentSpawn(sessionId);
    };
  }, [sessionId]);

  useClickOutside(syncMenuRef, () => setSyncMenuOpen(false), {
    enabled: syncMenuOpen,
  });
  useClickOutside(mergeMenuRef, () => setMergeMenuOpen(false), {
    enabled: mergeMenuOpen,
  });

  const {
    startMut,
    ensureMut,
    stopMut,
    restartMut,
    archiveMut,
    syncMut,
    mergeMut,
    doneMut,
    handleStartSession,
  } = useSessionMutations({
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
  });

  // ticketId isn't referenced directly, but switching tickets remounts the
  // header DOM, so we re-measure to recompute the compact threshold.
  useLayoutEffect(() => {
    const header = headerRef.current;
    const ghost = headerGhostRef.current;
    if (!header || !ghost) return;
    let raf: number | null = null;
    const measure = () => {
      raf = null;
      const h = headerRef.current;
      const g = headerGhostRef.current;
      if (!h || !g) return;
      setCompact(g.scrollWidth > h.clientWidth);
    };
    const schedule = () => {
      if (raf == null) raf = requestAnimationFrame(measure);
    };
    measure();
    const ro = new ResizeObserver(schedule);
    ro.observe(header);
    ro.observe(ghost);
    return () => {
      ro.disconnect();
      if (raf != null) cancelAnimationFrame(raf);
    };
  }, [ticketId]);

  // Register agent/shell slot DOM into the global terminalSlotStore so
  // TerminalsRoot can portal the matching PtyTerminal in. Re-runs when the
  // ticket id changes so a Board-view SessionView that swaps tickets
  // re-keys the slot. Cleans up on unmount or ticket change.
  const onAgentSlot = useCallback(
    (el: HTMLDivElement | null) => setTerminalSlot(ticketId, "agent", el),
    [ticketId],
  );
  const onShellSlot = useCallback(
    (el: HTMLDivElement | null) => setTerminalSlot(ticketId, "shell", el),
    [ticketId],
  );
  useEffect(() => {
    return () => {
      // Defensive cleanup if the ref callback didn't fire null (e.g. rapid
      // unmount during a portal swap).
      setTerminalSlot(ticketId, "agent", null);
      setTerminalSlot(ticketId, "shell", null);
    };
  }, [ticketId]);

  const mergeStrategies = enabledMergeStrategies(mergeConfig);
  const syncStrategies = enabledSyncStrategies(syncConfig);
  const status = session?.status;
  const isRunning = status && !["stopped", "error", "stopping"].includes(status);
  const cleanedUp = session?.worktree_cleaned_at != null;
  const canStart = session && !isRunning && status !== "starting" && !cleanedUp;

  const studioMetaTag = headerTag(projectName, fileTicketQ.data?.lane, columnName);
  const workerModels = useQuery({
    queryKey: [
      "session-worker-models",
      boardId,
      ticketId,
      sessionId,
      session?.harness,
      session?.model,
    ],
    queryFn: () => api.workerModels(sessionId!),
    enabled: sessionId != null && tab === "agent",
    refetchInterval: 15_000,
    retry: false,
  });
  const workerLine = [
    agentLine(workerModels.data?.harness ?? session?.harness),
    workerModelText(
      workerModels.data,
      session?.model,
      workerModels.isPending && !workerModels.isError,
    ),
  ].join(" · ");
  const canAttachAgent =
    session != null && agentAttachable(session.status, session.activity, spawnRequested);
  const canAttachShell = session != null && sessionIsLive(session.status);
  const isStarting = status === "starting" || ensureMut.isPending || startMut.isPending;
  const startError = ensureMut.isError
    ? formatApiError(ensureMut.error)
    : startMut.isError
      ? formatApiError(startMut.error)
      : null;

  const agentIdleReason = !session
    ? "This ticket has no session."
    : cleanedUp
      ? "Its worktree was cleaned up after the ticket landed."
      : session.activity === "exited"
        ? "Its agent exited."
        : `Its session is ${session.status}.`;

  return (
    <div data-session-view className="flex h-full min-h-0 flex-col bg-bg">
      <SessionHeader
        studioMode={studioMode}
        studioMetaTag={studioMetaTag}
        ticketId={ticketId}
        ticketTitle={ticket?.title}
        session={session}
        headerExtras={headerExtras}
        onClose={onClose}
        headerRef={headerRef}
        headerGhostRef={headerGhostRef}
        compact={compact}
        baseBranch={baseBranch}
        mergeConfig={mergeConfig}
        syncStrategies={syncStrategies}
        mergeStrategies={mergeStrategies}
        canStart={Boolean(canStart)}
        isRunning={Boolean(isRunning)}
        ensurePending={ensureMut.isPending}
        onCreateSession={() => ensureMut.mutate()}
        startPending={startMut.isPending}
        onStart={() => startMut.mutate(session!.id)}
        stopPending={stopMut.isPending}
        onStop={() => stopMut.mutate()}
        restartPending={restartMut.isPending}
        onRestart={() => restartMut.mutate()}
        syncPending={syncMut.isPending}
        onSync={(strategy) => syncMut.mutate(strategy)}
        syncMenuOpen={syncMenuOpen}
        syncMenuRef={syncMenuRef}
        onToggleSyncMenu={() => setSyncMenuOpen((v) => !v)}
        mergePending={mergeMut.isPending}
        onMerge={(strategy) => mergeMut.mutate(strategy)}
        mergeMenuOpen={mergeMenuOpen}
        mergeMenuRef={mergeMenuRef}
        onToggleMergeMenu={() => setMergeMenuOpen((v) => !v)}
        archivePending={archiveMut.isPending}
        onArchive={() => archiveMut.mutate(ticketId)}
        donePending={doneMut.isPending}
        onDone={() => doneMut.mutate(ticketId)}
      />
      {!studioMode && !session && ensureMut.isError && (
        <div className="border-b border-border bg-danger/10 px-5 py-2 text-xs text-danger">
          <div className="font-medium">Couldn't create session</div>
          <div className="mt-1 whitespace-pre-wrap break-words font-mono">
            {formatApiError(ensureMut.error)}
          </div>
        </div>
      )}
      <SessionTabBar
        tab={tab}
        setTab={setTab}
        studioMode={studioMode}
        hasWorktree={hasWorktree}
        hasPlans={hasPlans}
      />
      <SessionTabPanels
        tab={tab}
        session={session}
        studioMode={studioMode}
        hasWorktree={hasWorktree}
        workerLine={workerLine}
        canAttachAgent={canAttachAgent}
        canAttachShell={canAttachShell}
        onAgentSlot={onAgentSlot}
        onShellSlot={onShellSlot}
        isStarting={isStarting}
        startError={startError}
        agentIdleReason={agentIdleReason}
        cleanedUp={cleanedUp}
        canStart={Boolean(canStart)}
        startPending={startMut.isPending || status === "starting"}
        onStartSession={(id) => startMut.mutate(id)}
        onStart={handleStartSession}
        ticketId={ticketId}
        boardId={boardId}
        columnName={columnName}
        asking={asking}
        directorBoardId={directorBoardId}
        requestedTab={requestedTab}
      />
    </div>
  );
}
