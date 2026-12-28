import type { Session, TicketProgress } from "@/api/client";
import { WINDOW_ICON_BUTTON_CLASS, WindowMaximizeIcon, WindowRestoreIcon, XIcon } from "@/icons";
import { TicketProgressChip } from "../Ticket";

export function SessionHeader({
  metaTag,
  ticketId,
  ticketTitle,
  progress,
  session,
  columnName,
  needsAnswer,
  onClose,
  sizeToggle,
}: {
  metaTag: string;
  ticketId: number;
  ticketTitle: string | undefined;
  progress?: TicketProgress | null;
  session?: Pick<
    Session,
    "id" | "status" | "activity" | "agent_exit_code" | "harness" | "model" | "started_at"
  > | null;
  columnName?: string;
  needsAnswer?: boolean;
  onClose: () => void;
  sizeToggle?: { maximized: boolean; toggle: () => void };
}) {
  return (
    <header className="flex items-start gap-3 px-5 pt-3">
      <div className="min-w-0 flex-1">
        <div className="flex min-w-0 items-center gap-2">
          {metaTag && (
            <div className="min-w-0 truncate font-mono text-[11px] font-medium tracking-[0.04em] text-fg-dim">
              {metaTag}
            </div>
          )}
          <TicketProgressChip
            progress={progress}
            session={session}
            column={columnName}
            needsAnswer={needsAnswer}
          />
        </div>
        <div className="mt-0.5 truncate text-[19px] font-medium text-fg">
          {ticketTitle ?? `#${ticketId}`}
        </div>
      </div>
      <div className="flex shrink-0 items-center gap-1">
        {sizeToggle && (
          <button
            type="button"
            onClick={sizeToggle.toggle}
            aria-label={sizeToggle.maximized ? "Restore ticket" : "Maximize ticket"}
            title={sizeToggle.maximized ? "Restore ticket to sidebar" : "Maximize ticket"}
            className={WINDOW_ICON_BUTTON_CLASS}
          >
            {sizeToggle.maximized ? (
              <WindowRestoreIcon size={16} />
            ) : (
              <WindowMaximizeIcon size={16} />
            )}
          </button>
        )}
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
    </header>
  );
}
