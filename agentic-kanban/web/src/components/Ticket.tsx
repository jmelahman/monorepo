import { useSortable } from "@dnd-kit/sortable";
import { CSS } from "@dnd-kit/utilities";
import { useMutation } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState } from "react";
import { api, type Session, type Ticket as TicketType } from "@/api/client";
import { activeTicketStore, ticketStore, useIsActiveTicket, useSession, useTicket } from "@/store";

export const STATUS_COLOR: Record<string, string> = {
  stopped: "text-fg-muted",
  starting: "text-warning",
  stopping: "text-warning",
  idle: "text-success",
  working: "text-info",
  awaiting_perm: "text-attention",
  error: "text-danger",
};

export const STATUS_BG: Record<string, string> = {
  stopped: "bg-fg-muted",
  starting: "bg-warning",
  stopping: "bg-warning",
  idle: "bg-success",
  working: "bg-info",
  awaiting_perm: "bg-attention",
  error: "bg-danger",
};

// Display text for session statuses whose enum value doesn't read well.
export const STATUS_LABEL: Record<string, string> = {
  awaiting_perm: "awaiting",
};

// Used when a ticket has no session at all yet.
export const STATUS_BG_NONE = "bg-border";

// Session statuses considered live on a board card, matching native's board.rs.
export const ACTIVE_SESSION_STATUSES: ReadonlySet<string> = new Set([
  "working",
  "idle",
  "awaiting_perm",
  "starting",
]);

export type TicketCardBadgeInfo = {
  text: string;
  tone: "waiting" | "session";
  tooltip?: string;
};

// Returns the harness a session runs: its own pick, else the board's default.
export function sessionHarnessLabel(
  session: Pick<Session, "harness"> | null | undefined,
  defaultHarness?: string,
): string | null {
  const own = session?.harness?.trim();
  if (own) return own;
  const fallback = defaultHarness?.trim();
  return fallback || null;
}

// Badge shown on a Studio Board card: "waiting on you" takes priority over an
// active worker session tag ("● <harness>" or "● <status>").
export function ticketCardBadge({
  session,
  defaultHarness,
  waiting,
}: {
  session: Pick<Session, "status" | "harness"> | null | undefined;
  defaultHarness?: string;
  waiting: boolean;
}): TicketCardBadgeInfo | null {
  if (waiting) {
    return {
      text: "waiting on you",
      tone: "waiting",
      tooltip: "Needs your answer",
    };
  }
  if (session && ACTIVE_SESSION_STATUSES.has(session.status)) {
    const harness = sessionHarnessLabel(session, defaultHarness);
    const label = harness ? `● ${harness}` : `● ${STATUS_LABEL[session.status] ?? session.status}`;
    return { text: label, tone: "session" };
  }
  return null;
}

export function TicketCardTitle({ title, className }: { title: string; className?: string }) {
  return <span className={className ?? "font-medium"}>{title}</span>;
}

export function TicketCardBadge({ badge }: { badge: TicketCardBadgeInfo }) {
  return (
    <span
      title={badge.tooltip}
      data-card-badge={badge.tone}
      className={`shrink-0 font-mono text-[12px] font-medium tracking-[0.03em] ${
        badge.tone === "waiting" ? "text-accent-500" : "text-fg-dim"
      }`}
    >
      {badge.text}
    </span>
  );
}

