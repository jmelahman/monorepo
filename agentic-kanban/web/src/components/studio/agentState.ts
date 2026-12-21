import type { Session, TicketProgress } from "@/api/client";

// The one place a ticket's agent state is worded and coloured: board cards,
// the sidebar, the ticket header, the Info tab and the session panel all use
// it. native/linux/src/ticket_view.rs::agent_state is the same mapping and
// must use the same labels.

export type AgentTone = "waiting" | "attention" | "review" | "working" | "error" | "neutral";

export type AgentState = {
  label: string;
  tone: AgentTone;
  // A sentence saying why, for tooltips and the session panel.
  reason: string;
};

export type AgentStateSession = Partial<Pick<Session, "status" | "activity" | "agent_exit_code">>;

export const AGENT_TONE_CLASS: Record<AgentTone, string> = {
  waiting: "text-accent-500",
  review: "text-accent-500",
  working: "text-success",
  attention: "text-warning",
  error: "text-danger",
  neutral: "text-fg-dim",
};

function state(label: string, tone: AgentTone, reason: string): AgentState {
  return { label, tone, reason };
}

export function agentState({
  column,
  session,
  wait,
  needsAnswer = false,
}: {
  column?: string | null;
  session?: AgentStateSession | null;
  wait?: TicketProgress["wait"] | null;
  needsAnswer?: boolean;
}): AgentState | null {
  if (needsAnswer) return state("waiting on you", "waiting", "Needs your answer.");

  const col = (column ?? "").trim().toLowerCase();
  const status = (session?.status ?? "").trim();
  const activity = (session?.activity ?? "").trim();
  const code = session?.agent_exit_code;

  const reviewing = () => state("reviewing", "working", "Auto-review is running.");
  const working = () => state("working", "working", "Its agent is working.");
  const permission = () =>
    state("waiting for permission", "attention", "Its agent is waiting for permission.");

  if (status === "reviewing" || activity === "reviewing") return reviewing();
  switch (wait?.kind) {
    case "auto-review":
      return reviewing();
    case "worker-fixing":
      return state("fixing review findings", "working", "Its agent is fixing review findings.");
    case "limited":
      return state("limited", "attention", "Its agent hit a usage limit.");
    case "landing-blocked":
      return state(
        "landing blocked",
        "attention",
        `Landing is blocked: ${wait.reason || "unknown"}`,
      );
  }
  if (code != null && code !== 0) {
    const how = code < 0 ? "was killed by a signal" : `exited with code ${code}`;
    return state("crashed", "error", `Its agent ${how}.`);
  }
  if (status === "error") return state("error", "error", "Its session failed.");
  if (activity === "working") return working();
  if (activity === "prompt-blocked") return permission();
  if (!activity) {
    if (status === "working") return working();
    if (status === "starting") return state("starting", "working", "Its agent is starting.");
    if (status === "awaiting_perm") return permission();
  }

  // Nothing is running: what that means depends on where the ticket is.
  const exited = activity === "exited" && status !== "stopped";
  if (col === "review" || col === "in review") {
    return state(
      "ready for review",
      "review",
      exited
        ? "Its agent exited normally; the ticket is ready for review."
        : "The ticket is ready for review.",
    );
  }
  if (col === "done") {
    return session ? state("done", "neutral", "The ticket is done.") : null;
  }
  if (exited) return state("exited", "error", "Its agent exited.");
  if (col === "blocked") return state("blocked", "error", "The ticket is blocked.");

  const waiting = () => state("waiting for input", "attention", "Its agent is waiting for input.");
  const idle = () => state("idle", "neutral", "Its agent is idle.");
  if (activity === "waiting-for-input") return waiting();
  if (status === "idle") return idle();
  switch (wait?.kind) {
    case "worker-running":
      return working();
    case "worker-idle":
      return idle();
    case "waiting-input":
      return waiting();
    case "waiting-permission":
      return permission();
    case "waiting-director":
      return state("ready for review", "review", "The ticket is waiting for the director.");
    case "stale":
      return state("no agent", "neutral", "No agent is running for this ticket.");
  }
  return null;
}
