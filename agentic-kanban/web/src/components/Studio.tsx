import { useQueries, useQuery } from "@tanstack/react-query";
import { useCallback, useEffect, useMemo, useRef, useState, type PointerEvent } from "react";
import { api } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { useShortcut } from "@/keys/useShortcut";
import { fetchBoardStructure, openTicketRequestStore, ticketStore, useScalarStore } from "@/store";
import { NewTicketModal } from "./NewTicketModal";
import { useInbox } from "./studio/useInbox";
import { DirectorDock } from "./studio/DirectorDock";
import {
  clampTicketSidebarWidth,
  TICKET_SIDEBAR_BOARD_MIN_WIDTH,
  TICKET_SIDEBAR_DEFAULT_WIDTH,
  TICKET_SIDEBAR_MIN_WIDTH,
  type MainView,
} from "./studio/shell";
import type { BoardTicketFilters } from "./studio/boardFilter";
import { StudioBoard } from "./studio/StudioBoard";
import { TicketPane } from "./studio/TicketView";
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
const DIRECTOR_FULLSCREEN_KEY = "studio.director.fullscreen";
const DIRECTOR_HIDDEN_KEY = "studio.director.hidden";
const ACTIVE_KEY = "studio.active";
const TICKET_SIDEBAR_WIDTH_KEY = "studio.ticketSidebar.width";

type Active = { boardId: number; ticketId: number };

// RevealRequest asks the Studio to bring work into view (the queue chip):
// open target's ticket, else the first waiting question. seq makes each
// click a new request.
export type RevealRequest = { seq: number; target: Active | null };

export type StudioRequest =
  MainView | "new-ticket" | "director" | "terminal" | "toggle-director" | "fullscreen-director";

type StudioProps = {
  chosenDirector?: number | null;
  onChooseDirector?: (id: number | null) => void;
  selectedProject?: string;
  onSelectProject?: (project: string) => void;
  mainView?: MainView;
  onMainViewChange?: (view: MainView) => void;
  reveal?: RevealRequest | null;
  // The Board view's label and reporter filters, set from the top bar.
  boardFilters?: BoardTicketFilters;
  request?: StudioRequest | null;
  onRequestHandled?: () => void;
};

const NO_BOARD_FILTERS: BoardTicketFilters = { label: "all", reporter: "all" };

// Studio is the main desktop view: the main area (the Board view, or the
// overview sidebar and the open ticket) above the full-width director dock.
export function Studio(props: StudioProps = {}) {
  return <DesktopStudio {...props} />;
}

