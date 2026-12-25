import type { Session, TicketProgress } from "@/api/client";
import { useNowSecs } from "@/hooks/useNowSecs";
import {
  AGENT_TONE_CLASS,
  type AgentStateSession,
  type AgentTone,
  agentState,
} from "./studio/agentState";
import { formatClockDateTime, formatClockTime, formatDurationSecs } from "./studio/ticketPane";
import { HarnessIcon, harnessClass } from "./HarnessBadge";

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
// active worker session's harness. The session's state is the progress chip.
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
  }
  return null;
}

export function TicketCardTitle({ title, className }: { title: string; className?: string }) {
  return <span className={className ?? "font-medium"}>{title}</span>;
}

export function TicketCardBadge({
  badge,
  className,
}: {
  badge: TicketCardBadgeInfo;
  className?: string;
}) {
  const colorClass =
    badge.tone === "waiting" ? "text-accent-500" : (harnessClass(badge.harness) ?? "text-fg-dim");
  return (
    <span
      title={badge.tooltip}
      data-card-badge={badge.tone}
      className={`inline-flex shrink-0 items-center gap-1 font-mono text-[12px] font-medium tracking-[0.03em] ${colorClass} ${className ?? ""}`}
    >
      {badge.harness && <HarnessIcon harness={badge.harness} />}
      {badge.text}
    </span>
  );
}

type ProgressSession = Pick<
  Session,
  "id" | "status" | "activity" | "agent_exit_code" | "harness" | "model" | "started_at"
>;

export type TicketProgressChipInfo = {
  text: string;
  tooltip: string;
  tone: AgentTone;
};

// stateDetail adds what a chip has room for after the state's label.
function stateDetail(
  label: string,
  nowSecs: number,
  wait: NonNullable<TicketProgress["wait"]> | undefined,
  worker: TicketProgress["worker"] | null,
): string {
  switch (label) {
    case "working": {
      const since = (wait?.kind === "worker-running" && wait.since) || worker?.started_at;
      return since ? ` ${formatDurationSecs(nowSecs - since)}` : "";
    }
    case "idle":
      return worker?.idle_seconds ? ` ${formatDurationSecs(worker.idle_seconds)}` : "";
    case "limited": {
      const until = wait?.until || worker?.limited_until;
      return until && until > nowSecs ? ` until ${formatClockTime(until)}` : "";
    }
    case "reviewing":
      return wait?.round ? ` · round ${wait.round}` : "";
    case "landing blocked":
      return `: ${wait?.reason || "unknown"}`;
    default:
      return "";
  }
}

// ticketProgressChip formats a ticket's compact progress chip from its
// server-derived progress plus the live session (which SSE keeps current).
// The chip says the shared agent state; the tooltip keeps the detailed
// Doing/review/worker context.
export function ticketProgressChip(
  progress: TicketProgress | null | undefined,
  nowSecs: number,
  session?: ProgressSession | null,
  column?: string | null,
  needsAnswer = false,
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

  const wait = progress?.wait;
  const state = agentState({
    column,
    session: session
      ? { ...session, activity: worker?.activity ?? session.activity }
      : (worker as AgentStateSession | null),
    wait,
    needsAnswer,
  });
  const label = state ? state.label + stateDetail(state.label, nowSecs, wait, worker) : "";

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
  if (worker) {
    const harnessModel = [worker.harness?.trim(), worker.model?.trim()].filter(Boolean).join(" · ");
    if (harnessModel) lines.push(`Harness: ${harnessModel}`);
    if (worker.started_at) {
      lines.push(
        `Started: ${formatClockDateTime(worker.started_at)} (${formatDurationSecs(nowSecs - worker.started_at)} ago)`,
      );
    }
    if (worker.last_output_at) {
      lines.push(`Last activity: ${formatDurationSecs(nowSecs - worker.last_output_at)} ago`);
    } else if (worker.idle_seconds) {
      lines.push(`Idle: ${formatDurationSecs(worker.idle_seconds)}`);
    }
  }
  if (worker?.limited_until && worker.limited_until > nowSecs) {
    lines.push(
      `Rate limited: resets at ${formatClockDateTime(worker.limited_until)} (${formatDurationSecs(worker.limited_until - nowSecs)})`,
    );
  }
  if (state) {
    lines.unshift(state.reason);
    parts.push(label);
  }
  if (parts.length === 0) return null;
  return {
    text: wait && state ? label : parts.join(" · "),
    tooltip: lines.join("\n"),
    tone: state?.tone ?? "neutral",
  };
}

export function TicketProgressChip({
  progress,
  session,
  column,
  needsAnswer,
  className,
}: {
  progress?: TicketProgress | null;
  session?: ProgressSession | null;
  column?: string | null;
  needsAnswer?: boolean;
  className?: string;
}) {
  const nowSecs = useNowSecs();
  const chip = ticketProgressChip(progress, nowSecs, session, column, needsAnswer);
  if (!chip) return null;
  return (
    <span
      data-card-progress={chip.tone}
      title={chip.tooltip}
      className={`inline-flex max-w-full shrink-0 items-center border border-border px-1.5 py-0.5 font-mono text-[10px] leading-none tracking-[0.03em] ${AGENT_TONE_CLASS[chip.tone]} ${className ?? ""}`}
    >
      {/* The ellipsis needs a child: it does nothing on a flex container. */}
      <span className="truncate">{chip.text}</span>
    </span>
  );
}
