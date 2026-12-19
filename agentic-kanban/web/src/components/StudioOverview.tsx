import { useQueries } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import type { Board, Column } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { useBoardSubscription } from "@/hooks/useBoardSubscription";
import { fetchBoardStructure, type BoardStructure, useSession, useTicket } from "@/store";
import { projectLabel } from "./studioHelpers";
import { HarnessIcon, harnessClass } from "./HarnessBadge";
import { type SidebarFlagTone, ticketStatusTag } from "./studio/ticketPane";

function columnRank(name: string): number {
  const n = name.trim().toLowerCase();
  if (n === "review" || n === "in review") return 0;
  if (n === "doing" || n === "in progress" || n === "active") return 1;
  if (n === "blocked") return 2;
  if (n === "ready" || n === "todo" || n === "to do") return 3;
  if (n === "backlog") return 4;
  if (n === "done" || n === "completed" || n === "closed") return 99;
  return 5;
}

function orderColumns(columns: Column[], selectedColumnId: number | null): Column[] {
  return [...columns]
    .filter((c) => columnRank(c.name) < 99 || c.id === selectedColumnId)
    .sort((a, b) => {
      const ra = columnRank(a.name);
      const rb = columnRank(b.name);
      if (ra !== rb) return ra - rb;
      return a.position - b.position;
    });
}

const FLAG_TONE_CLASS: Record<SidebarFlagTone, string> = {
  waiting: "text-accent-500",
  review: "text-accent-500",
  working: "text-success",
  stalled: "text-danger",
  attention: "text-warning",
  session: "text-fg-dim",
};

export function StudioOverview({
  boards,
  director,
  selectedProject: controlledProject,
  onSelectProject,
  waitingSlugs,
  selectedTicketId,
  onSelectTicket,
  onNewTicket,
}: {
  boards: Board[];
  director: Board | null;
  selectedProject?: string;
  onSelectProject?: (project: string) => void;
  waitingSlugs: ReadonlySet<string>;
  selectedTicketId: number | null;
  onSelectTicket: (
    boardId: number,
    ticketId: number,
    opts?: { tab?: "info" | "agent"; openLab?: boolean },
  ) => void;
  onNewTicket?: () => void;
}) {
  const [localProject, setLocalProject] = useState<string>("all");
  const selectedProject = controlledProject ?? localProject;
  const setSelectedProject = (next: string) => {
    setLocalProject(next);
    onSelectProject?.(next);
  };

  const structures = useQueries({
    queries: boards.map((b) => ({
      queryKey: queryKeys.board(b.id),
      queryFn: () => fetchBoardStructure(b.id),
    })),
  });

  const projects = useMemo(
    () =>
      boards.map((b, i) => ({
        board: b,
        label: projectLabel(b, director),
        structure: structures[i]?.data,
      })),
    [boards, director, structures],
  );

  const activeFilter =
    selectedProject === "all" || projects.some((p) => String(p.board.id) === selectedProject)
      ? selectedProject
      : "all";

  const visibleProjects =
    activeFilter === "all" ? projects : projects.filter((p) => String(p.board.id) === activeFilter);

  return (
    <div className="flex h-full min-h-0 flex-col bg-bg">
      <div className="flex h-[44px] shrink-0 items-center gap-[14px] overflow-x-auto border-b border-border px-4">
        <button
          type="button"
          onClick={() => setSelectedProject("all")}
          className={`shrink-0 border-b-2 bg-transparent py-0.5 font-mono text-[12px] ${
            activeFilter === "all"
              ? "border-accent-500 text-fg"
              : "border-transparent text-fg-dim hover:text-fg"
          }`}
        >
          All
        </button>
        {projects.map((p) => {
          const id = String(p.board.id);
          const cur = activeFilter === id;
          return (
            <button
              key={p.board.id}
              type="button"
              onClick={() => setSelectedProject(id)}
              className={`shrink-0 border-b-2 bg-transparent py-0.5 font-mono text-[12px] ${
                cur ? "border-accent-500 text-fg" : "border-transparent text-fg-dim hover:text-fg"
              }`}
            >
              {p.label}
            </button>
          );
        })}
        {onNewTicket && (
          <button
            type="button"
            onClick={onNewTicket}
            className="ml-auto shrink-0 border border-border-strong px-2.5 py-1 font-mono text-[12px] text-fg hover:border-accent-500 hover:bg-surface-2"
          >
            New ticket
          </button>
        )}
      </div>

      <div className="flex-1 overflow-y-auto pb-4 pt-2">
        {projects.length === 0 ? (
          <p className="px-4 py-3 text-sm text-fg-muted">No projects yet.</p>
        ) : (
          visibleProjects.map((p) => (
            <ProjectSection
              key={p.board.id}
              board={p.board}
              label={p.label}
              structure={p.structure}
              waitingSlugs={waitingSlugs}
              selectedTicketId={selectedTicketId}
              onSelectTicket={onSelectTicket}
            />
          ))
        )}
      </div>
    </div>
  );
}

