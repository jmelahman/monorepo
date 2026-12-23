import { useEffect, useMemo, useState } from "react";
import type { Board } from "@/api/client";
import { useBoardSubscription } from "@/hooks/useBoardSubscription";
import { openTicketRequestStore, useScalarStore } from "@/store";
import { InsightsView } from "./insights/InsightsView";
import { PhoneStudio } from "./PhoneStudio";
import { PhoneTickets } from "./PhoneTickets";
import { projectLabel, ticketKey } from "./studioHelpers";
import type { ProjectOption } from "./studio/TopBar";
import { TicketPane } from "./studio/TicketView";
import { useInbox } from "./studio/useInbox";

type PhoneScreen =
  | { kind: "home" }
  | { kind: "tickets" }
  | { kind: "insights" }
  | { kind: "ticket"; boardId: number; ticketId: number; from: "home" | "tickets" };

// PhoneApp is the phone layout: PhoneStudio is the home screen with its
// composer; Tickets opens the ticket list, and a tapped ticket (or a
// notification link) opens the same TicketPane as desktop, full screen.
// PhoneStudio stays mounted while hidden so the composer draft and its local
// question state survive navigating away and back.
export function PhoneApp({
  boards,
  projectBoards,
  projects,
  director,
  onOpenSettings,
  onOpenTargets,
}: {
  boards: Board[];
  projectBoards: Board[];
  projects: ProjectOption[];
  director: Board | null;
  onOpenSettings: () => void;
  onOpenTargets: () => void;
}) {
  const [screen, setScreen] = useState<PhoneScreen>({ kind: "home" });
  const inboxQ = useInbox(true);
  const inbox = useMemo(() => inboxQ.data ?? [], [inboxQ.data]);
  const waitingTickets = useMemo(
    () => new Set(inbox.map((q) => ticketKey(q.board_id, q.slug))),
    [inbox],
  );

  // Keep live updates coming while the ticket pane is open and PhoneTickets'
  // own board subscriptions are unmounted.
  useBoardSubscription(screen.kind === "ticket" ? screen.boardId : null);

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

  const board =
    screen.kind === "ticket" ? (boards.find((b) => b.id === screen.boardId) ?? null) : null;

  return (
    <div className="relative flex h-full min-h-0 flex-col bg-bg">
      <div className={screen.kind === "home" ? "flex min-h-0 flex-1 flex-col" : "hidden"}>
        <PhoneStudio
          director={director}
          onOpenSettings={onOpenSettings}
          onOpenTickets={() => setScreen({ kind: "tickets" })}
          onOpenInsights={() => setScreen({ kind: "insights" })}
          onOpenTicket={(boardId, ticketId) =>
            setScreen({ kind: "ticket", boardId, ticketId, from: "home" })
          }
        />
      </div>

      {screen.kind === "tickets" && (
        <div className="flex min-h-0 flex-1 flex-col">
          <PhoneTickets
            boards={projectBoards}
            director={director}
            waitingTickets={waitingTickets}
            onBack={() => setScreen({ kind: "home" })}
            onSelectTicket={(boardId, ticketId) =>
              setScreen({ kind: "ticket", boardId, ticketId, from: "tickets" })
            }
          />
        </div>
      )}

      {screen.kind === "insights" && (
        <div className="flex min-h-0 flex-1 flex-col" data-phone-insights>
          <header className="flex h-12 shrink-0 items-center gap-4 border-b border-border px-[18px]">
            <button
              type="button"
              onClick={() => setScreen({ kind: "home" })}
              aria-label="Back to director"
              className="font-mono text-[12px] text-accent-500 hover:text-fg"
            >
              Back
            </button>
          </header>
          <div className="min-h-0 flex-1">
            <InsightsView projects={projects} selectedProject="all" onOpenTargets={onOpenTargets} />
          </div>
        </div>
      )}

      {screen.kind === "ticket" && (
        <div className="flex min-h-0 flex-1 flex-col bg-bg" data-phone-ticket>
          <TicketPane
            key={`${screen.boardId}:${screen.ticketId}`}
            boardId={screen.boardId}
            ticketId={screen.ticketId}
            projectName={board ? projectLabel(board, director) : ""}
            waitingTickets={waitingTickets}
            requestedTab={null}
            onClose={() =>
              setScreen(screen.from === "tickets" ? { kind: "tickets" } : { kind: "home" })
            }
          />
        </div>
      )}
    </div>
  );
}
