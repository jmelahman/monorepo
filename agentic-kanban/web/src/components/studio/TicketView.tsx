import { useQuery } from "@tanstack/react-query";
import { queryKeys } from "@/api/keys";
import { fetchBoardStructure, useTicket } from "@/store";
import { SessionView } from "../SessionView";
import { ticketKey } from "../studioHelpers";

// TicketPane is the Studio ticket view shared by the desktop Ticket main view
// and the phone's full-screen ticket drill-in.
export function TicketPane({
  boardId,
  ticketId,
  projectName,
  waitingTickets,
  requestedTab,
  onClose,
  sizeToggle,
}: {
  boardId: number;
  ticketId: number;
  projectName: string;
  waitingTickets: ReadonlySet<string>;
  requestedTab: { tab: "info" | "agent"; seq: number } | null;
  onClose: () => void;
  sizeToggle?: { maximized: boolean; toggle: () => void };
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
  const asking = Boolean(ticket?.slug && waitingTickets.has(ticketKey(boardId, ticket.slug)));

  return (
    <SessionView
      ticketId={ticketId}
      boardId={boardId}
      sessionIdByTicket={s.sessionIdByTicket}
      onClose={onClose}
      sizeToggle={sizeToggle}
      projectName={projectName}
      columnName={columnName}
      asking={asking}
      requestedTab={requestedTab}
    />
  );
}
