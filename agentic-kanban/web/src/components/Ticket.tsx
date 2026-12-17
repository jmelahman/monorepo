import type { Session } from "@/api/client";

export const STATUS_BG: Record<string, string> = {
  stopped: "bg-fg-muted",
  starting: "bg-warning",
  stopping: "bg-warning",
  idle: "bg-success",
  working: "bg-info",
  reviewing: "bg-info",
  awaiting_perm: "bg-attention",
  error: "bg-danger",
};

// Display text for session statuses whose enum value doesn't read well.
export const STATUS_LABEL: Record<string, string> = {
  awaiting_perm: "awaiting",
  reviewing: "reviewing",
};

// Session statuses considered live on a board card, matching native's board.rs.
export const ACTIVE_SESSION_STATUSES: ReadonlySet<string> = new Set([
  "working",
  "reviewing",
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
