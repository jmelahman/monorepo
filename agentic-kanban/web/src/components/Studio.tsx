import { useQueries, useQuery } from "@tanstack/react-query";
import { useCallback, useEffect, useMemo, useState } from "react";
import { api } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { useMediaQuery } from "@/hooks/useMediaQuery";
import { useShortcut } from "@/keys/useShortcut";
import {
  fetchBoardStructure,
  openTicketRequestStore,
  ticketStore,
  useScalarStore,
  useTicket,
} from "@/store";
import { useInbox } from "./DirectorDrawer";
import { Overview } from "./Overview/Overview";
import { SessionView } from "./SessionView";
import { DirectorDock } from "./studio/DirectorDock";
import type { MainView } from "./studio/shell";
import { StudioBoard } from "./studio/StudioBoard";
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

type Active = { boardId: number; ticketId: number };

// RevealRequest asks the Studio to bring work into view (the queue chip):
// open target's ticket, else the first waiting question. seq makes each
// click a new request.
export type RevealRequest = { seq: number; target: Active | null };

type StudioProps = {
  chosenDirector?: number | null;
  onChooseDirector?: (id: number | null) => void;
  selectedProject?: string;
  onSelectProject?: (project: string) => void;
  mainView?: MainView;
  onMainViewChange?: (view: MainView) => void;
  reveal?: RevealRequest | null;
};

// Studio is the main desktop view: the main area (the Board view, or the
// overview sidebar and the open ticket) above the full-width director dock.
export function Studio(props: StudioProps = {}) {
  const isMobile = useMediaQuery("(max-width: 639px)");
  if (isMobile) return <Overview />;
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

  // Opening a ticket shows it: the Ticket view, with the director out of
  // fullscreen so the pane is visible.
  const selectTicket = useCallback(
    (boardId: number, ticketId: number, opts?: { tab?: "info" | "agent"; openLab?: boolean }) => {
      setActive({ boardId, ticketId });
      setFullscreen(false);
      setMainView("ticket");
      if (opts?.tab) {
        setRequestedTab((prev) => ({
          ticketId,
          tab: opts.tab!,
          openLab: !!opts.openLab,
          seq: (prev?.seq ?? 0) + 1,
        }));
      }
    },
    [setMainView],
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
  useShortcut("studio.closeTicket", () => setActive(null));

  const isFullscreen = hasDirector && fullscreen && !hidden;

  // Escape leaves fullscreen, except from inside a terminal: there it belongs
  // to the agent (Claude Code interrupts on Escape).
  useEffect(() => {
    if (!isFullscreen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      if (document.querySelector('[role="dialog"]')) return;
      if (e.target instanceof Element && e.target.closest('[data-terminal="true"]')) return;
      setFullscreen(false);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [isFullscreen]);

  // A ticket on a board that's gone stays closed.
  const shown = active && boards.some((b) => b.id === active.boardId) ? active : null;
  const shownBoard = shown ? (boards.find((b) => b.id === shown.boardId) ?? null) : null;

  return (
    <div className="flex h-full min-w-0 flex-col bg-bg">
      {!isFullscreen && (
        <div className="flex min-h-0 min-w-0 flex-1">
          {mainView === "board" ? (
            <StudioBoard
              boards={projectBoards}
              director={director}
              selectedProject={selectedProject}
              waitingSlugs={waitingSlugs}
              selectedTicketId={shown?.ticketId ?? null}
              onSelectTicket={selectTicket}
            />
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
        />
      )}
    </div>
  );
}

function TicketPane({
  boardId,
  ticketId,
  projectName,
  waitingSlugs,
  directorBoardId,
  requestedTab,
  onClose,
}: {
  boardId: number;
  ticketId: number;
  projectName: string;
  waitingSlugs: ReadonlySet<string>;
  directorBoardId?: number;
  requestedTab: { tab: "info" | "agent"; openLab: boolean; seq: number } | null;
  onClose: () => void;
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
      studioMode
      projectName={projectName}
      columnName={columnName}
      asking={asking}
      directorBoardId={directorBoardId}
      requestedTab={requestedTab}
    />
  );
}
