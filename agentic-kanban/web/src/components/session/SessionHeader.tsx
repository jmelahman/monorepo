import type { RefObject, ReactNode } from "react";
import { PR_STATE_COLOR, type PRState, type Session } from "@/api/client";
import {
  ArchiveIcon,
  CheckIcon,
  PlayIcon,
  PlusIcon,
  RestartIcon,
  StopIcon,
  WINDOW_ICON_BUTTON_CLASS,
  XIcon,
} from "@/icons";
import { ActionButton } from "../ActionButton";
import { Button } from "../Button";

type SessionHeaderProps = {
  studioMode: boolean;
  studioMetaTag: string;
  ticketId: number;
  ticketTitle: string | undefined;
  session: Session | null;
  headerExtras?: ReactNode;
  onClose: () => void;
  headerRef: RefObject<HTMLDivElement | null>;
  headerGhostRef: RefObject<HTMLDivElement | null>;
  compact: boolean;
  canStart: boolean;
  isRunning: boolean;
  ensurePending: boolean;
  onCreateSession: () => void;
  startPending: boolean;
  onStart: () => void;
  stopPending: boolean;
  onStop: () => void;
  restartPending: boolean;
  onRestart: () => void;
  archivePending: boolean;
  onArchive: () => void;
  donePending: boolean;
  onDone: () => void;
};

export function SessionHeader({
  studioMode,
  studioMetaTag,
  ticketId,
  ticketTitle,
  session,
  headerExtras,
  onClose,
  headerRef,
  headerGhostRef,
  compact,
  canStart,
  isRunning,
  ensurePending,
  onCreateSession,
  startPending,
  onStart,
  stopPending,
  onStop,
  restartPending,
  onRestart,
  archivePending,
  onArchive,
  donePending,
  onDone,
}: SessionHeaderProps) {
  const status = session?.status;

  const renderHeaderContent = ({ compact }: { compact: boolean }): ReactNode => (
    <>
      <span className="min-w-0 truncate font-medium">{ticketTitle}</span>
      <span className="whitespace-nowrap text-fg-muted">#{ticketId}</span>
      {session?.pr_number != null && session.pr_url && (
        <a
          href={session.pr_url}
          target="_blank"
          rel="noreferrer"
          className={`hover:underline ${
            session.pr_state
              ? (PR_STATE_COLOR[session.pr_state as PRState] ?? "text-fg-muted")
              : "text-fg-muted"
          }`}
          title={session.pr_state ? `PR ${session.pr_state}` : "pull request"}
        >
          #{session.pr_number}
        </a>
      )}
      <div className="ml-auto flex gap-2">
        {!session && (
          <ActionButton
            compact={compact}
            variant="primary"
            pending={ensurePending}
            onClick={onCreateSession}
            icon={<PlusIcon />}
            idleLabel="create session"
            pendingLabel="creating session…"
            ariaLabel="create session"
          />
        )}
        {canStart && (
          <ActionButton
            compact={compact}
            variant="primary"
            pending={startPending || status === "starting"}
            onClick={onStart}
            icon={<PlayIcon />}
            idleLabel="start"
            pendingLabel="starting…"
            ariaLabel="start"
          />
        )}
        {session && isRunning && (
          <ActionButton
            compact={compact}
            variant="secondary"
            pending={stopPending || status === "stopping"}
            onClick={onStop}
            icon={<StopIcon />}
            idleLabel="stop"
            pendingLabel="stopping…"
            ariaLabel="stop"
          />
        )}
        {session && isRunning && (
          <ActionButton
            compact={compact}
            variant="neutral"
            pending={restartPending}
            onClick={onRestart}
            icon={<RestartIcon />}
            idleLabel="restart container"
            pendingLabel="restarting…"
            ariaLabel="restart container"
            title="restart container"
          />
        )}
        <ActionButton
          compact={compact}
          variant="neutral"
          pending={archivePending}
          onClick={onArchive}
          icon={<ArchiveIcon />}
          idleLabel="archive"
          pendingLabel="archiving…"
          ariaLabel="archive"
        />
        <ActionButton
          compact={compact}
          variant="primary"
          pending={donePending}
          onClick={onDone}
          icon={<CheckIcon />}
          idleLabel="done"
          pendingLabel="finishing…"
          ariaLabel="done"
          title="mark as done"
          compactTitle="mark as done"
        />
        {headerExtras}
        <Button
          variant="neutral"
          size="icon"
          onClick={onClose}
          aria-label="Close session"
          title="Close session"
        >
          <XIcon />
        </Button>
      </div>
    </>
  );

  return studioMode ? (
    <div className="flex items-start gap-3 px-5 pt-3">
      <div className="min-w-0 flex-1">
        {studioMetaTag && (
          <div className="truncate font-mono text-[11px] font-medium tracking-[0.04em] text-fg-dim">
            {studioMetaTag}
          </div>
        )}
        <div className="mt-0.5 truncate text-[19px] font-medium text-fg">
          {ticketTitle ?? `#${ticketId}`}
        </div>
      </div>
      <div className="flex shrink-0 items-center gap-1">
        {headerExtras}
        <button
          type="button"
          onClick={onClose}
          aria-label="Close ticket"
          title="Close ticket (Ctrl+Shift+W)"
          className={WINDOW_ICON_BUTTON_CLASS}
        >
          <XIcon size={16} />
        </button>
      </div>
    </div>
  ) : (
    <>
      <div
        ref={headerRef}
        className="flex items-center gap-2 border-b border-border px-3 py-2 text-sm"
      >
        {renderHeaderContent({ compact })}
      </div>
      <div
        ref={headerGhostRef}
        aria-hidden
        className="pointer-events-none invisible absolute left-0 top-0 flex items-center gap-2 whitespace-nowrap px-3 py-2 text-sm"
      >
        {renderHeaderContent({ compact: false })}
      </div>
    </>
  );
}
