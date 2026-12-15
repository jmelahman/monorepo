import { useQueries, useQuery } from "@tanstack/react-query";
import { useCallback, useEffect, useMemo, useState } from "react";
import { api, type Board } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { useMediaQuery } from "@/hooks/useMediaQuery";
import { fetchBoardStructure, openTicketRequestStore, ticketStore, useScalarStore } from "@/store";
import { DirectorPanel, useInbox } from "./DirectorDrawer";
import { Overview } from "./Overview/Overview";
import { SessionView } from "./SessionView";
import {
  directorBoard,
  directors,
  ignoreNotFound,
  projectBoardsFor,
  projectLabel,
  readJSON,
  writeJSON,
} from "./studioHelpers";
import { StudioOverview } from "./StudioOverview";

const DIRECTOR_OPEN_KEY = "studio.director.open";
const DIRECTOR_BOARD_KEY = "studio.director.board";
const ACTIVE_KEY = "studio.active";
const DOCK_KEY = "studio.ticket.dock";

type Active = { boardId: number; ticketId: number };
type DockMode = "right" | "below";

// Studio is the main desktop view in three panels: overview on the left,
// ticket panel beside or below it, and the director pane on the far right edge.
export function Studio({
  chosenDirector,
  onChooseDirector,
  selectedProject,
  onSelectProject,
  waitingSignal = 0,
}: {
  chosenDirector?: number | null;
  onChooseDirector?: (id: number | null) => void;
  selectedProject?: string;
  onSelectProject?: (project: string) => void;
  waitingSignal?: number;
} = {}) {
  const isMobile = useMediaQuery("(max-width: 639px)");
  if (isMobile) return <Overview />;
  return (
    <DesktopStudio
      chosenDirector={chosenDirector}
      onChooseDirector={onChooseDirector}
      selectedProject={selectedProject}
      onSelectProject={onSelectProject}
      waitingSignal={waitingSignal}
    />
  );
}

