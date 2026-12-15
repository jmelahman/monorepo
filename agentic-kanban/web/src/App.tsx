import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { api } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { activeTicketStore, openTicketRequestStore, useScalarStore } from "@/store";
import { AppSettings } from "@/components/AppSettings";
import { ArchivedDrawer } from "@/components/ArchivedDrawer";
import { Board } from "@/components/Board";
import { BoardSettings } from "@/components/BoardSettings";
import { Button, buttonClass } from "@/components/Button";
import { CreateBoardModal } from "@/components/CreateBoardForm";
import { DirectorDrawer, useInbox } from "@/components/DirectorDrawer";
import { DevToolbar } from "@/components/devToolbar/DevToolbar";
import { useDevToolbarPrefs } from "@/components/devToolbar/preferences";
import { HeaderMobileMenu } from "@/components/HeaderMobileMenu";
import { Overview } from "@/components/Overview/Overview";
import { Studio } from "@/components/Studio";
import { SessionCounter } from "@/components/SessionCounter";
import { Tab } from "@/components/Tab";
import { TerminalsRoot } from "@/components/TerminalsRoot";
import { useAccent } from "@/hooks/useAccent";
import { useBoardSubscription, type StreamStatus } from "@/hooks/useBoardSubscription";
import { useContrast } from "@/hooks/useContrast";
import { useDevToolbarEnabled } from "@/hooks/useDevToolbarEnabled";
import { useMediaQuery } from "@/hooks/useMediaQuery";
import { useThemeMode } from "@/hooks/useThemeMode";
import { useVisualViewportHeight } from "@/hooks/useVisualViewportHeight";
import { ArchiveIcon, CogIcon, HelpIcon, MenuIcon, PlusIcon } from "@/icons";
import { useShortcut } from "@/keys/useShortcut";
import { readActiveBoardId, writeActiveBoardId } from "@/storage";

const VIEW_KEY = "app.view";
// "overview" is the old panel canvas, kept without a tab until the studio
// replaces it in its tests too.
const VIEWS = ["studio", "board", "overview"] as const;
type AppView = (typeof VIEWS)[number];

function loadInitialView(): AppView {
  try {
    const raw = localStorage.getItem(VIEW_KEY);
    return VIEWS.find((v) => v === raw) ?? "studio";
  } catch {
    return "studio";
  }
}

