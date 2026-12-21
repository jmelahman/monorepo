import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import type { Board } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { fetchBoardStructure } from "@/store";
import { NewTicketModal } from "./NewTicketModal";
import { defaultTicketColumn } from "./studio/boardColumns";
import { newTicketBoardFor } from "./studioHelpers";
import { StudioOverview } from "./StudioOverview";

// PhoneTickets is the phone's ticket list: project tabs and ticket rows from
// the Studio sidebar, with a New ticket action and a Back button to the
// director home screen.
export function PhoneTickets({
  boards,
  director,
  waitingTickets,
  onBack,
  onSelectTicket,
}: {
  boards: Board[];
  director: Board | null;
  waitingTickets: ReadonlySet<string>;
  onBack: () => void;
  onSelectTicket: (boardId: number, ticketId: number) => void;
}) {
  const [newTicketOpen, setNewTicketOpen] = useState(false);
  const [selectedProject, setSelectedProject] = useState("all");
  const targetBoardId = newTicketBoardFor(boards, director, selectedProject)?.id ?? null;
  const target = useQuery({
    queryKey: queryKeys.board(targetBoardId ?? 0),
    queryFn: () => fetchBoardStructure(targetBoardId!),
    enabled: newTicketOpen && targetBoardId != null,
  });

  return (
    <div className="flex h-full min-h-0 flex-col bg-bg">
      <header className="flex h-12 shrink-0 items-center gap-4 border-b border-border px-[18px]">
        <button
          type="button"
          onClick={onBack}
          aria-label="Back to director"
          className="font-mono text-[12px] text-accent-500 hover:text-fg"
        >
          Back
        </button>
        <span className="font-mono text-[12px] uppercase tracking-[0.08em] text-fg">Tickets</span>
        <button
          type="button"
          onClick={() => setNewTicketOpen(true)}
          className="ml-auto border border-accent-500 bg-accent-500/10 px-2.5 py-1 font-mono text-[12px] text-accent-500 hover:bg-accent-500/15"
        >
          New ticket
        </button>
      </header>
      <div className="min-h-0 flex-1">
        <StudioOverview
          boards={boards}
          director={director}
          selectedProject={selectedProject}
          onSelectProject={setSelectedProject}
          waitingTickets={waitingTickets}
          selectedTicketId={null}
          onSelectTicket={(boardId, ticketId) => onSelectTicket(boardId, ticketId)}
        />
      </div>
      {newTicketOpen && (
        <NewTicketModal
          boardId={targetBoardId}
          columnId={defaultTicketColumn(target.data?.columns ?? [])?.id ?? null}
          onClose={() => setNewTicketOpen(false)}
          onCreated={(ticketId, boardId) => onSelectTicket(boardId, ticketId)}
        />
      )}
    </div>
  );
}
