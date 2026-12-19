import { Suspense } from "react";
import type { Session } from "@/api/client";
import { Button } from "../Button";
import { InfoPanel } from "../InfoPanel";
import { PlansPanel } from "../PlansPanel";
import { TasksPanel } from "../TasksPanel";
import { DiffPanel } from "./diffPanel";
import type { TabId } from "./sessionTabs";
import { StudioIdleState } from "./StudioIdleState";

type SessionTabPanelsProps = {
  tab: TabId;
  session: Session | null;
  studioMode: boolean;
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
  startPending: boolean;
  onStartSession: (id: number) => void;
  onStart: () => void;
  ticketId: number;
  boardId: number;
  columnName?: string;
  asking: boolean;
  directorBoardId?: number;
  requestedTab?: { tab: "info" | "agent"; openLab: boolean; seq: number } | null;
};

export function SessionTabPanels({
  tab,
  session,
  studioMode,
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
  startPending,
  onStartSession,
  onStart,
  ticketId,
  boardId,
  columnName,
  asking,
  directorBoardId,
  requestedTab,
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
            ) : studioMode ? (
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
            ) : (
              <div className="flex items-center gap-3 px-5 py-4 text-sm text-fg-muted">
                <span>Start the session to attach the agent.</span>
                {canStart && (
                  <Button
                    variant="primary"
                    size="sm"
                    disabled={startPending}
                    onClick={() => onStartSession(session!.id)}
                  >
                    Start
                  </Button>
                )}
              </div>
            )}
          </div>
        </div>
      )}
      {tab === "shell" && (
        <div className="h-full">
          {canAttachShell ? (
            <div ref={onShellSlot} className="h-full w-full" />
          ) : studioMode ? (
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
          ) : (
            <p className="px-5 py-4 text-sm text-fg-muted">Start the session to attach a shell.</p>
          )}
        </div>
      )}
      {tab === "diff" &&
        (session && hasWorktree ? (
          <Suspense
            fallback={<p className="px-5 py-4 text-sm text-fg-muted">Loading diff viewer…</p>}
          >
            <DiffPanel session={session} />
          </Suspense>
        ) : (
          <div className="p-5">
            <div className="flex flex-col items-center gap-1.5 border border-border bg-surface/40 px-6 py-8 text-center">
              <div className="text-sm text-fg-dim">No diff yet</div>
              <div className="font-mono text-[11px] text-fg-dim">
                This ticket does not have a branch or worktree yet.
              </div>
            </div>
          </div>
        ))}
      {tab === "tasks" && (
        <TasksPanel
          ticketId={ticketId}
          session={session}
          boardId={boardId}
          studioMode={studioMode}
        />
      )}
      {tab === "plans" && session && <PlansPanel session={session} />}
      {tab === "info" && (
        <InfoPanel
          ticketId={ticketId}
          boardId={boardId}
          session={session}
          columnName={columnName}
          asking={asking}
          directorBoardId={directorBoardId}
          initialLabOpen={Boolean(requestedTab?.openLab)}
          studioMode={studioMode}
        />
      )}
    </div>
  );
}
