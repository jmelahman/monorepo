import { WINDOW_ICON_BUTTON_CLASS, WindowMaximizeIcon, XIcon } from "@/icons";

export function SessionHeader({
  metaTag,
  ticketId,
  ticketTitle,
  onClose,
  onExpand,
}: {
  metaTag: string;
  ticketId: number;
  ticketTitle: string | undefined;
  onClose: () => void;
  onExpand?: () => void;
}) {
  return (
    <header className="flex items-start gap-3 px-5 pt-3">
      <div className="min-w-0 flex-1">
        {metaTag && (
          <div className="truncate font-mono text-[11px] font-medium tracking-[0.04em] text-fg-dim">
            {metaTag}
          </div>
        )}
        <div className="mt-0.5 truncate text-[19px] font-medium text-fg">
          {ticketTitle ?? `#${ticketId}`}
        </div>
      </div>
      <div className="flex shrink-0 items-center gap-1">
        {onExpand && (
          <button
            type="button"
            onClick={onExpand}
            aria-label="Expand"
            title="Open the full-width ticket view"
            className={WINDOW_ICON_BUTTON_CLASS}
          >
            <WindowMaximizeIcon size={16} />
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
