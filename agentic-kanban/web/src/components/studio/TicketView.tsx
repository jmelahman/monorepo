import { useQuery } from "@tanstack/react-query";
import { queryKeys } from "@/api/keys";
import { fetchBoardStructure, useTicket } from "@/store";
import { SessionView } from "../SessionView";
import { WINDOW_ICON_BUTTON_CLASS, WindowMaximizeIcon } from "@/icons";

// TicketPane is the Studio ticket view shared by the desktop Ticket main view
// and the phone's full-screen ticket drill-in.
export function TicketPane({
  boardId,
  ticketId,
  projectName,
  waitingSlugs,
  directorBoardId,
  requestedTab,
  onClose,
  onExpand,
}: {
  boardId: number;
  ticketId: number;
  projectName: string;
  waitingSlugs: ReadonlySet<string>;
  directorBoardId?: number;
  requestedTab: { tab: "info" | "agent"; openLab: boolean; seq: number } | null;
  onClose: () => void;
  onExpand?: () => void;
}) {
  const boardQ = useQuery({
    queryKey: queryKeys.board(boardId),
    queryFn: () => fetchBoardStructure(boardId),
  });
  const ticket = useTicket(ticketId);
  const s = boardQ.data;
  if (!s) {
    return (
      <div className="flex h-full items-center justify-center text-sm text-fg-muted">
        Loading the ticket…
      </div>
    );
  }
  const columnName = s.columns.find((c) => c.id === ticket?.column_id)?.name ?? "";
  const asking = Boolean(ticket?.slug && waitingSlugs.has(ticket.slug));

  return (
    <SessionView
      ticketId={ticketId}
      boardId={boardId}
      baseBranch={s.board.base_branch}
      mergeConfig={s.merge_config}
      syncConfig={s.sync_config}
      sessionIdByTicket={s.sessionIdByTicket}
      onClose={onClose}
      headerExtras={
        onExpand ? (
          <button
            type="button"
            onClick={onExpand}
            aria-label="Expand"
            title="Open the full-width ticket view"
            className={WINDOW_ICON_BUTTON_CLASS}
          >
            <WindowMaximizeIcon size={16} />
          </button>
        ) : undefined
      }
      studioMode
      projectName={projectName}
      columnName={columnName}
      asking={asking}
      directorBoardId={directorBoardId}
      requestedTab={requestedTab}
    />
  );
}
