import { useMutation, useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useMemo, useState } from "react";
import { api, type Board as BoardType, type Lab, type ProgressStill } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { ApiVersionBanner } from "@/components/ApiVersionBanner";
import { AppSettings } from "@/components/AppSettings";
import { ArchivedDrawer } from "@/components/ArchivedDrawer";
import { BoardSettings } from "@/components/BoardSettings";
import { CreateBoardModal } from "@/components/CreateBoardForm";
import { DevToolbar } from "@/components/devToolbar/DevToolbar";
import { useDevToolbarPrefs } from "@/components/devToolbar/preferences";
import { ModelInsightsView } from "@/components/ModelInsightsView";
import { LabsView, type BoardLab } from "@/components/LabsView";
import { PhoneApp } from "@/components/PhoneApp";
import { ProgressView, type BoardProgressStill } from "@/components/ProgressView";
import { Studio, type RevealRequest, type StudioRequest } from "@/components/Studio";
import type { BoardTicketFilters } from "@/components/studio/boardFilter";
import { useBoardFilterOptions } from "@/components/studio/useBoardFilterOptions";
import type { MainView } from "@/components/studio/shell";
import { CommandPalette } from "@/components/studio/CommandPalette";
import { PAGES, paletteCommands, type TopView } from "@/components/studio/paletteCommands";
import { ResearchView } from "@/components/ResearchView";
import { ACTIONS } from "@/keys/registry";
import { hasShortcut, isEditableTarget, runShortcut } from "@/keys/dispatcher";
import { TopBar } from "@/components/studio/TopBar";
import {
  directorBoard,
  directors,
  ignoreNotFound,
  projectBoardsFor,
  projectLabel,
  readJSON,
  writeJSON,
} from "@/components/studioHelpers";
import { TerminalsRoot } from "@/components/TerminalsRoot";
import { useAccent } from "@/hooks/useAccent";
import { useContrast } from "@/hooks/useContrast";
import { useDevToolbarEnabled } from "@/hooks/useDevToolbarEnabled";
import { useMediaQuery } from "@/hooks/useMediaQuery";
import { useThemeMode } from "@/hooks/useThemeMode";
import { useVisualViewportHeight } from "@/hooks/useVisualViewportHeight";
import { useShortcut } from "@/keys/useShortcut";
import { openTicketRequestStore, useScalarStore } from "@/store";

const VIEW_KEY = "app.view";
const DIRECTOR_BOARD_KEY = "studio.director.board";
const MAIN_VIEW_KEY = "studio.main";
const PROJECT_KEY = "studio.project";
function loadInitialView(): TopView {
  try {
    const raw = localStorage.getItem(VIEW_KEY);
    if (raw && PAGES.some(({ view }) => view === raw)) return raw as TopView;
    return "studio";
  } catch {
    return "studio";
  }
}

export type ProgressBoardData = {
  board: BoardType;
  stills: ProgressStill[];
};

export type LabsBoardData = {
  board: BoardType;
  labs: Lab[];
  stills: ProgressStill[];
};

