import type { QueueSummary } from "@/api/client";

// Pure helpers for the Studio shell, ported from native/linux
// (`api.rs` QueueSummary, `ui/director.rs`) so both clients read the same.

export type MainView = "board" | "ticket";

export type QueueTone = "running" | "stalled" | "idle";

// queueChipLabel is the top-bar chip text for a board's queue summary.
export function queueChipLabel(q: QueueSummary | null | undefined): string {
  if (!q) return "○ IDLE · READY 0";
  const slots = Math.max(q.slots, 1);
  if (q.state === "running") {
    return q.waiting_workers > 0
      ? `● RUNNING ${q.running_workers}/${slots} · ${q.waiting_workers} WAITING · READY ${q.ready_count}`
      : `● RUNNING ${q.running_workers}/${slots} · READY ${q.ready_count}`;
  }
  if (q.state === "stalled") {
    return q.reason
      ? `● STALLED · ${q.reason} · READY ${q.ready_count}`
      : `● STALLED ${q.running_workers}/${slots} · READY ${q.ready_count}`;
  }
  return `○ IDLE · READY ${q.ready_count}`;
}

export function queueTone(q: QueueSummary | null | undefined): QueueTone {
  if (q?.state === "running") return "running";
  if (q?.state === "stalled") return "stalled";
  return "idle";
}

// queueChipTitle is the chip's tooltip: the counts behind the label.
export function queueChipTitle(q: QueueSummary | null | undefined): string {
  if (!q) return "Work queue status";
  const lines = [
    `Queue: ${q.state || "idle"} (${q.running_workers}/${Math.max(q.slots, 1)} running, ${q.waiting_workers} waiting, ${q.ready_count} ready)`,
  ];
  if (q.reason) lines.push(`Reason: ${q.reason}`);
  if (q.stalled_session) {
    lines.push(`Stalled: ${q.stalled_session.title || q.stalled_session.slug}`);
  }
  return lines.join("\n");
}

// queueTarget is the ticket the chip opens: the stalled worker's, else the
// first worker's, else none.
export function queueTarget(
  q: QueueSummary | null | undefined,
): { boardId: number; ticketId: number } | null {
  if (!q) return null;
  const w =
    (q.stalled_session && q.stalled_session.ticket_id > 0 ? q.stalled_session : undefined) ??
    q.workers?.find((x) => x.ticket_id > 0);
  return w ? { boardId: q.board_id, ticketId: w.ticket_id } : null;
}

export const DIRECTOR_DEFAULT_HEIGHT = 320;
export const DIRECTOR_MIN_HEIGHT = 120;
export const NEEDS_YOU_WIDTH = 380;

export const TICKET_SIDEBAR_DEFAULT_WIDTH = 560;
export const TICKET_SIDEBAR_MIN_WIDTH = 360;
export const TICKET_SIDEBAR_BOARD_MIN_WIDTH = 280;

// clampTicketSidebarWidth keeps the ticket sidebar readable and the board
// usable beside it, matching native/linux (`clamp_ticket_sidebar_width`).
export function clampTicketSidebarWidth(width: number, available: number): number {
  const max = Math.max(available - TICKET_SIDEBAR_BOARD_MIN_WIDTH, TICKET_SIDEBAR_MIN_WIDTH);
  return Math.min(Math.max(Math.round(width), TICKET_SIDEBAR_MIN_WIDTH), max);
}

export const DIRECTOR_DRIVERS = [
  { id: "claude", label: "Claude Code" },
  { id: "agy", label: "Antigravity" },
] as const;

// directorAgentLabel normalizes the raw director agent identifier ("claude" or "agy").
export function directorAgentLabel(agent: string | null | undefined): string {
  const lower = (agent ?? "").trim().toLowerCase();
  if (lower === "claude" || lower === "claude-code") return "claude";
  if (lower === "agy" || lower === "antigravity" || lower === "") return "agy";
  return lower;
}

// formatDriverChip formats the raw director agent identifier into the Studio driver chip label.
export function formatDriverChip(agent: string | null | undefined): string {
  const trimmed = (agent ?? "").trim();
  const lower = trimmed.toLowerCase();
  if (lower === "claude" || lower === "claude-code") return "Claude Code ▾";
  if (lower === "agy" || lower === "antigravity" || lower === "") return "Antigravity ▾";
  return `${trimmed} ▾`;
}

// clampDirectorHeight keeps the dock usable and leaves the main section above
// at least DIRECTOR_MIN_HEIGHT too.
export function clampDirectorHeight(height: number, available: number): number {
  const max = Math.max(available - DIRECTOR_MIN_HEIGHT, DIRECTOR_MIN_HEIGHT);
  return Math.min(Math.max(Math.round(height), DIRECTOR_MIN_HEIGHT), max);
}

// directorStateText is the dock header's state: "Running · 2 workers".
export function directorStateText(
  status: { running: boolean; paused: boolean; workers?: unknown[] } | undefined,
  busy = false,
): string {
  if (!status) return "…";
  const state = status.running
    ? busy
      ? "Pausing…"
      : "Running"
    : busy
      ? "Starting…"
      : status.paused
        ? "Paused"
        : "Stopped";
  const n = status.workers?.length ?? 0;
  if (n === 0) return state;
  return n === 1 ? `${state} · 1 worker` : `${state} · ${n} workers`;
}
