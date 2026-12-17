import { useState } from "react";
import type { Board } from "@/api/client";
import { NewTicketModal } from "./NewTicketModal";
import { StudioOverview } from "./StudioOverview";

// PhoneTickets is the phone's ticket list: project tabs and ticket rows from
// the Studio sidebar, with a New ticket action and a Back button to the
// director home screen.
export function PhoneTickets({
  boards,
  director,
  waitingSlugs,
  onBack,
  onSelectTicket,
}: {
  boards: Board[];
  director: Board | null;
  waitingSlugs: ReadonlySet<string>;
  onBack: () => void;
  onSelectTicket: (boardId: number, ticketId: number) => void;
}) {
  const [newTicketOpen, setNewTicketOpen] = useState(false);

  return (
    <div className="flex h-full min-h-0 flex-col bg-bg">
      <header className="flex h-12 shrink-0 items-center gap-4 border-b border-border px-[18px]">
        <button
          type="button"
          onClick={onBack}
          aria-label="Back to director"
          className="font-mono text-[12px] text-fg-muted hover:text-fg"
        >
          Back
        </button>
        <span className="font-mono text-[12px] uppercase tracking-[0.08em] text-fg">Tickets</span>
        <button
          type="button"
          onClick={() => setNewTicketOpen(true)}
          className="ml-auto border border-border-strong px-2.5 py-1 font-mono text-[12px] text-fg hover:border-accent-500 hover:bg-surface-2"
        >
          New ticket
        </button>
      </header>
      <div className="min-h-0 flex-1">
        <StudioOverview
          boards={boards}
          director={director}
          waitingSlugs={waitingSlugs}
          selectedTicketId={null}
          onSelectTicket={(boardId, ticketId) => onSelectTicket(boardId, ticketId)}
        />
      </div>
      {newTicketOpen && (
        <NewTicketModal
          defaultBoardId={boards[0]?.id ?? null}
          onClose={() => setNewTicketOpen(false)}
          onCreated={(ticketId, boardId) => onSelectTicket(boardId, ticketId)}
        />
      )}
    </div>
  );
}