export default function App() {
  useThemeMode();
  useContrast();
  useAccent();
  useVisualViewportHeight();
  const qc = useQueryClient();
  const boardsQ = useQuery({
    queryKey: queryKeys.boards,
    queryFn: api.listBoards,
  });
  const [view, setView] = useState<TopView>(loadInitialView);
  const [chosenDirector, setChosenDirector] = useState<number | null>(() =>
    readJSON(DIRECTOR_BOARD_KEY, null),
  );
  const [selectedProject, setSelectedProject] = useState<string>(() =>
    readJSON(PROJECT_KEY, "all"),
  );
  const [mainView, setMainView] = useState<MainView>(() =>
    readJSON<MainView>(MAIN_VIEW_KEY, "ticket") === "board" ? "board" : "ticket",
  );
  const [boardFilters, setBoardFilters] = useState<BoardTicketFilters>({
    label: "all",
    reporter: "all",
  });
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [studioRequest, setStudioRequest] = useState<StudioRequest | null>(null);
  const clearStudioRequest = useCallback(() => setStudioRequest(null), []);
  const [reveal, setReveal] = useState<RevealRequest | null>(null);
  const [showAppSettings, setShowAppSettings] = useState(false);
  const [boardSettingsId, setBoardSettingsId] = useState<number | null>(null);
  const [archivedBoardId, setArchivedBoardId] = useState<number | null>(null);
  const [createBoardOpen, setCreateBoardOpen] = useState(false);
  const isMobile = useMediaQuery("(max-width: 639px)");
  const devToolbarEnabled = useDevToolbarEnabled();
  const devToolbarPrefs = useDevToolbarPrefs();

  useEffect(() => writeJSON(DIRECTOR_BOARD_KEY, chosenDirector), [chosenDirector]);
  useEffect(() => writeJSON(PROJECT_KEY, selectedProject), [selectedProject]);
  useEffect(() => writeJSON(MAIN_VIEW_KEY, mainView), [mainView]);

  const boards = useMemo(() => boardsQ.data ?? [], [boardsQ.data]);
  const withDirector = useMemo(() => directors(boards), [boards]);
  const director = useMemo(
    () => directorBoard(withDirector, chosenDirector),
    [withDirector, chosenDirector],
  );
  const projectBoards = useMemo(
    () => projectBoardsFor(boards, director, selectedProject),
    [boards, director, selectedProject],
  );
  const activeProjectFilter =
    selectedProject === "all" || projectBoards.some((b) => String(b.id) === selectedProject)
      ? selectedProject
      : "all";
  const boardFiltersShown = view === "studio" && mainView === "board";
  const boardFilterOptions = useBoardFilterOptions(
    projectBoards,
    activeProjectFilter,
    boardFiltersShown && !isMobile,
  );

  const directorPower = useMutation({
    mutationFn: ({ id, start }: { id: number; start: boolean }) =>
      start ? api.startDirector(id) : api.stopDirector(id),
    onSuccess: (status, { id }) => qc.setQueryData(queryKeys.director(id), status),
  });

  const progressQueries = useQueries({
    queries: projectBoards.map((b) => ({
      queryKey: queryKeys.progress(b.id),
      queryFn: () => ignoreNotFound(() => api.boardProgress(b.id), []),
      retry: false,
      staleTime: 15_000,
    })),
  });

  const labsQueries = useQueries({
    queries: projectBoards.map((b) => ({
      queryKey: queryKeys.labs(b.id),
      queryFn: () => ignoreNotFound(() => api.listLabs(b.id), []),
      retry: false,
      staleTime: 30_000,
    })),
  });

  const progressBoards = useMemo<ProgressBoardData[]>(() => {
    const out: ProgressBoardData[] = [];
    for (let i = 0; i < projectBoards.length; i++) {
      const board = projectBoards[i];
      if (activeProjectFilter !== "all" && String(board.id) !== activeProjectFilter) continue;
      const stills = progressQueries[i]?.data ?? [];
      if (stills.length > 0) {
        out.push({ board, stills });
      }
    }
    return out;
  }, [projectBoards, progressQueries, activeProjectFilter]);

  const labsBoards = useMemo<LabsBoardData[]>(() => {
    const out: LabsBoardData[] = [];
    for (let i = 0; i < projectBoards.length; i++) {
      const board = projectBoards[i];
      if (activeProjectFilter !== "all" && String(board.id) !== activeProjectFilter) continue;
      const labs = labsQueries[i]?.data ?? [];
      if (labs.length > 0) {
        out.push({
          board,
          labs,
          stills: progressQueries[i]?.data ?? [],
        });
      }
    }
    return out;
  }, [projectBoards, labsQueries, progressQueries, activeProjectFilter]);

  // Progress and Labs span every visible project board (already filtered by
  // the top-bar project selector), not just the first one.
  const allProgressStills = useMemo<BoardProgressStill[]>(
    () =>
      progressBoards.flatMap(({ board, stills }) =>
        stills.map((still) => ({ boardId: board.id, still })),
      ),
    [progressBoards],
  );

  const allLabs = useMemo<BoardLab[]>(
    () =>
      labsBoards.flatMap(({ board, labs, stills }) =>
        labs.map((lab) => ({
          boardId: board.id,
          boardLabel: projectLabel(board, director),
          lab,
          progressStills: stills,
        })),
      ),
    [labsBoards, director],
  );

  const projectOptions = useMemo(
    () => projectBoards.map((b) => ({ id: String(b.id), label: projectLabel(b, director) })),
    [projectBoards, director],
  );
  // The chip reads the filtered project's queue, else the director board's.
  const queueBoardId =
    activeProjectFilter !== "all" ? Number(activeProjectFilter) : (director?.id ?? null);
  const queueBoardName = boards.find((b) => b.id === queueBoardId)?.name;

  const onBoardCreated = (b: { id: number }) => {
    qc.invalidateQueries({ queryKey: queryKeys.boards });
    setSelectedProject(String(b.id));
  };

  useEffect(() => {
    try {
      localStorage.setItem(VIEW_KEY, view);
    } catch {
      // ignore
    }
  }, [view]);

  const openTicketRequest = useScalarStore(openTicketRequestStore);
  // On desktop a notification link switches back to Studio, where the open
  // ticket pane consumes the request. PhoneApp handles it on the phone.
  useEffect(() => {
    if (openTicketRequest && !isMobile) setView("studio");
  }, [openTicketRequest, isMobile]);

  useShortcut("board.create", () => setCreateBoardOpen(true), { enabled: !isMobile });
  useShortcut("app.refresh", () => void qc.invalidateQueries());

  useShortcut("app.settings", () => setShowAppSettings(true));
  useShortcut("board.search", () => setPaletteOpen(true), {
    enabled: !isMobile,
    when: ({ target }) =>
      !document.querySelector('[role="dialog"], dialog[open]') &&
      ![target, document.activeElement].some(
        (el) =>
          isEditableTarget(el) || (el instanceof Element && el.closest("[data-terminal], .xterm")),
      ),
  });

  const handleOpenTicket = (boardId: number, ticketId: number) => {
    setView("studio");
    setReveal((prev) => ({ seq: (prev?.seq ?? 0) + 1, target: { boardId, ticketId } }));
  };

  const boardSettingsBoard = boards.find((b) => b.id === boardSettingsId) ?? null;
  const archivedBoard = boards.find((b) => b.id === archivedBoardId) ?? null;

  const goToStudio = (request: StudioRequest) => {
    setView("studio");
    setStudioRequest(request);
  };
  const commands = () => {
    const actions = Object.fromEntries(
      ACTIONS.filter(({ id }) => hasShortcut(id)).map(({ id }) => [id, () => runShortcut(id)]),
    );
    return paletteCommands({
      onPage: setView,
      onBoard: (id) => setSelectedProject(id),
      projects: boards.map((board) => ({ id: String(board.id), label: board.name })),
      actions: {
        ...actions,
        "view.board": () => goToStudio("board"),
        "view.ticket": () => goToStudio("ticket"),
        "studio.mainView": () => goToStudio(mainView === "board" ? "ticket" : "board"),
        "ticket.create": () => goToStudio("new-ticket"),
        "director.open": director ? () => goToStudio("director") : undefined,
        "terminal.open": director ? () => goToStudio("terminal") : undefined,
        "director.start":
          director && !directorPower.isPending
            ? () => directorPower.mutate({ id: director.id, start: true })
            : undefined,
        "director.stop":
          director && !directorPower.isPending
            ? () => directorPower.mutate({ id: director.id, start: false })
            : undefined,
        "director.hide": director ? () => goToStudio("toggle-director") : undefined,
        "director.fullscreen": director ? () => goToStudio("fullscreen-director") : undefined,
      },
    });
  };

  const modals = (
    <>
      {archivedBoard && (
        <ArchivedDrawer open boardId={archivedBoard.id} onClose={() => setArchivedBoardId(null)} />
      )}
      {boardSettingsBoard && (
        <BoardSettings
          open
          board={boardSettingsBoard}
          onClose={() => setBoardSettingsId(null)}
          onDeleted={() => setBoardSettingsId(null)}
        />
      )}
      {showAppSettings && (
        <AppSettings
          open
          onClose={() => setShowAppSettings(false)}
          directorBoardId={director?.id}
          boards={boards}
          onNewBoard={() => {
            setShowAppSettings(false);
            setCreateBoardOpen(true);
          }}
          onOpenBoardSettings={(board) => {
            setShowAppSettings(false);
            setBoardSettingsId(board.id);
          }}
          onOpenArchived={(board) => {
            setShowAppSettings(false);
            setArchivedBoardId(board.id);
          }}
        />
      )}
      <CreateBoardModal
        open={createBoardOpen}
        onClose={() => setCreateBoardOpen(false)}
        onCreated={onBoardCreated}
      />
    </>
  );

  if (isMobile) {
    return (
      <div className="flex h-full min-w-0 flex-col bg-bg">
        <ApiVersionBanner />
        <PhoneApp
          boards={boards}
          projectBoards={projectBoards}
          director={director}
          onOpenSettings={() => setShowAppSettings(true)}
        />
        <TerminalsRoot />
        {modals}
      </div>
    );
  }

  return (
    <div className="flex h-full min-w-0 flex-col bg-bg">
      <TopBar
        view={view}
        onView={setView}
        mainView={mainView}
        onMainView={setMainView}
        projects={projectOptions}
        selectedProject={activeProjectFilter}
        onSelectProject={setSelectedProject}
        boardFilters={boardFilters}
        onBoardFilters={setBoardFilters}
        boardFilterOptions={boardFiltersShown ? boardFilterOptions : null}
        queueBoardId={queueBoardId}
        queueBoardName={queueBoardName}
        onOpenTicket={handleOpenTicket}
        onOpenSettings={() => setShowAppSettings(true)}
      />

      <ApiVersionBanner />

      <main className="min-h-0 flex-1 overflow-hidden">
        {view === "studio" ? (
          <Studio
            chosenDirector={chosenDirector}
            onChooseDirector={setChosenDirector}
            selectedProject={activeProjectFilter}
            onSelectProject={setSelectedProject}
            mainView={mainView}
            onMainViewChange={setMainView}
            reveal={reveal}
            boardFilters={boardFilters}
            request={studioRequest}
            onRequestHandled={clearStudioRequest}
          />
        ) : view === "progress" ? (
          <div className="h-full overflow-y-auto">
            <ProgressView stills={allProgressStills} />
          </div>
        ) : view === "insights" ? (
          <ModelInsightsView projects={projectOptions} selectedProject={activeProjectFilter} />
        ) : view === "research" ? (
          <ResearchView boards={projectOptions} project={activeProjectFilter} />
        ) : (
          <div className="h-full overflow-y-auto">
            <LabsView labs={allLabs} />
          </div>
        )}
      </main>

      <TerminalsRoot />
      {modals}
      {paletteOpen && (
        <CommandPalette
          boards={boards}
          commands={commands()}
          onClose={() => setPaletteOpen(false)}
          onTicket={handleOpenTicket}
        />
      )}
      {devToolbarEnabled && devToolbarPrefs.open && <DevToolbar />}
    </div>
  );
}
