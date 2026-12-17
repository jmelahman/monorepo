import { useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useMemo, useState } from "react";
import {
  api,
  type Board as BoardType,
  type Lab,
  type ProgressStill,
  type QueueSummary,
} from "@/api/client";
import { queryKeys } from "@/api/keys";
import { ApiVersionBanner } from "@/components/ApiVersionBanner";
import { AppSettings } from "@/components/AppSettings";
import { ArchivedDrawer } from "@/components/ArchivedDrawer";
import { Board } from "@/components/Board";
import { BoardSettings } from "@/components/BoardSettings";
import { Button } from "@/components/Button";
import { CreateBoardModal } from "@/components/CreateBoardForm";
import { DirectorDrawer } from "@/components/DirectorDrawer";
import { DevToolbar } from "@/components/devToolbar/DevToolbar";
import { useDevToolbarPrefs } from "@/components/devToolbar/preferences";
import { LabsView, type BoardLab } from "@/components/LabsView";
import { Overview } from "@/components/Overview/Overview";
import { PhoneStudio } from "@/components/PhoneStudio";
import { ProgressView, type BoardProgressStill } from "@/components/ProgressView";
import { Studio, type RevealRequest } from "@/components/Studio";
import { queueTarget, type MainView } from "@/components/studio/shell";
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
import { useBoardSubscription, type StreamStatus } from "@/hooks/useBoardSubscription";
import { useContrast } from "@/hooks/useContrast";
import { useDevToolbarEnabled } from "@/hooks/useDevToolbarEnabled";
import { useMediaQuery } from "@/hooks/useMediaQuery";
import { useThemeMode } from "@/hooks/useThemeMode";
import { useVisualViewportHeight } from "@/hooks/useVisualViewportHeight";
import { useShortcut } from "@/keys/useShortcut";
import { readActiveBoardId, writeActiveBoardId } from "@/storage";
import { activeTicketStore, openTicketRequestStore, useScalarStore } from "@/store";

const VIEW_KEY = "app.view";
const DIRECTOR_BOARD_KEY = "studio.director.board";
const MAIN_VIEW_KEY = "studio.main";
const PROJECT_KEY = "studio.project";
const VIEWS = ["studio", "progress", "labs", "board", "overview"] as const;
type AppView = (typeof VIEWS)[number];

