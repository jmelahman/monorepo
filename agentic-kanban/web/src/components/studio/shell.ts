import type {
  HarnessUsage,
  PlanUsage,
  QueueSummary,
  QueueWorker,
  UsageResponse,
  UsageWorker,
} from "@/api/client";
import { queuedCount } from "@/api/director";

// Pure helpers for the Studio shell, ported from native/linux
// (`api.rs` QueueSummary, `ui/director.rs`) so both clients read the same.

export type MainView = "board" | "ticket";

import { agentState } from "./agentState";

export type QueueTone = "running" | "stalled" | "idle";

// queueChipLabel is the top-bar chip text for a board's queue summary.
export function queueChipLabel(
  q: QueueSummary | null | undefined,
  usage?: UsageResponse | null,
): string {
  let base: string;
  if (!q) {
    base = "○ IDLE · QUEUED 0";
  } else {
    const slots = q.slots;
    const queued = queuedCount(q);
    if (q.state === "running") {
      const reviewing = q.reviewing_workers ?? 0;
      if (q.running_workers === 0 && reviewing > 0) {
        base = `● REVIEWING ${reviewing}/${slots} · QUEUED ${queued}`;
      } else {
        const reviewPart = reviewing > 0 ? ` · ${reviewing} REVIEWING` : "";
        base =
          q.waiting_workers > 0
            ? `● RUNNING ${q.running_workers}/${slots}${reviewPart} · ${q.waiting_workers} WAITING · QUEUED ${queued}`
            : `● RUNNING ${q.running_workers}/${slots}${reviewPart} · QUEUED ${queued}`;
      }
    } else if (q.state === "stalled") {
      base = q.reason
        ? `● STALLED · ${q.reason} · QUEUED ${queued}`
        : `● STALLED ${q.running_workers}/${slots} · QUEUED ${queued}`;
    } else {
      base = `○ IDLE · QUEUED ${queued}`;
    }
  }
  const compact = usageCompactSummary(usage);
  return compact ? `${base} · ${compact}` : base;
}

export function queueTone(q: QueueSummary | null | undefined): QueueTone {
  if (q?.state === "running") return "running";
  if (q?.state === "stalled") return "stalled";
  return "idle";
}

// formatCountdown formats a positive remaining duration as e.g. "29h 3m" or
// "4d 2h". Use hours for the last two days so e.g. 29h 3m stays precise.
export function formatCountdown(remainingMs: number): string {
  const minutes = Math.floor(remainingMs / 60_000);
  const hours = Math.floor(minutes / 60);
  const duration =
    hours >= 48
      ? [`${Math.floor(hours / 24)}d`, hours % 24 ? `${hours % 24}h` : ""]
      : hours > 0
        ? [`${hours}h`, minutes % 60 ? `${minutes % 60}m` : ""]
        : [minutes > 0 ? `${minutes}m` : "<1m"];
  return duration.filter(Boolean).join(" ");
}

// formatQueueUsageStatus keeps warnings verbatim and shows active limits as a
// countdown. Older servers may only supply the timestamp in usage_status.
export function formatQueueUsageStatus(
  slot: NonNullable<QueueSummary["harness_slots"]>[string],
  now: number,
): string {
  const status = slot.usage_status ?? "";
  const legacy = /^limited until (\S+ \S+)( \([^)]+\))?$/.exec(status);
  const reset = slot.limited_until ?? legacy?.[1].replace(" ", "T");
  if (!reset) return status;
  const remaining = Date.parse(reset) - now;
  const window = legacy?.[2] && !legacy[2].startsWith(" (resets in ") ? legacy[2] : "";
  if (!Number.isFinite(remaining)) return `limited${window}`;
  if (remaining <= 0) return "";
  return `limited · resets in ${formatCountdown(remaining)}${window}`;
}