function DesktopStudio({
  chosenDirector,
  onChooseDirector,
  selectedProject,
  onSelectProject,
  waitingSignal,
}: {
  chosenDirector?: number | null;
  onChooseDirector?: (id: number | null) => void;
  selectedProject?: string;
  onSelectProject?: (project: string) => void;
  waitingSignal: number;
}) {
  const boardsQ = useQuery({ queryKey: queryKeys.boards, queryFn: api.listBoards });
  const [dirOpen, setDirOpen] = useState(() => readJSON(DIRECTOR_OPEN_KEY, true));
  const [dirMaximized, setDirMaximized] = useState(false);
  const [dock, setDock] = useState<DockMode>(() => readJSON<DockMode>(DOCK_KEY, "right"));
  const [localChosen, setLocalChosen] = useState<number | null>(() =>
    readJSON(DIRECTOR_BOARD_KEY, null),
  );
  const chosen = chosenDirector !== undefined ? chosenDirector : localChosen;
  const setChosen = (id: number) => {
    setLocalChosen(id);
    onChooseDirector?.(id);
  };
  const [active, setActive] = useState<Active | null>(() => readJSON(ACTIVE_KEY, null));
  const [requestedTab, setRequestedTab] = useState<{
    ticketId: number;
    tab: "info" | "agent";
    openLab: boolean;
    seq: number;
  } | null>(null);

  useEffect(() => writeJSON(DIRECTOR_OPEN_KEY, dirOpen), [dirOpen]);
  useEffect(() => writeJSON(DIRECTOR_BOARD_KEY, chosen), [chosen]);
  useEffect(() => writeJSON(ACTIVE_KEY, active), [active]);
  useEffect(() => writeJSON(DOCK_KEY, dock), [dock]);

  const boards = useMemo(() => boardsQ.data ?? [], [boardsQ.data]);
  const withDirector = useMemo(() => directors(boards), [boards]);
  const director = useMemo(() => directorBoard(withDirector, chosen), [withDirector, chosen]);
  const projectBoards = useMemo(() => projectBoardsFor(boards, director), [boards, director]);

  const inboxQ = useInbox(director?.id ?? 0, dirOpen);
  const inbox = useMemo(() => inboxQ.data ?? [], [inboxQ.data]);
  const waitingSlugs = useMemo(() => new Set(inbox.map((q) => q.slug)), [inbox]);

  const labsQueries = useQueries({
    queries: projectBoards.map((b) => ({
      queryKey: queryKeys.labs(b.id),
      queryFn: () => ignoreNotFound(() => api.listLabs(b.id), []),
      retry: false,
      staleTime: 30_000,
    })),
  });
  const hasAnyLabs = labsQueries.some((q) => (q.data?.length ?? 0) > 0);

  const structures = useQueries({
    queries: projectBoards.map((b) => ({
      queryKey: queryKeys.board(b.id),
      queryFn: () => fetchBoardStructure(b.id),
    })),
  });

  const findTicketBySlug = useCallback(
    (slug: string): Active | null => {
      for (let i = 0; i < projectBoards.length; i++) {
        const st = structures[i]?.data;
        if (!st) continue;
        for (const ids of Object.values(st.ticketIdsByColumn)) {
          for (const tid of ids) {
            const t = ticketStore.get(tid);
            if (t?.slug === slug) {
              return { boardId: projectBoards[i].id, ticketId: tid };
            }
          }
        }
      }
      return null;
    },
    [projectBoards, structures],
  );

  const selectTicket = useCallback(
    (boardId: number, ticketId: number, opts?: { tab?: "info" | "agent"; openLab?: boolean }) => {
      setActive({ boardId, ticketId });
      if (opts?.tab) {
        setRequestedTab((prev) => ({
          ticketId,
          tab: opts.tab!,
          openLab: !!opts.openLab,
          seq: (prev?.seq ?? 0) + 1,
        }));
      }
    },
    [],
  );

  const focusTicketBySlug = useCallback(
    (slug: string, opts?: { tab?: "info" | "agent"; openLab?: boolean }) => {
      const match = findTicketBySlug(slug);
      if (match) {
        selectTicket(match.boardId, match.ticketId, opts);
      }
    },
    [findTicketBySlug, selectTicket],
  );

  // Header "N waiting" button opens the director and selects the first waiting ticket.
  useEffect(() => {
    if (waitingSignal <= 0) return;
    setDirOpen(true);
    const first = inbox[0];
    if (first) {
      focusTicketBySlug(first.slug, { tab: "info", openLab: false });
    }
    // oxlint-disable-next-line react-hooks/exhaustive-deps
  }, [waitingSignal]);

  // A tapped notification asks for a ticket.
  const openRequest = useScalarStore(openTicketRequestStore);
  useEffect(() => {
    if (!openRequest) return;
    setActive(openRequest);
    openTicketRequestStore.set(null);
  }, [openRequest]);

  useEffect(() => {
    if (!dirMaximized) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      if (document.querySelector('[role="dialog"]')) return;
      setDirMaximized(false);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [dirMaximized]);

  // A ticket on a board that's gone stays closed.
  const shown = active && boards.some((b) => b.id === active.boardId) ? active : null;
  const shownBoard = shown ? (boards.find((b) => b.id === shown.boardId) ?? null) : null;
  const isDockedRight = dock === "right";
  const isDirMaximized = Boolean(director && dirOpen && dirMaximized);

  return (
    <div className="flex h-full min-w-0 bg-bg">
      <div
        className={`min-h-0 min-w-0 flex-1 ${isDirMaximized ? "hidden" : "flex"} ${
          isDockedRight ? "flex-row" : "flex-col"
        }`}
      >
        <nav
          aria-label="Overview"
          className={`flex min-h-0 flex-col bg-bg ${
            shown && isDockedRight ? "w-[360px] shrink-0 border-r border-border" : "min-w-0 flex-1"
          }`}
        >
          <StudioOverview
            boards={projectBoards}
            director={director}
            selectedProject={selectedProject}
            onSelectProject={onSelectProject}
            waitingSlugs={waitingSlugs}
            selectedTicketId={shown?.ticketId ?? null}
            onSelectTicket={selectTicket}
          />
        </nav>

        {shown && (
          <section
            aria-label="Ticket"
            className={`flex min-h-0 min-w-0 flex-col bg-bg ${
              isDockedRight ? "flex-1" : "h-[420px] shrink-0 border-t border-border"
            }`}
          >
            <TicketPane
              key={`${shown.boardId}:${shown.ticketId}`}
              boardId={shown.boardId}
              ticketId={shown.ticketId}
              projectName={shownBoard ? projectLabel(shownBoard, director) : ""}
              waitingSlugs={waitingSlugs}
              directorBoardId={director?.id}
              requestedTab={
                requestedTab && requestedTab.ticketId === shown.ticketId ? requestedTab : null
              }
              dock={dock}
              onToggleDock={() => setDock((d) => (d === "right" ? "below" : "right"))}
              onClose={() => setActive(null)}
            />
          </section>
        )}
      </div>

      {director && (
        <DirectorColumn
          director={director}
          withDirector={withDirector}
          open={dirOpen}
          maximized={isDirMaximized}
          onOpenChange={(next) => {
            setDirOpen(next);
            if (!next) setDirMaximized(false);
          }}
          onMaximizedChange={setDirMaximized}
          onChoose={setChosen}
          onFocusTicket={focusTicketBySlug}
          hasLabs={hasAnyLabs}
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
  maximized,
  onOpenChange,
  onMaximizedChange,
  onChoose,
  onFocusTicket,
  hasLabs,
}: {
  director: Board;
  withDirector: Board[];
  open: boolean;
  maximized: boolean;
  onOpenChange: (open: boolean) => void;
  onMaximizedChange: (maximized: boolean) => void;
  onChoose: (id: number) => void;
  onFocusTicket: (slug: string, opts?: { tab?: "info" | "agent"; openLab?: boolean }) => void;
  hasLabs: boolean;
}) {
  const waiting = useInbox(director.id, open).data?.length ?? 0;
  const [copied, setCopied] = useState(false);
  const attachCmd = `kanban director attach --board ${director.id}`;

  const copyAttachCmd = () => {
    void navigator.clipboard?.writeText(attachCmd).then(() => {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    });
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
      className={`flex h-full min-w-0 flex-col bg-bg ${
        maximized ? "flex-1" : "w-[440px] shrink-0 border-l border-border"
      }`}
    >
      <div className="flex h-[44px] shrink-0 items-center gap-2 border-b border-border px-4">
        <span className="shrink-0 font-mono text-[12px] uppercase tracking-[0.08em] text-fg">
          Director
        </span>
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
        <div className="ml-auto flex min-w-0 items-center gap-2">
          <div className="flex min-w-0 items-center border border-border bg-surface">
            <code
              title={attachCmd}
              className="max-w-[200px] truncate px-2 py-0.5 font-mono text-[11px] text-fg-muted"
            >
              {attachCmd}
            </code>
            <button
              type="button"
              onClick={copyAttachCmd}
              aria-label="Copy director attach command"
              className="shrink-0 border-l border-border px-2 py-0.5 font-mono text-[11px] text-fg-muted hover:bg-surface-2 hover:text-fg"
            >
              {copied ? "Copied" : "Copy"}
            </button>
          </div>
          <button
            type="button"
            aria-label={maximized ? "Restore director pane" : "Maximize director pane"}
            className="shrink-0 font-mono text-[12px] text-fg-muted hover:text-fg"
            onClick={() => onMaximizedChange(!maximized)}
          >
            {maximized ? "Restore" : "Maximize"}
          </button>
          <button
            type="button"
            className="shrink-0 font-mono text-[12px] text-fg-muted hover:text-fg"
            onClick={() => onOpenChange(false)}
          >
            Hide
          </button>
        </div>
      </div>
      <DirectorPanel boardId={director.id} onFocusTicket={onFocusTicket} hasLabs={hasLabs} />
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
      {waiting > 0 && (
        <span className="font-mono text-[12px] font-medium text-accent-500">{waiting}</span>
      )}
      <span className="font-mono text-[12px] uppercase tracking-[0.1em] [writing-mode:vertical-rl]">
        Director
      </span>
    </button>
  );
}

function TicketPane({
  boardId,
  ticketId,
  projectName,
  waitingSlugs,
  directorBoardId,
  requestedTab,
  dock,
  onToggleDock,
  onClose,
}: {
  boardId: number;
  ticketId: number;
  projectName: string;
  waitingSlugs: ReadonlySet<string>;
  directorBoardId?: number;
  requestedTab: { tab: "info" | "agent"; openLab: boolean; seq: number } | null;
  dock: DockMode;
  onToggleDock: () => void;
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
  const ticket = ticketStore.get(ticketId);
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
      studioMode
      projectName={projectName}
      columnName={columnName}
      asking={asking}
      directorBoardId={directorBoardId}
      requestedTab={requestedTab}
      headerExtras={
        <button
          type="button"
          onClick={onToggleDock}
          className="font-mono text-[12px] text-fg-muted hover:text-fg"
        >
          {dock === "right" ? "Dock below" : "Dock right"}
        </button>
      }
    />
  );
}
