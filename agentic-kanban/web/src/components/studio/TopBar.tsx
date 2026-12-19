import { useEffect, useRef, useState } from "react";
import { useClickOutside } from "@/hooks/useClickOutside";
import { SlidersIcon } from "@/icons";
import { isEditableTarget } from "@/keys/dispatcher";
import { useShortcut } from "@/keys/useShortcut";
import { formatBinding } from "@/keys/serialize";
import { getBinding } from "@/keys/storage";
import {
  activeFilterCount,
  type BoardTicketFilters,
  filterSummaryLabel,
  specificReporterOptions,
} from "./boardFilter";
import { QueueChip } from "./QueueChip";
import type { MainView } from "./shell";

export type TopView = "studio" | "progress" | "labs" | "insights";

export type ProjectOption = { id: string; label: string };

const TABS: { view: TopView; label: string }[] = [
  { view: "studio", label: "Studio" },
  { view: "progress", label: "Progress" },
  { view: "labs", label: "Labs" },
  { view: "insights", label: "Insights" },
];

// TopBar is the Studio shell's header: the view tabs, the BOARD | TICKET
// switch, the composite project/label/reporter filter, the queue chip and
// Settings.
export function TopBar({
  view,
  onView,
  mainView,
  onMainView,
  projects,
  selectedProject,
  onSelectProject,
  boardFilters,
  onBoardFilters,
  boardFilterOptions,
  boardSearch,
  onBoardSearch,
  queueBoardId,
  queueBoardName,
  onOpenTicket,
  onOpenSettings,
}: {
  view: TopView;
  onView: (view: TopView) => void;
  mainView: MainView;
  onMainView: (view: MainView) => void;
  projects: ProjectOption[];
  selectedProject: string;
  onSelectProject: (project: string) => void;
  boardFilters: BoardTicketFilters;
  onBoardFilters: (filters: BoardTicketFilters) => void;
  // Label and reporter choices; null hides those menus (they filter only the
  // Studio's Board view).
  boardFilterOptions: { labels: string[]; reporters: string[]; matchCount: number } | null;
  boardSearch: string;
  onBoardSearch: (query: string) => void;
  queueBoardId: number | null;
  queueBoardName?: string;
  onOpenTicket: (boardId: number, ticketId: number) => void;
  onOpenSettings: () => void;
}) {
  const inStudio = view === "studio";
  return (
    <header className="flex h-9 shrink-0 items-center gap-6 border-b border-border bg-bg pr-5 font-mono text-[13px]">
      <nav aria-label="Views" className="flex h-full gap-6">
        {TABS.map((t) => (
          <ViewTab
            key={t.view}
            label={t.label}
            active={view === t.view}
            onClick={() => onView(t.view)}
          />
        ))}
      </nav>

      {inStudio && <MainViewSwitch value={mainView} onChange={onMainView} />}

      {(projects.length > 0 || boardFilterOptions) && (
        <FilterMenu
          projects={projects}
          selectedProject={selectedProject}
          onSelectProject={onSelectProject}
          boardFilters={boardFilters}
          onBoardFilters={onBoardFilters}
          boardFilterOptions={boardFilterOptions}
        />
      )}

      {boardFilterOptions && (
        <BoardSearch
          query={boardSearch}
          onQuery={onBoardSearch}
          count={boardFilterOptions.matchCount}
        />
      )}

      <span className="ml-auto flex min-w-0 items-center gap-1">
        <QueueChip boardId={queueBoardId} boardName={queueBoardName} onOpenTicket={onOpenTicket} />
        <button
          type="button"
          onClick={onOpenSettings}
          aria-label="Settings"
          title="Settings"
          className="flex shrink-0 items-center p-1 text-fg-muted hover:text-accent-500"
        >
          <SlidersIcon size={18} />
        </button>
      </span>
    </header>
  );
}

function BoardSearch({
  query,
  onQuery,
  count,
}: {
  query: string;
  onQuery: (query: string) => void;
  count: number;
}) {
  const input = useRef<HTMLInputElement>(null);
  useShortcut("board.search", () => input.current?.focus(), {
    when: (event) =>
      input.current !== null &&
      !document.querySelector('[role="dialog"]') &&
      ![event.target, document.activeElement].some(
        (el) =>
          isEditableTarget(el) || (el instanceof Element && el.closest("[data-terminal], .xterm")),
      ),
  });
  const binding = getBinding("board.search");
  return (
    <div className="flex min-w-0 items-center gap-2">
      <input
        ref={input}
        type="search"
        aria-label="Search tickets"
        placeholder="Search tickets"
        title={binding ? `Search tickets (${formatBinding(binding)})` : "Search tickets"}
        value={query}
        onChange={(e) => onQuery(e.target.value)}
        onKeyDown={(e) => {
          if (e.key !== "Escape" || e.nativeEvent.isComposing) return;
          e.preventDefault();
          e.stopPropagation();
          onQuery("");
          e.currentTarget.blur();
        }}
        className="h-7 w-36 min-w-0 border border-border-strong bg-bg px-2 text-[12px] text-fg placeholder:text-fg-dim focus:border-accent-500 focus:outline-none"
      />
      <output className="shrink-0 whitespace-nowrap text-[11px] text-fg-muted">
        {query.trim() && `${count} ${count === 1 ? "match" : "matches"}`}
      </output>
    </div>
  );
}