// Pride Month: paint the wordmark in animated rainbow during June (month index 5).
function isPrideMonth(): boolean {
  return new Date().getMonth() === 5;
}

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
  const [streamStatus, setStreamStatus] = useState<StreamStatus>("closed");
  // EventSource fires a transient `onerror` during the initial connection
  // before `onopen` resolves, which would flash the banner on every refresh.
  // Only surface the banner if the error persists past a short grace window.
  const [showStreamError, setShowStreamError] = useState(false);
  const [showArchived, setShowArchived] = useState(false);
  const [showDirector, setShowDirector] = useState(false);
  const [showSettings, setShowSettings] = useState(false);
  const [showAppSettings, setShowAppSettings] = useState(false);
  const [createBoardOpen, setCreateBoardOpen] = useState(false);
  const isMobile = useMediaQuery("(max-width: 639px)");
  // Opt-in developer toolbar: the config flag (from `.kanban.toml`) gates
  // whether the Settings toggle and widget exist at all; the persisted `open`
  // pref (flipped from Settings → Developer) controls whether the widget shows.
  const devToolbarEnabled = useDevToolbarEnabled();
  const devToolbarPrefs = useDevToolbarPrefs();

  const onBoardCreated = (b: { id: number }) => {
    qc.invalidateQueries({ queryKey: queryKeys.boards });
    setActiveId(b.id);
    setView("board");
  };

  const activeBoard =
    activeId != null ? (boardsQ.data?.find((b) => b.id === activeId) ?? null) : null;
  const noBoards = boardsQ.data?.length === 0;

  // When the board's mount path is a visible git repo but no repo_path is
  // linked, badge the settings icon to nudge the user toward enabling git
  // features. Skipped when the path isn't visible to the kanban container
  // (state="unknown") — we can't know either way.
  const mountPath = activeBoard?.mount_path ?? "";
  const repoPath = activeBoard?.repo_path ?? "";
  const fsCheckQ = useQuery({
    queryKey: ["fsCheck", mountPath],
    queryFn: () => api.fsCheck(mountPath),
    enabled: !!mountPath && !repoPath,
    staleTime: 30_000,
  });
  const suggestRepoLink = !repoPath && fsCheckQ.data?.state === "git";

  useEffect(() => {
    if (activeId == null && boardsQ.data && boardsQ.data.length > 0) {
      const remembered = readActiveBoardId();
      const fallback = boardsQ.data[0].id;
      setActiveId(
        remembered != null && boardsQ.data.some((b) => b.id === remembered) ? remembered : fallback,
      );
    }
  }, [boardsQ.data, activeId]);

  useEffect(() => {
    if (activeId != null) writeActiveBoardId(activeId);
    // Selection lives outside the board; clear it when the board changes so a
    // ticket-id from board A doesn't leak into board B's pane.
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
    try {
      localStorage.setItem(VIEW_KEY, view);
    } catch {
      // ignore
    }
  }, [view]);

  // A tapped notification (or its cold-start deep link) asks for a ticket;
  // the studio can show any board's session, so route there and let it
  // consume the request.
  const openTicketRequest = useScalarStore(openTicketRequestStore);
  useEffect(() => {
    if (openTicketRequest) setView("studio");
  }, [openTicketRequest]);

  const cycleBoard = (delta: 1 | -1) => {
    const boards = boardsQ.data;
    if (!boards || boards.length < 2) return;
    const idx = boards.findIndex((b) => b.id === activeId);
    if (idx < 0) return;
    const next = (idx + delta + boards.length) % boards.length;
    setActiveId(boards[next].id);
  };
  useShortcut("board.next", () => cycleBoard(1), { enabled: view === "board" });
  useShortcut("board.prev", () => cycleBoard(-1), {
    enabled: view === "board",
  });
  useShortcut("board.create", () => setCreateBoardOpen(true), { enabled: view !== "studio" });

  // Drives the connection-status banner. Only meaningful in the board view —
  // the studio manages its own per-board subscriptions inside the tree, and a
  // single banner across N streams would be misleading.
  useBoardSubscription(view === "board" ? activeId : null, setStreamStatus);

  const boardSelect =
    view === "board" ? (
      <select
        aria-label="Board"
        className="h-7 min-w-0 max-w-[40vw] cursor-pointer rounded bg-surface px-2 text-sm"
        value={activeId ?? ""}
        onChange={(e) => setActiveId(e.target.value ? Number(e.target.value) : null)}
      >
        <option value="">Select a board</option>
        {(boardsQ.data ?? []).map((b) => (
          <option key={b.id} value={b.id}>
            {b.name}
          </option>
        ))}
      </select>
    ) : null;

  return (
    <div className="flex h-full min-w-0 flex-col">
      <header className="flex flex-nowrap items-center gap-x-3 gap-y-2 border-b border-border py-2 pr-3 sm:flex-wrap md:pl-3">
        <h1
          className={`hidden text-lg font-semibold md:block ${isPrideMonth() ? "rainbow-text" : ""}`}
        >
          Kanban
        </h1>
        <nav className="flex shrink-0 self-stretch -my-2">
          <Tab active={view === "studio"} onClick={() => setView("studio")} label="studio" />
          <Tab active={view === "board"} onClick={() => setView("board")} label="board" />
        </nav>
        {isMobile ? (
          <div className="ml-auto flex shrink-0 items-center gap-2">
            {boardSelect}
            {view === "board" && activeBoard?.repo_path && (
              <DirectorButton boardId={activeBoard.id} onOpen={() => setShowDirector(true)} />
            )}
            <SessionCounter onActivate={() => setView("studio")} />
            <HeaderMobileMenu
              onNewBoard={view !== "studio" ? () => setCreateBoardOpen(true) : null}
              onArchived={view === "board" && activeId != null ? () => setShowArchived(true) : null}
              onBoardSettings={view === "board" && activeBoard ? () => setShowSettings(true) : null}
              onAppSettings={() => setShowAppSettings(true)}
              suggestRepoLink={!!suggestRepoLink}
            />
          </div>
        ) : (
          <div className="ml-auto flex flex-wrap items-center justify-end gap-2">
            {boardSelect}
            {view === "board" && activeBoard?.repo_path && (
              <DirectorButton boardId={activeBoard.id} onOpen={() => setShowDirector(true)} />
            )}
            <SessionCounter onActivate={() => setView("studio")} />
            {view !== "studio" && (
              <Button
                variant="neutral"
                size="icon"
                className="gap-1 lg:w-auto lg:px-2 lg:text-xs"
                onClick={() => setCreateBoardOpen(true)}
                aria-label="New board"
                title="New board"
              >
                <PlusIcon />
                <span className="hidden lg:inline">new board</span>
              </Button>
            )}
            {view === "board" && activeId != null && (
              <Button
                variant="neutral"
                size="icon"
                className="gap-1 lg:w-auto lg:px-2 lg:text-xs"
                onClick={() => setShowArchived(true)}
                aria-label="Archived tickets"
                title="Archived tickets"
              >
                <ArchiveIcon />
                <span className="hidden lg:inline">archived</span>
              </Button>
            )}
            <a
              href="https://jamison.lahman.dev/agentic-kanban/guide/"
              target="_blank"
              rel="noopener noreferrer"
              aria-label="Help"
              title="Help"
              className={buttonClass("neutral", "icon")}
            >
              <HelpIcon />
            </a>
            {view === "board" && activeBoard && (
              <span className="relative inline-flex">
                <Button
                  variant="neutral"
                  size="icon"
                  onClick={() => setShowSettings(true)}
                  aria-label="Board settings"
                  title={
                    suggestRepoLink
                      ? "Board settings: git repo detected, link it for branches and pull requests"
                      : "Board settings"
                  }
                >
                  <CogIcon />
                </Button>
                {suggestRepoLink && (
                  <span
                    aria-hidden
                    className="pointer-events-none absolute -right-0.5 -top-0.5 h-2 w-2 rounded-full bg-accent-500 ring-2 ring-bg"
                  />
                )}
              </span>
            )}
            <Button
              variant="neutral"
              size="icon"
              onClick={() => setShowAppSettings(true)}
              aria-label="App settings"
              title="App settings"
            >
              <MenuIcon />
            </Button>
          </div>
        )}
      </header>
      {view === "board" && activeId != null && showStreamError && (
        <div
          role="status"
          className="border-b border-warning-border bg-warning-bg px-4 py-1 text-xs text-warning-fg"
        >
          Live updates disconnected. Reconnecting…
        </div>
      )}
      <main className="min-h-0 flex-1 overflow-hidden">
        {view === "studio" ? (
          <Studio />
        ) : view === "overview" ? (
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
      {view === "board" && activeId != null && showDirector && (
        <DirectorDrawer boardId={activeId} onClose={() => setShowDirector(false)} />
      )}
      {view === "board" && activeId != null && showArchived && (
        <ArchivedDrawer open boardId={activeId} onClose={() => setShowArchived(false)} />
      )}
      {view === "board" && activeBoard && showSettings && (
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
      {showAppSettings && <AppSettings open onClose={() => setShowAppSettings(false)} />}
      <CreateBoardModal
        open={createBoardOpen}
        onClose={() => setCreateBoardOpen(false)}
        onCreated={onBoardCreated}
      />
      {devToolbarEnabled && devToolbarPrefs.open && <DevToolbar />}
    </div>
  );
}

// DirectorButton opens the board's director, badged with how many of its
// questions wait on the user.
function DirectorButton({ boardId, onOpen }: { boardId: number; onOpen: () => void }) {
  const waiting = useInbox(boardId).data?.length ?? 0;
  return (
    <span className="relative inline-flex">
      <Button
        variant={waiting > 0 ? "primary" : "neutral"}
        size="sm"
        className="h-7"
        onClick={onOpen}
        title={waiting > 0 ? `${waiting} question${waiting === 1 ? "" : "s"} need you` : "Director"}
      >
        {waiting > 0 ? `needs you · ${waiting}` : "director"}
      </Button>
    </span>
  );
}
