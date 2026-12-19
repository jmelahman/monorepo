import type { RefObject, ReactNode } from "react";
import { type MergeConfig, PR_STATE_COLOR, type PRState, type Session } from "@/api/client";
import {
  ArchiveIcon,
  CheckIcon,
  MergeIcon,
  PlayIcon,
  PlusIcon,
  PullIcon,
  RestartIcon,
  StopIcon,
  WINDOW_ICON_BUTTON_CLASS,
  XIcon,
} from "@/icons";
import { ActionButton } from "../ActionButton";
import { Button } from "../Button";
import {
  MERGE_STRATEGY_LABELS,
  type MergeStrategy,
  SYNC_STRATEGY_LABELS,
  type SyncStrategy,
} from "./sessionTabs";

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
  baseBranch: string;
  mergeConfig: MergeConfig;
  syncStrategies: SyncStrategy[];
  mergeStrategies: MergeStrategy[];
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
  syncPending: boolean;
  onSync: (strategy: SyncStrategy) => void;
  syncMenuOpen: boolean;
  syncMenuRef: RefObject<HTMLDivElement | null>;
  onToggleSyncMenu: () => void;
  mergePending: boolean;
  onMerge: (strategy: MergeStrategy) => void;
  mergeMenuOpen: boolean;
  mergeMenuRef: RefObject<HTMLDivElement | null>;
  onToggleMergeMenu: () => void;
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
  baseBranch,
  mergeConfig,
  syncStrategies,
  mergeStrategies,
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
  syncPending,
  onSync,
  syncMenuOpen,
  syncMenuRef,
  onToggleSyncMenu,
  mergePending,
  onMerge,
  mergeMenuOpen,
  mergeMenuRef,
  onToggleMergeMenu,
  archivePending,
  onArchive,
  donePending,
  onDone,
}: SessionHeaderProps) {
  const status = session?.status;

  const renderHeaderContent = ({
    compact,
    interactive,
  }: {
    compact: boolean;
    interactive: boolean;
  }): ReactNode => (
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
        {session && syncStrategies.length === 1 && (
          <ActionButton
            compact={compact}
            variant="neutral"
            pending={syncPending}
            onClick={() => onSync(syncStrategies[0])}
            icon={<PullIcon />}
            idleLabel={`${SYNC_STRATEGY_LABELS[syncStrategies[0]]} ${baseBranch}`}
            pendingLabel="syncing…"
            ariaLabel={`${SYNC_STRATEGY_LABELS[syncStrategies[0]]} ${baseBranch}`}
            title={`update from ${baseBranch}`}
          />
        )}
        {session && syncStrategies.length > 1 && (
          <div className="relative" ref={interactive ? syncMenuRef : undefined}>
            <ActionButton
              compact={compact}
              variant="neutral"
              pending={syncPending}
              onClick={onToggleSyncMenu}
              icon={<PullIcon />}
              idleLabel="sync ▾"
              pendingLabel="syncing…"
              ariaLabel="sync"
              title={`update from ${baseBranch}`}
              compactTitle={`update from ${baseBranch}`}
            />
            {interactive && syncMenuOpen && (
              <div className="absolute right-0 top-full z-(--z-raised) mt-1 w-56 rounded border border-border bg-surface p-1 text-xs shadow-lg">
                {syncStrategies.map((s) => (
                  <Button
                    key={s}
                    variant="ghost"
                    className="block w-full text-left"
                    onClick={() => onSync(s)}
                  >
                    {SYNC_STRATEGY_LABELS[s]} <span className="font-mono">{baseBranch}</span>
                  </Button>
                ))}
              </div>
            )}
          </div>
        )}
        {session && mergeStrategies.length === 1 && (
          <ActionButton
            compact={compact}
            variant="neutral"
            pending={mergePending}
            onClick={() => onMerge(mergeStrategies[0])}
            icon={<MergeIcon />}
            idleLabel={MERGE_STRATEGY_LABELS[mergeStrategies[0]]}
            pendingLabel="merging…"
            ariaLabel={MERGE_STRATEGY_LABELS[mergeStrategies[0]]}
            title={`integrate into ${baseBranch}`}
          />
        )}
        {session && mergeStrategies.length > 1 && (
          <div className="relative" ref={interactive ? mergeMenuRef : undefined}>
            <ActionButton
              compact={compact}
              variant="neutral"
              pending={mergePending}
              onClick={onToggleMergeMenu}
              icon={<MergeIcon />}
              idleLabel="merge ▾"
              pendingLabel="merging…"
              ariaLabel="merge"
              title={`integrate into ${baseBranch}`}
              compactTitle={`integrate into ${baseBranch}`}
            />
            {interactive && mergeMenuOpen && (
              <div className="absolute right-0 top-full z-(--z-raised) mt-1 w-64 rounded border border-border bg-surface p-1 text-xs shadow-lg">
                {mergeStrategies.map((s) => (
                  <Button
                    key={s}
                    variant="ghost"
                    className="block w-full text-left"
                    onClick={() => onMerge(s)}
                  >
                    {MERGE_STRATEGY_LABELS[s]}
                    {s === mergeConfig.default_strategy && (
                      <span className="ml-1 text-fg-muted">(default)</span>
                    )}
                  </Button>
                ))}
              </div>
            )}
          </div>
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
        {renderHeaderContent({ compact, interactive: true })}
      </div>
      <div
        ref={headerGhostRef}
        aria-hidden
        className="pointer-events-none invisible absolute left-0 top-0 flex items-center gap-2 whitespace-nowrap px-3 py-2 text-sm"
      >
        {renderHeaderContent({ compact: false, interactive: false })}
      </div>
    </>
  );
}
