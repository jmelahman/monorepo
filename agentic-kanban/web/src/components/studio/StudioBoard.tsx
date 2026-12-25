import { useQueries } from "@tanstack/react-query";
import { useMemo } from "react";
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
import { projectLabel, ticketKey } from "../studioHelpers";
import { TicketCardBadge, TicketCardTitle, TicketProgressChip, ticketCardBadge } from "../Ticket";
import { BOARD_COLUMN_MIN_WIDTH, mergeColumns, type MergeableBoardState } from "./boardColumns";
import { type BoardTicketFilters, ticketMatchesFilters } from "./boardFilter";

type StudioBoardProps = {
  boards: Board[];
  director: Board | null;
  selectedProject?: string;
  waitingTickets: ReadonlySet<string>;
  selectedTicketId: number | null;
  onSelectTicket: (boardId: number, ticketId: number, opts?: { tab?: "info" | "agent" }) => void;
  // Label and reporter filters, set from the top bar's Filters popover.
  filters: BoardTicketFilters;
};

// StudioBoard merges columns by name across visible project boards in native's
// order (Backlog, Ready, Doing/In Progress, Review, other, Done) and obeys the
// top-bar project filter.
export function StudioBoard({
  boards,
  director,
  selectedProject,
  waitingTickets,
  selectedTicketId,
  onSelectTicket,
  filters,
}: StudioBoardProps) {
  const filterLabel = filters.label;
  const filterReporter = filters.reporter;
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
                      columnName={col.name}
                      sessionId={sessionIdByTicket.get(`${boardId}:${ticket.id}`) ?? null}
                      defaultHarness={defaultHarnessByBoardId.get(boardId)}
                      projectLabel={showProject ? (projectByBoardId.get(boardId) ?? null) : null}
                      waitingTickets={waitingTickets}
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
  columnName,
  sessionId,
  defaultHarness,
  projectLabel,
  waitingTickets,
  selected,
  onSelect,
}: {
  boardId: number;
  ticketId: number;
  columnName: string;
  sessionId: number | null;
  defaultHarness?: string;
  projectLabel: string | null;
  waitingTickets: ReadonlySet<string>;
  selected: boolean;
  onSelect: (boardId: number, ticketId: number, opts?: { tab?: "info" | "agent" }) => void;
}) {
  const ticket = useTicket(ticketId);
  const session = useSession(sessionId);
  if (!ticket) return null;

  const isWaiting = Boolean(ticket.slug && waitingTickets.has(ticketKey(boardId, ticket.slug)));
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
      onClick={() => onSelect(boardId, ticketId, isWaiting ? { tab: "info" } : undefined)}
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
        {badge?.tone === "session" && <TicketCardBadge badge={badge} />}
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
      {/* Project on the left, the agent's state in the bottom-right corner.
          The two auto tracks share a narrow card as the native footer does:
          the shorter text stays whole and the longer one is truncated. */}
      <div className="grid w-full grid-cols-[minmax(0,auto)_minmax(0,auto)] items-center justify-between gap-x-2.5 empty:hidden">
        {projectLabel && (
          <span
            className="truncate text-left font-mono text-[12px] font-medium tracking-[0.03em] text-fg-dim"
            data-card-project
          >
            {projectLabel}
          </span>
        )}
        {isWaiting ? (
          badge && <TicketCardBadge badge={badge} className="col-start-2 justify-self-end" />
        ) : (
          <TicketProgressChip
            progress={ticket.progress}
            session={session}
            column={columnName}
            className="col-start-2 justify-self-end"
          />
        )}
      </div>
    </button>
  );
}
