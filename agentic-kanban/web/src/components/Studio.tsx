import { useQuery } from "@tanstack/react-query";
import { useEffect, useMemo, useState } from "react";
import { api, type Board } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { useMediaQuery } from "@/hooks/useMediaQuery";
import { fetchBoardStructure, openTicketRequestStore, useScalarStore } from "@/store";
import {
  DirectorAgentSwitch,
  DirectorPanel,
  type LocalDirectorEntry,
  useInbox,
} from "./DirectorDrawer";
import { BoardTree } from "./Overview/BoardTree";
import { NewTicketModal } from "./Overview/NewTicketModal";
import { Overview } from "./Overview/Overview";
import { SessionView } from "./SessionView";

const DIRECTOR_OPEN_KEY = "studio.director.open";
const DIRECTOR_BOARD_KEY = "studio.director.board";
const ACTIVE_KEY = "studio.active";

type Active = { boardId: number; ticketId: number };

function readJSON<T>(key: string, fallback: T): T {
  try {
    const raw = localStorage.getItem(key);
    return raw == null ? fallback : (JSON.parse(raw) as T);
  } catch {
    return fallback;
  }
}

function writeJSON(key: string, value: unknown) {
  try {
    localStorage.setItem(key, JSON.stringify(value));
  } catch {
    // ignore
  }
}

// directors are the boards that run a director: each repo's root board, which
// also runs the boards in that repo's project directories, or each board of a
// repo that has no root board.
function directors(boards: Board[]): Board[] {
  const withRepo = boards.filter((b) => b.repo_path);
  return withRepo.filter(
    (b) => !b.project_dir || !withRepo.some((o) => o.repo_path === b.repo_path && !o.project_dir),
  );
}

// directorBoard picks whose director the studio talks to: the one the user
// chose, else a repo-root board (the monorepo's), else the first.
function directorBoard(all: Board[], chosen: number | null): Board | null {
  return all.find((b) => b.id === chosen) ?? all.find((b) => !b.project_dir) ?? all[0] ?? null;
}

// Studio is the main desktop view in three panels: the director, an overview
// of every board's tickets, and the ticket being worked on with its agent,
// terminal, diff, tasks and info. The director collapses to a strip.
export function Studio({
  chosenDirector,
  onChooseDirector,
  waitingSignal = 0,
}: {
  chosenDirector?: number | null;
  onChooseDirector?: (id: number | null) => void;
  waitingSignal?: number;
} = {}) {
  const isMobile = useMediaQuery("(max-width: 639px)");
  if (isMobile) return <Overview />;
  return (
    <DesktopStudio
      chosenDirector={chosenDirector}
      onChooseDirector={onChooseDirector}
      waitingSignal={waitingSignal}
    />
  );
}

function DesktopStudio({
  chosenDirector,
  onChooseDirector,
  waitingSignal,
}: {
  chosenDirector?: number | null;
  onChooseDirector?: (id: number | null) => void;
  waitingSignal: number;
}) {
  const boardsQ = useQuery({ queryKey: queryKeys.boards, queryFn: api.listBoards });
  const [dirOpen, setDirOpen] = useState(() => readJSON(DIRECTOR_OPEN_KEY, true));
  const [localChosen, setLocalChosen] = useState<number | null>(() =>
    readJSON(DIRECTOR_BOARD_KEY, null),
  );
  const chosen = chosenDirector !== undefined ? chosenDirector : localChosen;
  const setChosen = (id: number) => {
    setLocalChosen(id);
    onChooseDirector?.(id);
  };
  const [active, setActive] = useState<Active | null>(() => readJSON(ACTIVE_KEY, null));
  const [newTicketOpen, setNewTicketOpen] = useState(false);

  useEffect(() => writeJSON(DIRECTOR_OPEN_KEY, dirOpen), [dirOpen]);
  useEffect(() => writeJSON(DIRECTOR_BOARD_KEY, chosen), [chosen]);
  useEffect(() => writeJSON(ACTIVE_KEY, active), [active]);

  useEffect(() => {
    if (waitingSignal > 0) setDirOpen(true);
  }, [waitingSignal]);

  // A tapped notification asks for a ticket.
  const openRequest = useScalarStore(openTicketRequestStore);
  useEffect(() => {
    if (!openRequest) return;
    setActive(openRequest);
    openTicketRequestStore.set(null);
  }, [openRequest]);

  const boards = boardsQ.data ?? [];
  const withDirector = directors(boards);
  const director = directorBoard(withDirector, chosen);
  // A ticket on a board that's gone stays closed.
  const shown = active && boards.some((b) => b.id === active.boardId) ? active : null;
  const openIds = useMemo(() => new Set(shown ? [shown.ticketId] : []), [shown]);

  return (
    <div className="flex h-full min-w-0 bg-bg">
      <aside
        aria-label="Overview"
        className="flex h-full w-[360px] shrink-0 flex-col border-r border-border bg-bg"
      >
        <BoardTree
          onOpenTicket={(boardId, ticketId) => setActive({ boardId, ticketId })}
          openTicketIds={openIds}
          onNewTicket={() => setNewTicketOpen(true)}
          repo={director?.project_dir === "" ? director : null}
        />
      </aside>
      <section aria-label="Ticket" className="min-w-0 flex-1 bg-bg">
        {shown ? (
          <TicketPane
            key={`${shown.boardId}:${shown.ticketId}`}
            boardId={shown.boardId}
            ticketId={shown.ticketId}
            onClose={() => setActive(null)}
          />
        ) : (
          <div className="flex h-full items-center justify-center text-sm text-fg-muted">
            Pick a ticket from the overview.
          </div>
        )}
      </section>
      {director && (
        <DirectorColumn
          director={director}
          withDirector={withDirector}
          open={dirOpen}
          onOpenChange={setDirOpen}
          onChoose={setChosen}
        />
      )}
      {newTicketOpen && (
        <NewTicketModal
          defaultBoardId={shown?.boardId ?? null}
          onClose={() => setNewTicketOpen(false)}
          onCreated={(ticketId, boardId) => setActive({ boardId, ticketId })}
        />
      )}
    </div>
  );
}

