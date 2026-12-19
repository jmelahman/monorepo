import { useQueries } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import type { Board, Ticket } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { useBoardSubscription } from "@/hooks/useBoardSubscription";
import {
  fetchBoardStructure,
  ticketStore,
  useEntityStoreRevision,
  useSession,
  useTicket,
} from "@/store";
import { projectLabel } from "../studioHelpers";
import { TicketCardBadge, TicketCardTitle, ticketCardBadge } from "../Ticket";
import { BOARD_COLUMN_MIN_WIDTH, mergeColumns, type MergeableBoardState } from "./boardColumns";
import {
  collectBoardFilterOptions,
  specificReporterOptions,
  ticketMatchesFilters,
} from "./boardFilter";

type StudioBoardProps = {
  boards: Board[];
  director: Board | null;
  selectedProject?: string;
  waitingSlugs: ReadonlySet<string>;
  selectedTicketId: number | null;
  onSelectTicket: (
    boardId: number,
    ticketId: number,
    opts?: { tab?: "info" | "agent"; openLab?: boolean },
  ) => void;
  onNewTicket?: () => void;
};

// StudioBoard merges columns by name across visible project boards in native's
// order (Backlog, Ready, Doing/In Progress, Review, other, Done) and obeys the
// top-bar project filter.
export function StudioBoard({
  boards,
  director,
  selectedProject,
  waitingSlugs,
  selectedTicketId,
  onSelectTicket,
  onNewTicket,
}: StudioBoardProps) {
  const [filterLabel, setFilterLabel] = useState("all");
  const [filterReporter, setFilterReporter] = useState("all");
  const staff = useMemo(() => Array.from(new Set(boards.flatMap((b) => b.staff ?? []))), [boards]);
  const ticketRevision = useEntityStoreRevision(ticketStore);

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
        isPending: structures[i]?.isPending ?? false,
      })),
    [boards, director, structures],
  );

  const activeFilter =
    !selectedProject ||
    selectedProject === "all" ||
    !projects.some((p) => String(p.board.id) === selectedProject)
      ? "all"
      : selectedProject;

  const visibleProjects = useMemo(
    () =>
      activeFilter === "all"
        ? projects
        : projects.filter((p) => String(p.board.id) === activeFilter),
    [activeFilter, projects],
  );

  const filterOptions = useMemo(() => {
    // ticketRevision makes this recompute when any ticket's labels/reporter change.
    void ticketRevision;
    const tickets: Ticket[] = [];
    for (const p of visibleProjects) {
      if (!p.structure) continue;
      for (const col of p.structure.columns) {
        for (const tid of p.structure.ticketIdsByColumn[col.id] ?? []) {
          const t = ticketStore.get(tid);
          if (t) tickets.push(t);
        }
      }
    }
    return collectBoardFilterOptions(tickets);
  }, [visibleProjects, ticketRevision]);

  const showProject = visibleProjects.length > 1;
  const anyPending = visibleProjects.some((p) => p.isPending && !p.structure);

  const { mergedColumns, projectByBoardId, sessionIdByTicket, defaultHarnessByBoardId } =
    useMemo(() => {
      // ticketRevision re-applies filters when a ticket changes in place.
      void ticketRevision;
      const states: MergeableBoardState<Ticket>[] = [];
      const labels = new Map<number, string>();
      const sessionIds = new Map<string, number>();
      const harnesses = new Map<number, string | undefined>();

      for (const p of visibleProjects) {
        labels.set(p.board.id, p.label);
        if (!p.structure) continue;
        harnesses.set(p.board.id, p.structure.defaultHarness);
        const tickets: Ticket[] = [];
        for (const col of p.structure.columns) {
          const ids = p.structure.ticketIdsByColumn[col.id] ?? [];
          for (const tid of ids) {
            const t = ticketStore.get(tid);
            if (
              t &&
              ticketMatchesFilters(t, { label: filterLabel, reporter: filterReporter }, staff)
            ) {
              tickets.push(t);
            }
          }
        }
        for (const [tid, sid] of Object.entries(p.structure.sessionIdByTicket)) {
          sessionIds.set(`${p.board.id}:${tid}`, sid);
        }
        states.push({
          boardId: p.board.id,
          columns: p.structure.columns,
          tickets,
        });
      }

      return {
        mergedColumns: mergeColumns(states),
        projectByBoardId: labels,
        sessionIdByTicket: sessionIds,
        defaultHarnessByBoardId: harnesses,
      };
    }, [visibleProjects, filterLabel, filterReporter, staff, ticketRevision]);

  return (
    <div className="flex min-h-0 min-w-0 flex-1 flex-col bg-bg">
      <div className="flex h-10 shrink-0 items-center gap-3 border-b border-border px-4">
        <span className="font-mono text-[12px] font-medium uppercase tracking-[0.08em] text-fg-muted">
          Board
        </span>
        <div className="ml-auto flex items-center gap-2">
          <select
            aria-label="Label filter"
            title="Filter cards by label"
            value={filterLabel}
            onChange={(e) => setFilterLabel(e.target.value)}
            className="h-7 border border-border-strong bg-bg px-1.5 font-mono text-[12px] text-fg hover:border-accent-500 focus:border-accent-500 focus:outline-none"
          >
            <option value="all">All labels</option>
            {filterOptions.labels.map((l) => (
              <option key={l} value={l}>
                {l}
              </option>
            ))}
          </select>
          <select
            aria-label="Reporter filter"
            title="Filter cards by reporter"
            value={filterReporter}
            onChange={(e) => setFilterReporter(e.target.value)}
            className="h-7 border border-border-strong bg-bg px-1.5 font-mono text-[12px] text-fg hover:border-accent-500 focus:border-accent-500 focus:outline-none"
          >
            <option value="all">All reporters</option>
            <option value="user">User</option>
            <option value="agent">Agents</option>
            {specificReporterOptions(filterOptions.reporters).map((r) => (
              <option key={r} value={r}>
                {r}
              </option>
            ))}
          </select>
          {onNewTicket && (
            <button
              type="button"
              onClick={onNewTicket}
              className="border border-border-strong px-2.5 py-1 font-mono text-[12px] text-fg hover:border-accent-500 hover:bg-surface-2"
            >
              New ticket
            </button>
          )}
        </div>
      </div>
      <section
        aria-label="Board"
        className="flex min-h-0 min-w-0 flex-1 overflow-x-auto overflow-y-hidden bg-bg"
      >
        {visibleProjects.map((p) => (
          <BoardSubscription key={p.board.id} boardId={p.board.id} />
        ))}

        {boards.length === 0 ? (
          <p className="m-auto font-mono text-[13px] text-fg-dim">No projects yet.</p>
        ) : mergedColumns.length === 0 ? (
          <p className="m-auto font-mono text-[13px] text-fg-dim">
            {anyPending ? "Loading board…" : "No columns yet."}
          </p>
        ) : (
          <div className="flex min-h-0 min-w-full flex-1">
            {mergedColumns.map((col) => (
              <div
                key={col.name}
                data-board-column={col.name}
                style={{ minWidth: BOARD_COLUMN_MIN_WIDTH }}
                className="flex min-h-0 flex-1 flex-col border-r border-border last:border-r-0"
              >
                <div className="flex shrink-0 items-center gap-2 border-b border-border px-4 py-3">
                  <span className="font-mono text-[13px] font-medium uppercase tracking-[0.06em] text-fg">
                    {col.name}
                  </span>
                  <span className="font-mono text-[12px] font-medium text-fg-dim">
                    {col.tickets.length}
                  </span>
                </div>
                <div className="flex flex-1 flex-col gap-2 overflow-y-auto p-3">
                  {col.tickets.map(({ boardId, ticket }) => (
                    <StudioBoardCard
                      key={`${boardId}:${ticket.id}`}
                      boardId={boardId}
                      ticketId={ticket.id}
                      sessionId={sessionIdByTicket.get(`${boardId}:${ticket.id}`) ?? null}
                      defaultHarness={defaultHarnessByBoardId.get(boardId)}
                      projectLabel={showProject ? (projectByBoardId.get(boardId) ?? null) : null}
                      waitingSlugs={waitingSlugs}
                      selected={selectedTicketId === ticket.id}
                      onSelect={onSelectTicket}
                    />
                  ))}
                </div>
              </div>
            ))}
          </div>
        )}
      </section>
    </div>
  );
}