function ProjectSection({
  board,
  label,
  structure,
  waitingSlugs,
  selectedTicketId,
  onSelectTicket,
}: {
  board: Board;
  label: string;
  structure: BoardStructure | undefined;
  waitingSlugs: ReadonlySet<string>;
  selectedTicketId: number | null;
  onSelectTicket: (
    boardId: number,
    ticketId: number,
    opts?: { tab?: "info" | "agent"; openLab?: boolean },
  ) => void;
}) {
  useBoardSubscription(board.id);

  const selectedColumnId = useMemo(() => {
    if (!structure || selectedTicketId == null) return null;
    for (const [colId, ids] of Object.entries(structure.ticketIdsByColumn)) {
      if (ids.includes(selectedTicketId)) return Number(colId);
    }
    return null;
  }, [structure, selectedTicketId]);

  const orderedCols = useMemo(
    () => (structure ? orderColumns(structure.columns, selectedColumnId) : []),
    [structure, selectedColumnId],
  );

  return (
    <div data-studio-project={label}>
      <div className="mx-4 mb-0.5 mt-[14px] font-mono text-[12px] font-medium uppercase tracking-[0.08em] text-fg">
        {label}
      </div>
      {orderedCols.map((col) => {
        const ids = structure?.ticketIdsByColumn[col.id] ?? [];
        if (ids.length === 0) return null;
        const hasSelected = selectedTicketId != null && ids.includes(selectedTicketId);
        return (
          <div key={col.id}>
            <div
              className={`px-4 pb-1 pl-7 pt-2 font-mono text-[11px] font-medium tracking-[0.04em] ${
                hasSelected ? "text-accent-500" : "text-fg-dim"
              }`}
            >
              {col.name}
              {"  "}
              {ids.length}
            </div>
            {ids.map((tid) => (
              <StudioTicketRow
                key={tid}
                boardId={board.id}
                ticketId={tid}
                columnName={col.name}
                sessionId={structure?.sessionIdByTicket[tid] ?? null}
                waitingSlugs={waitingSlugs}
                selected={selectedTicketId === tid}
                onSelect={onSelectTicket}
              />
            ))}
          </div>
        );
      })}
    </div>
  );
}

function StudioTicketRow({
  boardId,
  ticketId,
  columnName,
  sessionId,
  waitingSlugs,
  selected,
  onSelect,
}: {
  boardId: number;
  ticketId: number;
  columnName: string;
  sessionId: number | null;
  waitingSlugs: ReadonlySet<string>;
  selected: boolean;
  onSelect: (
    boardId: number,
    ticketId: number,
    opts?: { tab?: "info" | "agent"; openLab?: boolean },
  ) => void;
}) {
  const ticket = useTicket(ticketId);
  const session = useSession(sessionId);
  if (!ticket) return null;

  const isWaiting = Boolean(ticket.slug && waitingSlugs.has(ticket.slug));
  const tag = ticketStatusTag(columnName, isWaiting, session);

  return (
    <button
      type="button"
      onClick={() => onSelect(boardId, ticketId)}
      aria-current={selected ? "true" : undefined}
      data-studio-ticket={ticketId}
      title={ticket.title}
      className={`flex w-full items-baseline gap-2.5 py-1.5 pr-4 text-left text-sm ${
        selected
          ? "border-l-[3px] border-accent-500 bg-accent-500/12 pl-[37px] font-medium text-accent-500"
          : "bg-transparent pl-10 text-fg-soft hover:bg-surface hover:text-fg"
      }`}
    >
      <span className="min-w-0 flex-1 truncate">{ticket.title}</span>
      {tag && (
        <span
          title={tag.tooltip}
          className={`inline-flex shrink-0 items-center gap-1 font-mono text-[11px] font-medium tracking-[0.04em] ${
            tag.harness
              ? (harnessClass(tag.harness) ?? FLAG_TONE_CLASS[tag.tone])
              : FLAG_TONE_CLASS[tag.tone]
          }`}
        >
          {tag.harness && <HarnessIcon harness={tag.harness} size={11} />}
          {tag.label}
        </span>
      )}
    </button>
  );
}
