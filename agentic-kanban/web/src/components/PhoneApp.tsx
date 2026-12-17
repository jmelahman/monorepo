import { useEffect, useMemo, useState } from "react";
import type { Board } from "@/api/client";
import { openTicketRequestStore, useScalarStore } from "@/store";
import { PhoneStudio } from "./PhoneStudio";
import { PhoneTickets } from "./PhoneTickets";
import { projectLabel } from "./studioHelpers";
import { TicketPane } from "./studio/TicketView";
import { useInbox } from "./studio/useInbox";

type PhoneScreen =
  | { kind: "home" }
  | { kind: "tickets" }
  | { kind: "ticket"; boardId: number; ticketId: number; from: "home" | "tickets" };

// PhoneApp is the phone layout: PhoneStudio is the home screen with its
// composer; Tickets opens the ticket list, and a tapped ticket (or a
// notification link) opens the same TicketPane as desktop, full screen.
export function PhoneApp({
  boards,
  projectBoards,
  director,
  onOpenSettings,
}: {
  boards: Board[];
  projectBoards: Board[];
  director: Board | null;
  onOpenSettings: () => void;
}) {
  const [screen, setScreen] = useState<PhoneScreen>({ kind: "home" });
  const inboxQ = useInbox(director?.id ?? 0, true);
  const inbox = useMemo(() => inboxQ.data ?? [], [inboxQ.data]);
  const waitingSlugs = useMemo(() => new Set(inbox.map((q) => q.slug)), [inbox]);

  // A tapped notification or deep link asks for a ticket.
  const openRequest = useScalarStore(openTicketRequestStore);
  useEffect(() => {
    if (!openRequest) return;
    setScreen({
      kind: "ticket",
      boardId: openRequest.boardId,
      ticketId: openRequest.ticketId,
      from: "home",
    });
    openTicketRequestStore.set(null);
  }, [openRequest]);

  if (screen.kind === "ticket") {
    const board = boards.find((b) => b.id === screen.boardId) ?? null;
    const close = () =>
      setScreen(screen.from === "tickets" ? { kind: "tickets" } : { kind: "home" });
    return (
      <div className="flex h-full min-h-0 flex-col bg-bg" data-phone-ticket>
        <TicketPane
          key={`${screen.boardId}:${screen.ticketId}`}
          boardId={screen.boardId}
          ticketId={screen.ticketId}
          projectName={board ? projectLabel(board, director) : ""}
          waitingSlugs={waitingSlugs}
          directorBoardId={director?.id}
          requestedTab={null}
          onClose={close}
        />
      </div>
    );
  }

  if (screen.kind === "tickets") {
    return (
      <PhoneTickets
        boards={projectBoards}
        director={director}
        waitingSlugs={waitingSlugs}
        onBack={() => setScreen({ kind: "home" })}
        onSelectTicket={(boardId, ticketId) =>
          setScreen({ kind: "ticket", boardId, ticketId, from: "tickets" })
        }
      />
    );
  }

  return (
    <PhoneStudio
      director={director}
      onOpenSettings={onOpenSettings}
      onOpenTickets={() => setScreen({ kind: "tickets" })}
    />
  );
}
