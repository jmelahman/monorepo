import { useQueries, useQuery } from "@tanstack/react-query";
import { useCallback, useEffect, useMemo, useState } from "react";
import { api, type Board } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { useMediaQuery } from "@/hooks/useMediaQuery";
import { formatBinding } from "@/keys/serialize";
import { getBinding } from "@/keys/storage";
import { useShortcut } from "@/keys/useShortcut";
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

const DIRECTOR_BOARD_KEY = "studio.director.board";
const DIRECTOR_MAXIMIZED_KEY = "studio.director.maximized";
const ACTIVE_KEY = "studio.active";
const DOCK_KEY = "studio.ticket.dock";

type Active = { boardId: number; ticketId: number };
type DockMode = "right" | "below";

// Studio is the main desktop view in three panels: overview on the left,
// director always shown in the centre, and the selected ticket on the right
// (or docked below the director).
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
  const [dirMaximized, setDirMaximized] = useState(() => readJSON(DIRECTOR_MAXIMIZED_KEY, false));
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

  useEffect(() => writeJSON(DIRECTOR_BOARD_KEY, chosen), [chosen]);
  useEffect(() => writeJSON(DIRECTOR_MAXIMIZED_KEY, dirMaximized), [dirMaximized]);
  useEffect(() => writeJSON(ACTIVE_KEY, active), [active]);
  useEffect(() => writeJSON(DOCK_KEY, dock), [dock]);

  const boards = useMemo(() => boardsQ.data ?? [], [boardsQ.data]);
  const withDirector = useMemo(() => directors(boards), [boards]);
  const director = useMemo(() => directorBoard(withDirector, chosen), [withDirector, chosen]);
  const projectBoards = useMemo(() => projectBoardsFor(boards, director), [boards, director]);

  const inboxQ = useInbox(director?.id ?? 0, true);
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
      setDirMaximized(false);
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

  // Header "N waiting" button restores the layout and selects the first waiting ticket.
  useEffect(() => {
    if (waitingSignal <= 0) return;
    setDirMaximized(false);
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
    setDirMaximized(false);
    openTicketRequestStore.set(null);
  }, [openRequest]);

  useShortcut("director.fullscreen", () => setDirMaximized((v) => !v), {
    enabled: Boolean(director),
  });

  // Escape leaves fullscreen, except from inside a terminal: there it belongs
  // to the agent (Claude Code interrupts on Escape).
  useEffect(() => {
    if (!dirMaximized) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      if (document.querySelector('[role="dialog"]')) return;
      if (e.target instanceof Element && e.target.closest('[data-terminal="true"]')) return;
      setDirMaximized(false);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [dirMaximized]);

  // A ticket on a board that's gone stays closed.
  const shown = active && boards.some((b) => b.id === active.boardId) ? active : null;
  const shownBoard = shown ? (boards.find((b) => b.id === shown.boardId) ?? null) : null;
  const isDockedRight = dock === "right";
  const isDirMaximized = Boolean(director && dirMaximized);

  return (
    <div className="flex h-full min-w-0 bg-bg">
      <nav
        aria-label="Overview"
        className={`flex min-h-0 flex-col bg-bg ${
          isDirMaximized
            ? "hidden"
            : director || (shown && isDockedRight)
              ? "w-[320px] shrink-0 border-r border-border"
              : "min-w-0 flex-1"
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

      {(director || shown) && (
        <div
          className={`flex min-h-0 min-w-0 flex-1 ${
            isDockedRight || isDirMaximized ? "flex-row" : "flex-col"
          }`}
        >
          {director && (
            <DirectorColumn
              director={director}
              withDirector={withDirector}
              maximized={isDirMaximized}
              onMaximizedChange={setDirMaximized}
              onChoose={setChosen}
              onFocusTicket={focusTicketBySlug}
              hasLabs={hasAnyLabs}
            />
          )}

          {shown && (
            <section
              aria-label="Ticket"
              className={`min-h-0 min-w-0 flex-col bg-bg ${
                isDirMaximized
                  ? "hidden"
                  : !director
                    ? "flex flex-1"
                    : isDockedRight
                      ? "flex w-[40vw] max-w-[55%] min-w-[360px] shrink-0 border-l border-border"
                      : "flex h-[42%] min-h-[260px] shrink-0 border-t border-border"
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
      )}
    </div>
  );
}

// DirectorColumn owns the centre director pane.
function DirectorColumn({
  director,
  withDirector,
  maximized,
  onMaximizedChange,
  onChoose,
  onFocusTicket,
  hasLabs,
}: {
  director: Board;
  withDirector: Board[];
  maximized: boolean;
  onMaximizedChange: (maximized: boolean) => void;
  onChoose: (id: number) => void;
  onFocusTicket: (slug: string, opts?: { tab?: "info" | "agent"; openLab?: boolean }) => void;
  hasLabs: boolean;
}) {
  const waiting = useInbox(director.id, true).data?.length ?? 0;
  const [copied, setCopied] = useState(false);
  const attachCmd = `kanban director attach --board ${director.id}`;
  const fullscreenKey = getBinding("director.fullscreen");
  const fullscreenTitle = maximized ? "Leave fullscreen" : "Fullscreen";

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

  return (
    <aside aria-label="Director" className="flex min-h-0 min-w-0 flex-1 flex-col bg-bg">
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
              className="max-w-[280px] truncate px-2 py-0.5 font-mono text-[11px] text-fg-muted"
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
            title={
              fullscreenKey
                ? `${fullscreenTitle} (${formatBinding(fullscreenKey)})`
                : fullscreenTitle
            }
            className="shrink-0 font-mono text-[12px] text-fg-muted hover:text-fg"
            onClick={() => onMaximizedChange(!maximized)}
          >
            {maximized ? "Restore" : "Maximize"}
          </button>
        </div>
      </div>
      <DirectorPanel boardId={director.id} onFocusTicket={onFocusTicket} hasLabs={hasLabs} />
    </aside>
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