// queueChipTitle is the chip's tooltip: the counts behind the label.
export function queueChipTitle(q: QueueSummary | null | undefined, now = Date.now()): string {
  if (!q) return "Work queue status";
  const reviewing = q.reviewing_workers ?? 0;
  const lines = [
    `Queue: ${q.state || "idle"} (${q.running_workers}/${q.slots} running, ${reviewing} reviewing, ${q.waiting_workers} waiting, ${queuedCount(q)} queued)`,
  ];
  if (q.global_limit != null) {
    lines.push(`All boards: ${q.global_used ?? 0}/${q.global_limit} workers`);
  }
  for (const [id, slot] of Object.entries(q.harness_slots ?? {})) {
    const status = formatQueueUsageStatus(slot, now);
    if (slot.global_limit != null) {
      lines.push(`${id}: ${slot.global_used ?? 0}/${slot.global_limit} on all boards`);
    }
    if (status) lines.push(`${id}: ${status}`);
  }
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
  { id: "opencode", label: "OpenCode" },
  { id: "codex", label: "Codex" },
] as const;

// directorAgentLabel normalizes the raw director agent identifier.
export function directorAgentLabel(agent: string | null | undefined): string {
  const lower = (agent ?? "").trim().toLowerCase();
  if (lower === "claude" || lower === "claude-code") return "claude";
  if (lower === "agy" || lower === "antigravity" || lower === "") return "agy";
  if (lower === "opencode" || lower === "open-code") return "opencode";
  return lower;
}

// formatDriverChip formats the raw director agent identifier into the Studio driver chip label.
export function formatDriverChip(agent: string | null | undefined): string {
  const trimmed = (agent ?? "").trim();
  const lower = trimmed.toLowerCase();
  if (lower === "claude" || lower === "claude-code") return "Claude Code ▾";
  if (lower === "agy" || lower === "antigravity" || lower === "") return "Antigravity ▾";
  if (lower === "opencode" || lower === "open-code") return "OpenCode ▾";
  if (lower === "codex") return "Codex ▾";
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
  status: { running: boolean; workers?: unknown[] } | undefined,
  busy = false,
): string {
  if (!status) return "…";
  const state = status.running ? (busy ? "Stopping…" : "Running") : busy ? "Starting…" : "Stopped";
  const n = status.workers?.length ?? 0;
  if (n === 0) return state;
  return n === 1 ? `${state} · 1 worker` : `${state} · ${n} workers`;
}

// Usage helpers shared by the header dropdown. They mirror the native
// client's formatting in native/linux/src/api/usage.rs.

const HARNESS_SHORT: Record<string, string> = {
  claude: "Claude",
  agy: "agy",
  opencode: "OpenCode",
  codex: "Codex",
};

export function harnessShortLabel(id: string, fallback?: string): string {
  return HARNESS_SHORT[id] ?? fallback ?? id;
}

function formatPercent(p: number): string {
  return Number.isInteger(p) ? `${p}%` : `${p.toFixed(1)}%`;
}

function formatCost(usd: number): string {
  return `$${usd.toFixed(2)}`;
}