// DirectorColumn owns the right-edge director pane and its collapsed strip.
function DirectorColumn({
  director,
  withDirector,
  open,
  onOpenChange,
  onChoose,
}: {
  director: Board;
  withDirector: Board[];
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onChoose: (id: number) => void;
}) {
  const waiting = useInbox(director.id, open).data?.length ?? 0;
  const [localLog, setLocalLog] = useState<LocalDirectorEntry[]>([]);

  const appendLog = (entry: Omit<LocalDirectorEntry, "id">) => {
    setLocalLog((prev) => [...prev, { ...entry, id: `${Date.now()}-${prev.length}` }]);
  };

  useEffect(() => {
    const base = document.title.replace(/^\(\d+\) /, "");
    document.title = waiting > 0 ? `(${waiting}) ${base}` : base;
    return () => {
      document.title = base;
    };
  }, [waiting]);

  if (!open) {
    return <DirectorStrip waiting={waiting} onOpen={() => onOpenChange(true)} />;
  }

  return (
    <aside
      aria-label="Director"
      className="flex h-full w-[380px] shrink-0 flex-col border-l border-border bg-bg"
    >
      <div className="flex h-[44px] shrink-0 items-center gap-2.5 border-b border-border pl-5 pr-4">
        <span className="font-mono text-[12px] uppercase tracking-[0.08em] text-fg">Director</span>
        <DirectorAgentSwitch
          boardId={director.id}
          onSwapped={(next) =>
            appendLog({
              you: `switch to ${next === "agy" ? "Antigravity" : "Claude Code"}`,
              dir: "Picked up from the board, roadmap and brief. Nothing lost.",
            })
          }
        />
        {withDirector.length > 1 && (
          <select
            aria-label="Whose director"
            className="h-7 min-w-0 cursor-pointer border border-border-strong bg-surface px-2 font-mono text-[11px] text-fg"
            value={director.id}
            onChange={(e) => onChoose(Number(e.target.value))}
          >
            {withDirector.map((b) => (
              <option key={b.id} value={b.id}>
                {b.name}
              </option>
            ))}
          </select>
        )}
        <button
          type="button"
          className="ml-auto font-mono text-[12px] text-fg-muted hover:text-fg"
          onClick={() => onOpenChange(false)}
        >
          Hide
        </button>
      </div>
      <DirectorPanel boardId={director.id} localLog={localLog} onAppendLog={appendLog} />
    </aside>
  );
}

// DirectorStrip is the hidden director on the right edge: a thin strip showing
// the waiting count and vertical Director label.
function DirectorStrip({ waiting, onOpen }: { waiting: number; onOpen: () => void }) {
  return (
    <button
      type="button"
      onClick={onOpen}
      aria-label={waiting ? `Show the director, ${waiting} waiting` : "Show the director"}
      className="flex h-full w-10 shrink-0 flex-col items-center gap-[14px] border-l border-border bg-bg pt-4 text-fg-muted hover:text-fg"
    >
      {waiting > 0 && <span className="font-mono text-[12px] text-fg">{waiting}</span>}
      <span className="font-mono text-[12px] uppercase tracking-[0.1em] [writing-mode:vertical-rl]">
        Director
      </span>
    </button>
  );
}

function TicketPane({
  boardId,
  ticketId,
  onClose,
}: {
  boardId: number;
  ticketId: number;
  onClose: () => void;
}) {
  const boardQ = useQuery({
    queryKey: queryKeys.board(boardId),
    queryFn: () => fetchBoardStructure(boardId),
  });
  const s = boardQ.data;
  if (!s) {
    return (
      <div className="flex h-full items-center justify-center text-sm text-fg-muted">
        Loading the ticket…
      </div>
    );
  }
  return (
    <SessionView
      ticketId={ticketId}
      boardId={boardId}
      baseBranch={s.board.base_branch}
      mergeConfig={s.merge_config}
      syncConfig={s.sync_config}
      sessionIdByTicket={s.sessionIdByTicket}
      onClose={onClose}
    />
  );
}