function DesktopStudio({
  chosenDirector,
  onChooseDirector,
  selectedProject,
  onSelectProject,
  mainView: controlledMainView,
  onMainViewChange,
  reveal,
  boardFilters = NO_BOARD_FILTERS,
  request,
  onRequestHandled,
}: StudioProps) {
  const boardsQ = useQuery({ queryKey: queryKeys.boards, queryFn: api.listBoards });
  const [fullscreen, setFullscreen] = useState(() => readJSON(DIRECTOR_FULLSCREEN_KEY, false));
  const [hidden, setHidden] = useState(() => readJSON(DIRECTOR_HIDDEN_KEY, false));
  const [localMainView, setLocalMainView] = useState<MainView>("ticket");
  const mainView = controlledMainView ?? localMainView;
  const setMainView = useCallback(
    (v: MainView) => {
      setLocalMainView(v);
      onMainViewChange?.(v);
    },
    [onMainViewChange],
  );
  const [localChosen, setLocalChosen] = useState<number | null>(() =>
    readJSON(DIRECTOR_BOARD_KEY, null),
  );
  const chosen = chosenDirector !== undefined ? chosenDirector : localChosen;
  const setChosen = (id: number) => {
    setLocalChosen(id);
    onChooseDirector?.(id);
  };
  const [active, setActive] = useState<Active | null>(() => readJSON(ACTIVE_KEY, null));
  const [ticketSidebarWidth, setTicketSidebarWidth] = useState<number>(() => {
    const raw = readJSON<number>(TICKET_SIDEBAR_WIDTH_KEY, TICKET_SIDEBAR_DEFAULT_WIDTH);
    return Number.isFinite(raw) ? clampTicketSidebarWidth(raw, 2000) : TICKET_SIDEBAR_DEFAULT_WIDTH;
  });
  const [directorTab, setDirectorTab] = useState<"director" | "terminal">("director");
  useEffect(() => {
    if (!request) return;
    switch (request) {
      case "board":
      case "ticket":
        setMainView(request);
        setFullscreen(false);
        break;
      case "director":
      case "terminal":
        setHidden(false);
        setDirectorTab(request);
        break;
      case "toggle-director":
        setFullscreen(false);
        setHidden(!hidden);
        break;
      case "fullscreen-director":
        setHidden(false);
        setFullscreen(!fullscreen);
        break;
      case "new-ticket":
        setNewTicketOpen(true);
        break;
    }
    onRequestHandled?.();
  }, [request, fullscreen, hidden, setMainView, onRequestHandled]);

  const [newTicketOpen, setNewTicketOpen] = useState(false);
  const [requestedTab, setRequestedTab] = useState<{
    ticketId: number;
    tab: "info" | "agent";
    openLab: boolean;
    seq: number;
  } | null>(null);

  useEffect(() => writeJSON(DIRECTOR_BOARD_KEY, chosen), [chosen]);
  useEffect(() => writeJSON(DIRECTOR_FULLSCREEN_KEY, fullscreen), [fullscreen]);
  useEffect(() => writeJSON(DIRECTOR_HIDDEN_KEY, hidden), [hidden]);
  useEffect(() => writeJSON(ACTIVE_KEY, active), [active]);
  useEffect(() => writeJSON(TICKET_SIDEBAR_WIDTH_KEY, ticketSidebarWidth), [ticketSidebarWidth]);

  const boards = useMemo(() => boardsQ.data ?? [], [boardsQ.data]);
  const withDirector = useMemo(() => directors(boards), [boards]);
  const director = useMemo(() => directorBoard(withDirector, chosen), [withDirector, chosen]);
  const projectBoards = useMemo(
    () => projectBoardsFor(boards, director, selectedProject),
    [boards, director, selectedProject],
  );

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

  // Opening a ticket shows it in the current main view: the sidebar docked
  // over the Board, or the full-width Ticket view. The director leaves
  // fullscreen so the pane is visible.
  const selectTicket = useCallback(
    (boardId: number, ticketId: number, opts?: { tab?: "info" | "agent"; openLab?: boolean }) => {
      setActive({ boardId, ticketId });
      setFullscreen(false);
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

  // The queue chip brings the director back and opens the stalled worker's
  // ticket, or the first waiting question.
  useEffect(() => {
    if (!reveal) return;
    setFullscreen(false);
    setHidden(false);
    if (reveal.target) {
      selectTicket(reveal.target.boardId, reveal.target.ticketId);
    } else if (inbox[0]) {
      focusTicketBySlug(inbox[0].slug, { tab: "info", openLab: false });
    }
    // oxlint-disable-next-line react-hooks/exhaustive-deps
  }, [reveal?.seq]);

  // A tapped notification asks for a ticket.
  const openRequest = useScalarStore(openTicketRequestStore);
  useEffect(() => {
    if (!openRequest) return;
    selectTicket(openRequest.boardId, openRequest.ticketId);
    openTicketRequestStore.set(null);
  }, [openRequest, selectTicket]);

  const hasDirector = Boolean(director);
  useShortcut(
    "director.fullscreen",
    () => {
      setHidden(false);
      setFullscreen((v) => !v);
    },
    { enabled: hasDirector },
  );
  useShortcut(
    "director.hide",
    () => {
      setFullscreen(false);
      setHidden((v) => !v);
    },
    { enabled: hasDirector },
  );
  useShortcut("studio.mainView", () => setMainView(mainView === "board" ? "ticket" : "board"));
  useShortcut("ticket.create", () => setNewTicketOpen(true), { enabled: mainView === "board" });

  // A ticket on a board that's gone stays closed.
  const shown = active && boards.some((b) => b.id === active.boardId) ? active : null;
  const shownBoard = shown ? (boards.find((b) => b.id === shown.boardId) ?? null) : null;

  useShortcut("studio.closeTicket", () => setActive(null), { enabled: shown !== null });

  const isFullscreen = hasDirector && fullscreen && !hidden;

  // Escape leaves fullscreen, except from inside a terminal: there it belongs
  // to the agent (Claude Code interrupts on Escape).
  useEffect(() => {
    if (!isFullscreen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      if (document.querySelector('[role="dialog"], dialog[open]')) return;
      if (e.target instanceof Element && e.target.closest('[data-terminal="true"]')) return;
      setFullscreen(false);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [isFullscreen]);

  // Escape closes the ticket sidebar over the board, except from inside a
  // terminal where it belongs to the agent.
  useEffect(() => {
    if (mainView !== "board" || !shown || isFullscreen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      if (document.querySelector('[role="dialog"], dialog[open]')) return;
      const target = e.target as Element | null;
      const focused = document.activeElement;
      if (target?.closest?.("[data-terminal]") || focused?.closest?.("[data-terminal]")) return;
      setActive(null);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [mainView, shown, isFullscreen]);

  const newTicketBoardId =
    selectedProject &&
    selectedProject !== "all" &&
    projectBoards.some((b) => String(b.id) === selectedProject)
      ? Number(selectedProject)
      : (projectBoards[0]?.id ?? director?.id ?? null);

  return (
    <div className="flex h-full min-w-0 flex-col bg-bg">
      {!isFullscreen && (
        <div className="flex min-h-0 min-w-0 flex-1">
          {mainView === "board" ? (
            <div data-ticket-sidebar-host className="relative flex min-h-0 min-w-0 flex-1">
              <StudioBoard
                boards={projectBoards}
                director={director}
                selectedProject={selectedProject}
                waitingSlugs={waitingSlugs}
                selectedTicketId={shown?.ticketId ?? null}
                onSelectTicket={selectTicket}
                onNewTicket={() => setNewTicketOpen(true)}
                filters={boardFilters}
              />
              {shown && (
                <div
                  className="absolute inset-y-0 right-0 z-(--z-raised) min-h-0"
                  style={{
                    width: `${ticketSidebarWidth}px`,
                    maxWidth: `calc(100% - ${TICKET_SIDEBAR_BOARD_MIN_WIDTH}px)`,
                  }}
                >
                  <aside
                    aria-label="Ticket sidebar"
                    data-ticket-sidebar="true"
                    className="flex h-full min-h-0 min-w-0 flex-col border-l border-border bg-bg"
                  >
                    <TicketPane
                      key={`${shown.boardId}:${shown.ticketId}`}
                      boardId={shown.boardId}
                      ticketId={shown.ticketId}
                      projectName={shownBoard ? projectLabel(shownBoard, director) : ""}
                      waitingSlugs={waitingSlugs}
                      directorBoardId={director?.id}
                      requestedTab={
                        requestedTab && requestedTab.ticketId === shown.ticketId
                          ? requestedTab
                          : null
                      }
                      onClose={() => setActive(null)}
                      onExpand={() => setMainView("ticket")}
                    />
                  </aside>
                  <TicketSidebarDivider
                    width={ticketSidebarWidth}
                    onWidth={setTicketSidebarWidth}
                  />
                </div>
              )}
            </div>
          ) : (
            <>
              <nav
                aria-label="Overview"
                className="flex min-h-0 w-[320px] shrink-0 flex-col border-r border-border bg-bg"
              >
                <StudioOverview
                  boards={projectBoards}
                  director={director}
                  selectedProject={selectedProject}
                  onSelectProject={onSelectProject}
                  waitingSlugs={waitingSlugs}
                  selectedTicketId={shown?.ticketId ?? null}
                  onSelectTicket={selectTicket}
                  onNewTicket={() => setNewTicketOpen(true)}
                />
              </nav>
              <section aria-label="Ticket" className="flex min-h-0 min-w-0 flex-1 flex-col bg-bg">
                {shown ? (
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
                    onClose={() => setActive(null)}
                  />
                ) : (
                  <p className="m-auto font-mono text-[13px] text-fg-dim">
                    Select a ticket from the overview
                  </p>
                )}
              </section>
            </>
          )}
        </div>
      )}

      {director && (
        <DirectorDock
          director={director}
          withDirector={withDirector}
          onChoose={setChosen}
          hidden={hidden}
          onHiddenChange={(h) => {
            setHidden(h);
            if (h) setFullscreen(false);
          }}
          fullscreen={isFullscreen}
          onFullscreenChange={setFullscreen}
          onFocusTicket={focusTicketBySlug}
          hasLabs={hasAnyLabs}
          tab={directorTab}
          onTabChange={setDirectorTab}
        />
      )}
      {newTicketOpen && (
        <NewTicketModal
          defaultBoardId={newTicketBoardId}
          onClose={() => setNewTicketOpen(false)}
          onCreated={(ticketId, boardId) => selectTicket(boardId, ticketId)}
        />
      )}
    </div>
  );
}

function TicketSidebarDivider({
  width,
  onWidth,
}: {
  width: number;
  onWidth: (width: number) => void;
}) {
  const drag = useRef<{ right: number; available: number } | null>(null);

  const onPointerDown = (e: PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    e.preventDefault();
    e.currentTarget.setPointerCapture(e.pointerId);
    const host = e.currentTarget.closest("[data-ticket-sidebar-host]");
    const rect = host?.getBoundingClientRect();
    drag.current = {
      right: rect?.right ?? window.innerWidth,
      available: rect?.width ?? window.innerWidth,
    };
  };
  const onPointerMove = (e: PointerEvent<HTMLDivElement>) => {
    const d = drag.current;
    if (!d) return;
    onWidth(clampTicketSidebarWidth(d.right - e.clientX, d.available));
  };
  const onPointerUp = (e: PointerEvent<HTMLDivElement>) => {
    if (!drag.current) return;
    drag.current = null;
    e.currentTarget.releasePointerCapture(e.pointerId);
  };

  return (
    <div
      role="separator"
      aria-orientation="vertical"
      aria-label="Resize ticket sidebar"
      aria-valuenow={width}
      aria-valuemin={TICKET_SIDEBAR_MIN_WIDTH}
      title="Drag to resize the ticket sidebar"
      data-ticket-sidebar-divider
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={onPointerUp}
      onPointerCancel={onPointerUp}
      className="absolute inset-y-0 left-0 z-(--z-raised) w-2 cursor-col-resize touch-none hover:bg-accent-500/40"
    />
  );
}