export function formatTokens(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}k`;
  return String(n);
}

export function formatDuration(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds));
  if (s < 60) return `${s}s`;
  if (s < 3600) return `${Math.floor(s / 60)}m`;
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  return m > 0 ? `${h}h ${m}m` : `${h}h`;
}

// Ties favor the shorter window, matching the native usage ring.
function fullestWindow(plan: PlanUsage | undefined) {
  const windows = [
    { percent: plan?.session_percent, label: "ses", stale: plan?.session_stale },
    { percent: plan?.weekly_percent, label: "wk", stale: plan?.weekly_stale },
    { percent: plan?.monthly_percent, label: "mo", stale: plan?.monthly_stale },
  ];
  let best: { percent: number; label: string; stale?: boolean } | undefined;
  for (const { percent, label, stale } of windows) {
    if (percent != null && (!best || percent > best.percent)) best = { percent, label, stale };
  }
  return best;
}

function usageHeadline(h: HarnessUsage): string | undefined {
  const window = fullestWindow(h.plan);
  if (!window) return undefined;
  const label = h.id === "claude" && window.label === "ses" ? "5h" : window.label;
  return `${window.stale ? "stale " : ""}${formatPercent(window.percent)} ${label}`;
}

function usagePlanWarning(plan: PlanUsage | undefined): boolean {
  const window = fullestWindow(plan);
  return !!window && !window.stale && window.percent > 80;
}

export function harnessUsageWarning(h: HarnessUsage): boolean {
  return usagePlanWarning(h.plan);
}

export function harnessUsageChip(h: HarnessUsage): string {
  const label = harnessShortLabel(h.id, h.label);
  const count = h.limit != null ? `${h.used}/${h.limit}` : `${h.used}`;
  const plan = h.plan;
  const headline = usageHeadline(h);
  let suffix = headline ? ` · ${headline}` : "";
  if (h.id === "opencode" && plan?.cost_usd != null) {
    suffix += ` · ${formatCost(plan.cost_usd)} ${plan.window_days ?? 7}d`;
  }
  return `${label} ${count}${suffix}`;
}

// usageCompactSummary is the short bit appended to the header button.
export function usageCompactSummary(usage: UsageResponse | null | undefined): string {
  if (!usage) return "";
  const parts: string[] = [];
  for (const h of usage.harnesses) {
    if (h.id === "claude") {
      const headline = usageHeadline(h);
      if (headline) parts.push(`Claude ${headline}`);
    }
    if (h.id === "opencode" && (h.plan?.cost_usd ?? 0) > 0) {
      parts.push(`OpenCode ${formatCost(h.plan!.cost_usd!)}`);
    }
  }
  return parts.join(" · ");
}

export function formatObservationAge(
  asOf: string | undefined,
  now = Date.now(),
): string | undefined {
  if (!asOf) return undefined;
  const observed = Date.parse(asOf);
  if (!Number.isFinite(observed)) return asOf;
  const seconds = Math.max(0, Math.floor((now - observed) / 1000));
  if (seconds < 60) return "just now";
  if (seconds < 3600) return `${Math.floor(seconds / 60)}m ago`;
  if (seconds < 86400) return `${Math.floor(seconds / 3600)}h ago`;
  return `${Math.floor(seconds / 86400)}d ago`;
}

export function usageHarnessFreshness(h: HarnessUsage, now = Date.now()): string | undefined {
  const asOf = h.plan?.last_seen_at;
  if (!asOf) return undefined;
  const age = formatObservationAge(asOf, now);
  return h.plan?.stale ? `stale · as of ${age}` : `as of ${age}`;
}

function resetSuffix(
  resetsAt: string | undefined,
  resetText: string | undefined,
  now: number,
): string {
  if (resetsAt) {
    const reset = Date.parse(resetsAt);
    if (!Number.isFinite(reset)) return ` · resets ${resetsAt}`;
    if (reset <= now) return " · reset due";
    return ` · resets in ${formatCountdown(reset - now)}`;
  }
  return resetText ? ` · resets ${resetText}` : "";
}

function observation(asOf: string | undefined, stale: boolean | undefined, now: number): string {
  if (!asOf) return stale ? " · stale" : "";
  const age = formatObservationAge(asOf, now);
  return stale ? ` · stale · as of ${age}` : ` · as of ${age}`;
}

export type UsageWindowRow = { label: string; text: string };

// usageHarnessWindows is the plain list of each plan window with its reset
// time and freshness: shown in the usage popover, not hidden in a tooltip.
export function usageHarnessWindows(h: HarnessUsage, now = Date.now()): UsageWindowRow[] {
  const p = h.plan;
  if (!p) return [];
  const rows: UsageWindowRow[] = [];
  if (p.session_percent != null) {
    rows.push({
      label: h.id === "claude" ? "5-hour session limit" : "Session limit",
      text: `${formatPercent(p.session_percent)}${resetSuffix(
        p.session_resets_at,
        p.session_reset_text,
        now,
      )}${observation(p.session_as_of, p.session_stale, now)}`,
    });
  }
  if (p.weekly_percent != null) {
    rows.push({
      label: "Weekly limit",
      text: `${formatPercent(p.weekly_percent)}${resetSuffix(
        p.weekly_resets_at,
        p.weekly_reset_text,
        now,
      )}${observation(p.weekly_as_of, p.weekly_stale, now)}`,
    });
  }
  if (p.monthly_percent != null) {
    rows.push({
      label: "Monthly limit",
      text: `${formatPercent(p.monthly_percent)}${resetSuffix(
        p.monthly_resets_at,
        p.monthly_reset_text,
        now,
      )}${observation(p.monthly_as_of, p.monthly_stale, now)}`,
    });
  }
  if (p.quota_percent != null) {
    rows.push({
      label: "Quota limit",
      text: `${formatPercent(p.quota_percent)}${resetSuffix(
        p.quota_resets_at,
        p.quota_reset_text,
        now,
      )}${observation(p.quota_as_of, p.quota_stale, now)}`,
    });
  }
  return rows;
}

export function usageHarnessTooltip(h: HarnessUsage, now = Date.now()): string {
  const label = h.label || harnessShortLabel(h.id);
  const cap = h.limit != null ? `${h.used}/${h.limit}` : `${h.used}`;
  const lines = [`${label}: ${cap} workers`];
  const p = h.plan;
  if (p) {
    for (const row of usageHarnessWindows(h, now)) {
      lines.push(`${row.label}: ${row.text}`);
    }
    if (p.cost_usd != null || p.tokens != null) {
      const days = p.window_days ?? 7;
      const parts: string[] = [];
      if (p.cost_usd != null) parts.push(formatCost(p.cost_usd));
      if (p.tokens) {
        parts.push(
          `${formatTokens(p.tokens.total)} tokens (${p.tokens.input} in, ${p.tokens.output} out)`,
        );
      }
      lines.push(`Last ${days} days: ${parts.join(" · ")}`);
    }
    if (p.last_seen_at) {
      const source = p.source ? ` (${p.source})` : "";
      const age = formatObservationAge(p.last_seen_at, now) ?? p.last_seen_at;
      lines.push(`Last seen ${age}${source}`);
    }
  }
  return lines.join("\n");
}

export type UsageWorkerGroup = {
  harness: string;
  label: string;
  workers: UsageWorker[];
};

export function usageWorkerGroups(usage: UsageResponse | null | undefined): UsageWorkerGroup[] {
  if (!usage) return [];
  return usageWorkerGroupsFromWorkers(usage.workers ?? [], usage.harnesses);
}

export function usageWorkerGroupsFromWorkers(
  workers: UsageWorker[],
  harnesses: { id: string; label: string }[],
): UsageWorkerGroup[] {
  const order = harnesses.map((h) => h.id);
  const labels = new Map(harnesses.map((h) => [h.id, h.label]));
  const groups = new Map<string, UsageWorker[]>();
  for (const w of workers) {
    const id = w.harness || "agent";
    if (!groups.has(id)) groups.set(id, []);
    groups.get(id)!.push(w);
  }
  const ids = [...groups.keys()].sort((a, b) => {
    const ai = order.indexOf(a);
    const bi = order.indexOf(b);
    return (ai < 0 ? 999 : ai) - (bi < 0 ? 999 : bi);
  });
  return ids.map((id) => ({
    harness: id,
    label: labels.get(id) ?? harnessShortLabel(id),
    workers: groups.get(id)!,
  }));
}

// fallbackUsageWorkers turns a single board's queue workers into the display
// shape when /api/usage isn't available.
export function fallbackUsageWorkers(
  q: QueueSummary | null | undefined,
  boardName?: string,
): UsageWorker[] {
  if (!q) return [];
  return (q.workers ?? []).map((w: QueueWorker) => ({
    session_id: w.session_id,
    board_id: q.board_id,
    project: boardName ?? "",
    ticket_id: w.ticket_id,
    slug: w.slug,
    title: w.title,
    harness: w.harness ?? "agent",
    activity: w.activity,
    column: w.column,
    idle_seconds: w.idle_seconds,
  }));
}

// activityLabel words a worker as its ticket is worded everywhere else.
export function activityLabel(activity: string, column = ""): string {
  const state = agentState({
    column,
    session: { status: "", activity },
    wait: null,
    needsAnswer: false,
  });
  return state?.label ?? (activity || "unknown");
}

export function workerDurationSeconds(w: UsageWorker): number {
  if (w.activity === "working" || w.activity === "reviewing") {
    return w.running_seconds ?? w.idle_seconds ?? 0;
  }
  return w.idle_seconds ?? w.running_seconds ?? 0;
}
