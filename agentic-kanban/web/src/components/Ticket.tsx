import type { Session, TicketProgress } from "@/api/client";
import { useNowSecs } from "@/hooks/useNowSecs";
import { formatDurationSecs } from "./studio/ticketPane";
import { HarnessIcon, harnessClass } from "./HarnessBadge";

// Display text for session statuses whose enum value doesn't read well.
const STATUS_LABEL: Record<string, string> = {
  awaiting_perm: "awaiting",
  reviewing: "reviewing",
};

// Session statuses considered live on a board card, matching native's board.rs.
const ACTIVE_SESSION_STATUSES: ReadonlySet<string> = new Set([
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
  harness?: string;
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
    if (harness) {
      return { text: harness, tone: "session", harness };
    }
    const label = `● ${STATUS_LABEL[session.status] ?? session.status}`;
    return { text: label, tone: "session" };
  }
  return null;
}

export function TicketCardTitle({ title, className }: { title: string; className?: string }) {
  return <span className={className ?? "font-medium"}>{title}</span>;
}

export function TicketCardBadge({ badge }: { badge: TicketCardBadgeInfo }) {
  const colorClass =
    badge.tone === "waiting" ? "text-accent-500" : (harnessClass(badge.harness) ?? "text-fg-dim");
  return (
    <span
      title={badge.tooltip}
      data-card-badge={badge.tone}
      className={`inline-flex shrink-0 items-center gap-1 font-mono text-[12px] font-medium tracking-[0.03em] ${colorClass}`}
    >
      {badge.harness && <HarnessIcon harness={badge.harness} />}
      {badge.text}
    </span>
  );
}

type ProgressSession = Pick<
  Session,
  "id" | "status" | "activity" | "harness" | "model" | "started_at"
>;

export type TicketProgressChipInfo = {
  text: string;
  tooltip: string;
  tone: "working" | "reviewing" | "waiting" | "idle" | "neutral";
};

function progressWorkerState(worker: NonNullable<TicketProgress["worker"]>): {
  label: string;
  tone: TicketProgressChipInfo["tone"];
} {
  const activity = (worker.activity ?? "").trim();
  const status = (worker.status ?? "").trim();
  if (status === "reviewing" || activity === "reviewing") {
    return { label: "reviewing", tone: "reviewing" };
  }
  if (activity === "working" || status === "working") {
    return { label: "working", tone: "working" };
  }
  if (activity === "prompt-blocked" || status === "awaiting_perm") {
    return { label: "blocked", tone: "waiting" };
  }
  if (activity === "waiting-for-input") {
    return { label: "waiting", tone: "waiting" };
  }
  if (status === "starting") {
    return { label: "starting", tone: "working" };
  }
  if (activity === "exited") {
    return { label: "exited", tone: "neutral" };
  }
  if (status === "idle") {
    return { label: "idle", tone: "idle" };
  }
  return { label: activity || status || "worker", tone: "neutral" };
}

// ticketProgressChip formats a ticket's compact progress chip from its
// server-derived progress plus the live session (which SSE keeps current).
export function ticketProgressChip(
  progress: TicketProgress | null | undefined,
  nowSecs: number,
  session?: ProgressSession | null,
): TicketProgressChipInfo | null {
  let worker = progress?.worker ?? null;
  if (session) {
    if (!ACTIVE_SESSION_STATUSES.has(session.status)) {
      worker = null;
    } else {
      worker = {
        ...(worker ?? { session_id: session.id, status: session.status }),
        status: session.status?.trim() || worker?.status || "",
        activity: session.activity?.trim() || worker?.activity,
        harness: session.harness?.trim() || worker?.harness,
        model: session.model?.trim() || worker?.model,
        started_at: session.started_at ?? worker?.started_at,
      };
    }
  }

  const parts: string[] = [];
  const lines: string[] = [];
  if (progress?.doing_since) {
    const elapsed = formatDurationSecs(nowSecs - progress.doing_since);
    parts.push(`Doing ${elapsed}`);
    lines.push(`In Doing for ${elapsed}`);
  }
  if (progress?.review_round) {
    parts.push(`review r${progress.review_round}`);
    lines.push(`Auto-review: round ${progress.review_round}`);
  }
  let tone: TicketProgressChipInfo["tone"] = "neutral";
  if (worker) {
    const state = progressWorkerState(worker);
    tone = state.tone;
    parts.push(state.label);
    lines.push(`Worker: ${state.label}`);
    const harnessModel = [worker.harness?.trim(), worker.model?.trim()].filter(Boolean).join(" · ");
    if (harnessModel) lines.push(`Harness: ${harnessModel}`);
    if (worker.started_at) {
      lines.push(`Started: ${formatDurationSecs(nowSecs - worker.started_at)} ago`);
    }
    if (worker.last_output_at) {
      lines.push(`Last activity: ${formatDurationSecs(nowSecs - worker.last_output_at)} ago`);
    } else if (worker.idle_seconds) {
      lines.push(`Idle: ${formatDurationSecs(worker.idle_seconds)}`);
    }
    if (worker.limited_until && worker.limited_until > nowSecs) {
      parts.push("limited");
      lines.push(`Rate limited: resets in ${formatDurationSecs(worker.limited_until - nowSecs)}`);
    }
  }
  if (parts.length === 0) return null;
  return { text: parts.join(" · "), tooltip: lines.join("\n"), tone };
}

export function TicketProgressChip({
  progress,
  session,
  className,
}: {
  progress?: TicketProgress | null;
  session?: ProgressSession | null;
  className?: string;
}) {
  const nowSecs = useNowSecs();
  const chip = ticketProgressChip(progress, nowSecs, session);
  if (!chip) return null;
  const toneClass =
    chip.tone === "waiting"
      ? "text-attention"
      : chip.tone === "working" || chip.tone === "reviewing"
        ? "text-info"
        : chip.tone === "idle"
          ? "text-fg-dim"
          : "text-fg-muted";
  return (
    <span
      data-card-progress={chip.tone}
      title={chip.tooltip}
      className={`inline-flex max-w-full shrink-0 items-center truncate border border-border px-1.5 py-0.5 font-mono text-[10px] leading-none tracking-[0.03em] ${toneClass} ${className ?? ""}`}
    >
      {chip.text}
    </span>
  );
}