function loadInitialView(): AppView {
  try {
    const params = new URLSearchParams(window.location.search);
    const paramView = params.get("view");
    if (paramView && (VIEWS as readonly string[]).includes(paramView)) {
      return paramView as AppView;
    }
    if (window.location.hash === "#board") return "board";
    if (window.location.hash === "#overview") return "overview";
    const raw = localStorage.getItem(VIEW_KEY);
    if (raw === "studio" || raw === "progress" || raw === "labs") return raw;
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
  const [activeId, setActiveId] = useState<number | null>(null);
  const [view, setView] = useState<AppView>(loadInitialView);
  const [chosenDirector, setChosenDirector] = useState<number | null>(() =>
    readJSON(DIRECTOR_BOARD_KEY, null),
  );
  const [selectedProject, setSelectedProject] = useState<string>(() =>
    readJSON(PROJECT_KEY, "all"),
  );
  const [mainView, setMainView] = useState<MainView>(() =>
    readJSON<MainView>(MAIN_VIEW_KEY, "ticket") === "board" ? "board" : "ticket",
  );
  const [reveal, setReveal] = useState<RevealRequest | null>(null);
  const [streamStatus, setStreamStatus] = useState<StreamStatus>("closed");
  const [showStreamError, setShowStreamError] = useState(false);
  const [showArchived, setShowArchived] = useState(false);
  const [showDirector, setShowDirector] = useState(false);
  const [showSettings, setShowSettings] = useState(false);
  const [showAppSettings, setShowAppSettings] = useState(false);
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
  const projectBoards = useMemo(() => projectBoardsFor(boards, director), [boards, director]);
  const activeProjectFilter =
    selectedProject === "all" || projectBoards.some((b) => String(b.id) === selectedProject)
      ? selectedProject
      : "all";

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

  const onBoardCreated = (b: { id: number }) => {
    qc.invalidateQueries({ queryKey: queryKeys.boards });
    setActiveId(b.id);
    setView("board");
  };

  const activeBoard = activeId != null ? (boards.find((b) => b.id === activeId) ?? null) : null;
  const noBoards = boardsQ.data?.length === 0;

  useEffect(() => {
    if (activeId == null && boards.length > 0) {
      const remembered = readActiveBoardId();
      const fallback = boards[0].id;
      setActiveId(
        remembered != null && boards.some((b) => b.id === remembered) ? remembered : fallback,
      );
    }
  }, [boards, activeId]);

  useEffect(() => {
    if (activeId != null) writeActiveBoardId(activeId);
    activeTicketStore.set(null);
  }, [activeId]);

  useEffect(() => {
    if (streamStatus !== "error") {
      setShowStreamError(false);
      return;
    }
    const t = setTimeout(() => setShowStreamError(true), 1500);
    return () => clearTimeout(t);
  }, [streamStatus]);

  useEffect(() => {
    if (view === "studio" || view === "progress" || view === "labs") {
      try {
        localStorage.setItem(VIEW_KEY, view);
      } catch {
        // ignore
      }
    }
  }, [view]);

  const effectiveView: AppView = view;

  const openTicketRequest = useScalarStore(openTicketRequestStore);
  // The phone studio shows only the director, so a phone opens the ticket in
  // the overview's drill-in session instead.
  useEffect(() => {
    if (openTicketRequest) setView(isMobile ? "overview" : "studio");
  }, [openTicketRequest, isMobile]);

  const cycleBoard = (delta: 1 | -1) => {
    if (boards.length < 2) return;
    const idx = boards.findIndex((b) => b.id === activeId);
    if (idx < 0) return;
    const next = (idx + delta + boards.length) % boards.length;
    setActiveId(boards[next].id);
  };
  useShortcut("board.next", () => cycleBoard(1), { enabled: effectiveView === "board" });
  useShortcut("board.prev", () => cycleBoard(-1), { enabled: effectiveView === "board" });
  useShortcut("board.create", () => setCreateBoardOpen(true), {
    enabled: effectiveView === "board",
  });

  useBoardSubscription(effectiveView === "board" ? activeId : null, setStreamStatus);

  useShortcut("app.refresh", () => void qc.invalidateQueries());

  const handleQueueOpen = (summary: QueueSummary | null) => {
    setView("studio");
    setReveal((prev) => ({ seq: (prev?.seq ?? 0) + 1, target: queueTarget(summary) }));
  };

  if (isMobile && effectiveView !== "board" && effectiveView !== "overview") {
    return (
      <div className="flex h-full min-w-0 flex-col bg-bg">
        <ApiVersionBanner />
        <PhoneStudio director={director} onOpenSettings={() => setShowAppSettings(true)} />
        {showAppSettings && (
          <AppSettings
            open
            onClose={() => setShowAppSettings(false)}
            directorBoardId={director?.id}
          />
        )}
      </div>
    );
  }

  return (
    <div className="flex h-full min-w-0 flex-col bg-bg">
      <TopBar
        view={effectiveView}
        onView={setView}
        mainView={mainView}
        onMainView={setMainView}
        projects={projectOptions}
        selectedProject={activeProjectFilter}
        onSelectProject={setSelectedProject}
        queueBoardId={queueBoardId}
        onQueueOpen={handleQueueOpen}
        onOpenSettings={() => setShowAppSettings(true)}
      >
        {effectiveView === "board" && (
          <select
            aria-label="Board"
            className="h-8 min-w-0 max-w-[30vw] cursor-pointer border border-border-strong bg-surface px-2 text-xs text-fg"
            value={activeId ?? ""}
            onChange={(e) => setActiveId(e.target.value ? Number(e.target.value) : null)}
          >
            <option value="">Select a board</option>
            {boards.map((b) => (
              <option key={b.id} value={b.id}>
                {b.name}
              </option>
            ))}
          </select>
        )}
      </TopBar>

      <ApiVersionBanner />

      {effectiveView === "board" && activeId != null && showStreamError && (
        <div
          role="status"
          className="border-b border-warning-border bg-warning-bg px-4 py-1 text-xs text-warning-fg"
        >
          Live updates disconnected. Reconnecting…
        </div>
      )}

      <main className="min-h-0 flex-1 overflow-hidden">
        {effectiveView === "studio" ? (
          <Studio
            chosenDirector={chosenDirector}
            onChooseDirector={setChosenDirector}
            selectedProject={activeProjectFilter}
            onSelectProject={setSelectedProject}
            mainView={mainView}
            onMainViewChange={setMainView}
            reveal={reveal}
          />
        ) : effectiveView === "progress" ? (
          <div className="h-full overflow-y-auto">
            <ProgressView stills={allProgressStills} />
          </div>
        ) : effectiveView === "labs" ? (
          <div className="h-full overflow-y-auto">
            <LabsView labs={allLabs} />
          </div>
        ) : effectiveView === "overview" ? (
          <Overview />
        ) : activeId != null ? (
          <Board boardId={activeId} />
        ) : noBoards ? (
          <div className="flex h-full flex-col items-center justify-center gap-3 p-4 text-center">
            <p className="text-sm text-fg">No boards yet.</p>
            <p className="max-w-sm text-sm text-fg-muted">
              A board tracks one git repository. Each ticket on it gets its own branch, worktree and
              agent session.
            </p>
            <Button variant="primary" size="lg" onClick={() => setCreateBoardOpen(true)}>
              create a board
            </Button>
          </div>
        ) : null}
      </main>

      <TerminalsRoot />
      {effectiveView === "board" && activeId != null && showDirector && (
        <DirectorDrawer boardId={activeId} onClose={() => setShowDirector(false)} />
      )}
      {effectiveView === "board" && activeId != null && showArchived && (
        <ArchivedDrawer open boardId={activeId} onClose={() => setShowArchived(false)} />
      )}
      {effectiveView === "board" && activeBoard && showSettings && (
        <BoardSettings
          open
          board={activeBoard}
          onClose={() => setShowSettings(false)}
          onDeleted={() => {
            setShowSettings(false);
            setActiveId(null);
          }}
        />
      )}
      {showAppSettings && (
        <AppSettings
          open
          onClose={() => setShowAppSettings(false)}
          directorBoardId={director?.id}
        />
      )}
      <CreateBoardModal
        open={createBoardOpen}
        onClose={() => setCreateBoardOpen(false)}
        onCreated={onBoardCreated}
      />
      {devToolbarEnabled && devToolbarPrefs.open && <DevToolbar />}
    </div>
  );
}
