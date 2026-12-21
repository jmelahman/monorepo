import type { Session } from "@/api/client";
import { InfoPanel } from "../InfoPanel";
import { TasksPanel } from "../TasksPanel";
import { DiffPanel } from "../DiffPanel";
import type { TabId } from "./sessionTabs";
import { StudioIdleState } from "./StudioIdleState";

type SessionTabPanelsProps = {
  tab: TabId;
  session: Session | null;
  hasWorktree: boolean;
  workerLine: string;
  canAttachAgent: boolean;
  canAttachShell: boolean;
  onAgentSlot: (el: HTMLDivElement | null) => void;
  onShellSlot: (el: HTMLDivElement | null) => void;
  isStarting: boolean;
  startError: string | null;
  agentIdleReason: string;
  cleanedUp: boolean;
  canStart: boolean;
  onStart: () => void;
  onStartFromInfo: () => void;
  ticketId: number;
  boardId: number;
  columnName?: string;
};

export function SessionTabPanels({
  tab,
  session,
  hasWorktree,
  workerLine,
  canAttachAgent,
  canAttachShell,
  onAgentSlot,
  onShellSlot,
  isStarting,
  startError,
  agentIdleReason,
  cleanedUp,
  canStart,
  onStart,
  onStartFromInfo,
  ticketId,
  boardId,
  columnName,
}: SessionTabPanelsProps) {
  return (
    <div className="min-h-0 flex-1 bg-bg">
      {tab === "agent" && (
        <div className="flex h-full flex-col">
          {session && (
            <div
              title={[workerLine, session.worktree_path, session.branch_name]
                .filter(Boolean)
                .join(" · ")}
              className="shrink-0 truncate border-b border-border bg-bg px-3 py-1 font-mono text-[11px] font-medium tracking-[0.04em] text-fg-dim"
            >
              {workerLine}
              {session.worktree_path && ` · ${session.worktree_path}`}
            </div>
          )}
          <div className="min-h-0 flex-1">
            {canAttachAgent ? (
              <div ref={onAgentSlot} className="h-full w-full" />
            ) : (
              <StudioIdleState
                title={
                  isStarting
                    ? "STARTING SESSION…"
                    : startError
                      ? "SESSION FAILED TO START"
                      : "NO AGENT RUNNING"
                }
                description={
                  isStarting
                    ? "Preparing the ticket's agent terminal."
                    : startError
                      ? startError
                      : `${agentIdleReason} Opening a ticket never starts an agent.`
                }
                showStart={!isStarting && !cleanedUp}
                onStart={onStart}
              />
            )}
          </div>
        </div>
      )}
      {tab === "shell" && (
        <div className="h-full">
          {canAttachShell ? (
            <div ref={onShellSlot} className="h-full w-full" />
          ) : (
            <StudioIdleState
              title={isStarting ? "STARTING SESSION…" : "NO SESSION RUNNING"}
              description={
                isStarting
                  ? "Preparing the ticket's session sandbox."
                  : "The shell runs in the ticket's session sandbox, which isn't running."
              }
              showStart={!isStarting}
              onStart={onStart}
            />
          )}
        </div>
      )}
      {tab === "diff" && <DiffPanel sessionId={session && hasWorktree ? session.id : null} />}
      {tab === "tasks" && <TasksPanel ticketId={ticketId} session={session} />}
      {tab === "info" && (
        <InfoPanel
          ticketId={ticketId}
          boardId={boardId}
          session={session}
          columnName={columnName}
          canStart={canStart}
          onStart={onStartFromInfo}
        />
      )}
    </div>
  );
}