function ViewTab({
  label,
  active,
  onClick,
}: {
  label: string;
  active: boolean;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-current={active || undefined}
      className={`flex shrink-0 items-center border-b-2 pt-0.5 font-mono text-[13px] uppercase tracking-[0.08em] transition-colors ${
        active
          ? "border-accent-500 text-accent-500"
          : "border-transparent text-fg-muted hover:text-fg"
      }`}
    >
      {label}
    </button>
  );
}

// MainViewSwitch is the BOARD | TICKET segmented control.
function MainViewSwitch({
  value,
  onChange,
}: {
  value: MainView;
  onChange: (view: MainView) => void;
}) {
  const key = getBinding("studio.mainView");
  const hint = key ? ` (${formatBinding(key)} toggles)` : "";
  const options: { view: MainView; label: string; title: string }[] = [
    { view: "board", label: "Board", title: `Board view${hint}` },
    { view: "ticket", label: "Ticket", title: `Sidebar and ticket view${hint}` },
  ];
  return (
    <fieldset aria-label="Main view" className="flex shrink-0 border border-border-strong">
      {options.map((o) => {
        const active = value === o.view;
        return (
          <button
            key={o.view}
            type="button"
            title={o.title}
            aria-pressed={active}
            onClick={() => onChange(o.view)}
            className={`px-3 py-1 font-mono text-[12px] uppercase tracking-[0.08em] ${
              active
                ? "bg-accent-600 text-primary-fg"
                : "text-fg-muted hover:bg-surface-2 hover:text-fg"
            }`}
          >
            {o.label}
          </button>
        );
      })}
    </fieldset>
  );
}

const SELECT_CLASS =
  "h-7 w-full min-w-0 cursor-pointer border border-border-strong bg-bg px-1.5 font-mono text-[12px] text-fg hover:border-accent-500 focus:border-accent-500 focus:outline-none";

// FilterMenu is the header's one filter button: a "Filters · N" summary that
// opens the project, label and reporter menus in a popover.
function FilterMenu({
  projects,
  selectedProject,
  onSelectProject,
  boardFilters,
  onBoardFilters,
  boardFilterOptions,
}: {
  projects: ProjectOption[];
  selectedProject: string;
  onSelectProject: (project: string) => void;
  boardFilters: BoardTicketFilters;
  onBoardFilters: (filters: BoardTicketFilters) => void;
  boardFilterOptions: { labels: string[]; reporters: string[] } | null;
}) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement | null>(null);
  useClickOutside(ref, () => setOpen(false), { enabled: open });
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        setOpen(false);
      }
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, [open]);

  const active = activeFilterCount([
    projects.length > 0 ? selectedProject : undefined,
    ...(boardFilterOptions ? [boardFilters.label, boardFilters.reporter] : []),
  ]);

  return (
    <div ref={ref} className="relative shrink-0">
      <button
        type="button"
        aria-haspopup="dialog"
        aria-expanded={open}
        title="Filter by project, label and reporter"
        onClick={() => setOpen((v) => !v)}
        className={`flex h-8 items-center gap-1.5 border px-2.5 font-mono text-[13px] hover:border-accent-500 ${
          active > 0 ? "border-accent-500 text-accent-500" : "border-border-strong text-fg"
        }`}
      >
        {filterSummaryLabel(active)}
        <span aria-hidden className="text-[10px] text-fg-muted">
          ▾
        </span>
      </button>
      {open && (
        <dialog
          open
          aria-label="Filters"
          className="absolute left-0 top-full z-(--z-popover) m-0 mt-1 grid w-[300px] max-w-[calc(100vw-2rem)] grid-cols-[auto_1fr] items-center gap-x-3 gap-y-2 border border-border-strong bg-bg p-3 font-mono text-[12px] text-fg shadow-lg"
        >
          {projects.length > 0 && (
            <>
              <span className="text-[11px] uppercase tracking-[0.08em] text-fg-dim">Project</span>
              <select
                aria-label="Project"
                title="Project shown in every view"
                value={selectedProject}
                onChange={(e) => onSelectProject(e.target.value)}
                className={SELECT_CLASS}
              >
                <option value="all">All projects</option>
                {projects.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.label}
                  </option>
                ))}
              </select>
            </>
          )}
          {boardFilterOptions && (
            <>
              <span className="text-[11px] uppercase tracking-[0.08em] text-fg-dim">Label</span>
              <select
                aria-label="Label filter"
                title="Filter cards by label"
                value={boardFilters.label}
                onChange={(e) => onBoardFilters({ ...boardFilters, label: e.target.value })}
                className={SELECT_CLASS}
              >
                <option value="all">All labels</option>
                {boardFilterOptions.labels.map((l) => (
                  <option key={l} value={l}>
                    {l}
                  </option>
                ))}
              </select>
              <span className="text-[11px] uppercase tracking-[0.08em] text-fg-dim">Reporter</span>
              <select
                aria-label="Reporter filter"
                title="Filter cards by reporter"
                value={boardFilters.reporter}
                onChange={(e) => onBoardFilters({ ...boardFilters, reporter: e.target.value })}
                className={SELECT_CLASS}
              >
                <option value="all">All reporters</option>
                <option value="user">User</option>
                <option value="agent">Agents</option>
                {specificReporterOptions(boardFilterOptions.reporters).map((r) => (
                  <option key={r} value={r}>
                    {r}
                  </option>
                ))}
              </select>
            </>
          )}
        </dialog>
      )}
    </div>
  );
}
