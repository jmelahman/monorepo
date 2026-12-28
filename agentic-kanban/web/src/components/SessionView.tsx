import { workerModelText } from "@/components/modelInsightsPresentation";
import { useQuery } from "@tanstack/react-query";
import { useCallback, useEffect } from "react";
import { api, formatApiError } from "@/api/client";
import {
  clearAgentSpawn,
  setTerminalSlot,
  useAgentSpawnRequested,
  useSession,
  useTicket,
} from "@/store";
import { agentState } from "./studio/agentState";
import {
  agentAttachable,
  agentLine,
  canStartSession,
  headerTag,
  sessionIsLive,
} from "./studio/ticketPane";
import { SessionHeader } from "./session/SessionHeader";
import { SessionTabBar } from "./session/SessionTabBar";
import { SessionTabPanels } from "./session/SessionTabPanels";
import { useSessionMutations } from "./session/useSessionMutations";
import { useSessionTabs } from "./session/useSessionTabs";

export type SessionViewProps = {
  ticketId: number;
  boardId: number;
  sessionIdByTicket: Record<number, number>;
  onClose: () => void;
  sizeToggle?: { maximized: boolean; toggle: () => void };
  projectName?: string;
  columnName?: string;
  asking?: boolean;
  requestedTab?: { tab: "info" | "agent"; seq: number } | null;
};

// Inner content of the session pane: the ticket header, tab bar, and tab
// body. Owns its own ticket via props (no activeTicketStore dependency) and
// publishes its terminal slot DOM nodes into the global terminalSlotStore so
// the central TerminalsRoot can portal the right PtyTerminal in.
export function SessionView({
  ticketId,
  boardId,
  sessionIdByTicket,
  onClose,
  sizeToggle,
  projectName,
  columnName,
  asking = false,
  requestedTab = null,
}: SessionViewProps) {
  const sessionId = sessionIdByTicket[ticketId] ?? null;
  const session = useSession(sessionId) ?? null;
  const spawnRequested = useAgentSpawnRequested(sessionId);
  const ticket = useTicket(ticketId);
  const { tab, setTab, hasWorktree, fileTicketQ } = useSessionTabs({
    boardId,
    ticketSlug: ticket?.slug,
    sessionId,
    session,
    asking,
    requestedTab,
  });
  // Clear any user-requested agent spawn flag when closing/switching tickets
  // so reopening a ticket later attaches passively with ?attach=existing.
  useEffect(() => {
    return () => {
      if (sessionId != null) clearAgentSpawn(sessionId);
    };
  }, [sessionId]);

  const { startMut, ensureMut, handleStartSession } = useSessionMutations({
    ticketId,
    boardId,
    session,
    sessionId,
    onClose,
  });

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

  const status = session?.status;
  const cleanedUp = session?.worktree_cleaned_at != null;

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
  const canStart = canStartSession(session, spawnRequested, isStarting);
  const handleStartFromInfo = () => {
    setTab("agent");
    handleStartSession();
  };
  const startError = ensureMut.isError
    ? formatApiError(ensureMut.error)
    : startMut.isError
      ? formatApiError(startMut.error)
      : null;

  const needsUser = fileTicketQ.data?.needs_user;
  const needsAnswer = Boolean(needsUser && !needsUser.answer);
  const agentIdleReason = !session
    ? "This ticket has no session."
    : cleanedUp
      ? "Its worktree was cleaned up after the ticket landed."
      : (agentState({
          column: columnName,
          session,
          wait: ticket?.progress?.wait,
          needsAnswer,
        })?.reason ?? `Its session is ${session.status}.`);

  return (
    <div data-session-view className="flex h-full min-h-0 flex-col bg-bg">
      <SessionHeader
        metaTag={studioMetaTag}
        ticketId={ticketId}
        ticketTitle={ticket?.title}
        progress={ticket?.progress}
        session={session}
        columnName={columnName}
        needsAnswer={needsAnswer}
        onClose={onClose}
        sizeToggle={sizeToggle}
      />
      <SessionTabBar tab={tab} setTab={setTab} />
      <SessionTabPanels
        tab={tab}
        session={session}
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
        canStart={canStart}
        onStart={handleStartSession}
        onStartFromInfo={handleStartFromInfo}
        ticketId={ticketId}
        boardId={boardId}
        columnName={columnName}
      />
    </div>
  );
}