export function TicketCard({
  ticket,
  session,
  active,
  onClick,
  onDoubleClick,
  className,
  innerRef,
  style,
  dragProps,
  interactive = true,
  titleSlot,
}: {
  ticket: TicketType;
  session: Session | null;
  active: boolean;
  onClick?: () => void;
  onDoubleClick?: React.MouseEventHandler<HTMLDivElement>;
  className?: string;
  innerRef?: (el: HTMLElement | null) => void;
  style?: React.CSSProperties;
  dragProps?: React.HTMLAttributes<HTMLDivElement>;
  interactive?: boolean;
  titleSlot?: React.ReactNode;
}) {
  const status = session?.status ?? "stopped";
  const interactiveCls = interactive ? "cursor-pointer hover:bg-surface-3" : "";
  const isInteractive = interactive && !!onClick;
  return (
    // role/tabIndex/onKeyDown applied conditionally below.
    <div
      ref={innerRef}
      {...dragProps}
      style={style}
      role={isInteractive ? "button" : undefined}
      tabIndex={isInteractive ? 0 : undefined}
      onClick={onClick}
      onDoubleClick={onDoubleClick}
      onKeyDown={
        isInteractive
          ? (e) => {
              if (e.key === "Enter" || e.key === " ") {
                e.preventDefault();
                onClick?.();
              }
            }
          : undefined
      }
      data-ticket-card="true"
      className={`rounded bg-surface-2 p-2 text-sm transition-colors duration-150 ${interactiveCls} ${active ? "ring-2 ring-accent-500" : ""} ${className ?? ""}`}
    >
      <div className="flex items-center justify-between gap-2">
        {titleSlot ?? <TicketCardTitle title={ticket.title} />}
        <span className={`shrink-0 text-xs ${STATUS_COLOR[status] ?? "text-fg-muted"}`}>
          {STATUS_LABEL[status] ?? status}
        </span>
      </div>
      {ticket.body && <p className="mt-1 text-xs text-fg-muted line-clamp-2">{ticket.body}</p>}
    </div>
  );
}

export function Ticket({ id, sessionId }: { id: number; sessionId: number | null }) {
  const ticket = useTicket(id);
  const session = useSession(sessionId);
  const active = useIsActiveTicket(id);
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(ticket?.title ?? "");
  const inputRef = useRef<HTMLInputElement>(null);

  const { attributes, listeners, setNodeRef, isDragging, transform, transition } = useSortable({
    id,
    disabled: editing,
  });
  const style: React.CSSProperties = {
    transform: CSS.Translate.toString(transform),
    transition,
    opacity: isDragging ? 0.5 : 1,
  };

  const renameMut = useMutation({
    mutationFn: (title: string) => api.updateTicket(id, { title }),
    onSuccess: (updated) => {
      setEditing(false);
      ticketStore.set(updated.id, updated);
    },
  });

  useEffect(() => {
    if (editing && ticket) {
      setDraft(ticket.title);
      requestAnimationFrame(() => {
        inputRef.current?.focus();
        inputRef.current?.select();
      });
    }
  }, [editing, ticket]);

  const onSelect = useCallback(() => activeTicketStore.set(id), [id]);

  if (!ticket) return null;

  const submit = () => {
    const next = draft.trim();
    if (!next) return;
    if (next === ticket.title) {
      setEditing(false);
      return;
    }
    renameMut.mutate(next);
  };

  return (
    <TicketCard
      ticket={ticket}
      session={session ?? null}
      active={active}
      onClick={editing ? undefined : onSelect}
      onDoubleClick={(e) => {
        e.stopPropagation();
        setEditing(true);
      }}
      innerRef={setNodeRef}
      style={style}
      dragProps={editing ? undefined : { ...attributes, ...listeners }}
      interactive={!editing}
      titleSlot={
        editing ? (
          <input
            ref={inputRef}
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            onClick={(e) => e.stopPropagation()}
            onKeyDown={(e) => {
              if (e.key === "Enter") {
                e.preventDefault();
                submit();
              } else if (e.key === "Escape") {
                e.preventDefault();
                setEditing(false);
              }
            }}
            onBlur={submit}
            disabled={renameMut.isPending}
            className="min-w-0 flex-1 rounded bg-surface px-1 py-0.5 text-sm font-medium outline-none ring-1 ring-border focus:ring-accent-500"
          />
        ) : undefined
      }
    />
  );
}

export function TicketDragPreview({
  ticket,
  session,
  active,
}: {
  ticket: TicketType;
  session: Session | null;
  active: boolean;
}) {
  return (
    <TicketCard
      ticket={ticket}
      session={session}
      active={active}
      className="shadow-2xl ring-1 ring-border"
    />
  );
}