function BoardSubscription({ boardId }: { boardId: number }) {
  useBoardSubscription(boardId);
  return null;
}

function StudioBoardCard({
  boardId,
  ticketId,
  sessionId,
  defaultHarness,
  projectLabel,
  waitingSlugs,
  selected,
  onSelect,
}: {
  boardId: number;
  ticketId: number;
  sessionId: number | null;
  defaultHarness?: string;
  projectLabel: string | null;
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
  const badge = ticketCardBadge({
    session: session ?? null,
    defaultHarness,
    waiting: isWaiting,
  });

  return (
    <button
      type="button"
      data-ticket-card="true"
      data-board-id={boardId}
      data-ticket-id={ticketId}
      aria-current={selected ? "true" : undefined}
      title={ticket.title}
      onClick={() =>
        onSelect(boardId, ticketId, isWaiting ? { tab: "info", openLab: false } : undefined)
      }
      className={`flex w-full flex-col gap-1.5 border px-3 py-2.5 text-left transition-colors duration-150 ${
        selected
          ? "border-accent-500 bg-accent-500/10 text-fg"
          : "border-border bg-surface text-fg-soft hover:border-border-strong hover:bg-surface-2 hover:text-fg"
      }`}
    >
      <div className="flex w-full items-start gap-2">
        <TicketCardTitle
          title={ticket.title}
          className="min-w-0 flex-1 line-clamp-3 break-words text-[14px] leading-snug font-normal"
        />
        {badge && <TicketCardBadge badge={badge} />}
      </div>
      {(ticket.labels?.length ?? 0) > 0 && (
        <div className="flex flex-wrap items-center gap-1.5 font-mono text-[10px] tracking-[0.04em] text-fg-dim">
          {(ticket.labels ?? []).map((l) => (
            <span
              key={l}
              data-ticket-label={l}
              className="border border-border-strong px-1.5 py-0.5 uppercase text-fg-muted"
            >
              {l}
            </span>
          ))}
        </div>
      )}
      {(projectLabel || ticket.reporter) && (
        <div className="flex w-full items-center gap-2.5">
          {projectLabel ? (
            <span
              className="min-w-0 flex-1 truncate text-left font-mono text-[12px] font-medium tracking-[0.03em] text-fg-dim"
              data-card-project
            >
              {projectLabel}
            </span>
          ) : (
            <span className="flex-1" />
          )}
          {ticket.reporter && (
            <span
              data-ticket-reporter
              className="ml-auto truncate font-mono text-[10px] tracking-[0.04em] text-fg-dim normal-case"
            >
              {`by ${ticket.reporter}`}
            </span>
          )}
        </div>
      )}
    </button>
  );
}
