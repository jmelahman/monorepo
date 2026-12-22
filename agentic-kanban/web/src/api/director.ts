import { request } from "./http";

export type DirectorAgent = "claude" | "agy" | "opencode" | "codex";

// DirectorAct is something the director may be kept from doing on its own
// (board.json director.forbid): starting and stopping workers, submitting
// jobs, landing tickets.
export type DirectorAct = "workers" | "jobs" | "land";

// DirectorLimits is the director block of the board's .board/board.json.
type DirectorLimits = {
  max_sessions?: number;
  max_jobs_per_hour?: number;
  autocompact_tokens?: number;
  // mode "operator" runs the board on its own; "interactive" (the default)
  // waits to be asked.
  mode?: "interactive" | "operator" | string;
  // worker_harness is the harness every worker runs; empty lets the
  // director pick one per ticket.
  worker_harness?: string;
  forbid?: DirectorAct[];
};

// DirectorSettingsPatch is PATCH /api/boards/{id}/director/limits: fields
// left out keep their values.
export type DirectorSettingsPatch = Omit<DirectorLimits, "forbid" | "mode"> & {
  mode?: "interactive" | "operator";
  forbid?: DirectorAct[];
};

// DirectorBrief is GET/PUT /api/boards/{id}/director/brief.
export type DirectorBrief = { path: string; text: string; exists: boolean };

// WorkerLimits are the limits counted across all boards; limit is null when
// none is set.
export type WorkerLimit = { used: number; limit: number | null };
export type WorkerLimits = { total: WorkerLimit; harnesses: Record<string, WorkerLimit> };
// WorkerLimitsPatch sets a limit (null removes it) and keeps those left out.
export type WorkerLimitsPatch = {
  total?: number | null;
  harnesses?: Record<string, number | null>;
};

// PauseState is the server-wide pause switch.
export type PauseState = { paused: boolean };

// DirectorStatus is a board's director: the agent that runs the board.
export type DirectorStatus = {
  board_id: number;
  enabled: boolean;
  running: boolean;
  // agent is the harness it runs on: "agy" (the default), "claude", "opencode" or "codex".
  agent?: DirectorAgent;
  codex_session_id?: string;
  claude_session_id?: string;
  root?: string;
  // brief reports whether the project has written .board/director.md.
  brief: boolean;
  limits?: DirectorLimits;
  // last_active is when its conversation last changed.
  last_active?: string;
  workers?: DirectorWorker[];
  jobs?: DirectorJob[];
};

// DirectorWorker is a worker session running on the director's board.
type DirectorWorker = { session_id: number; slug: string; title: string; status: string };

// DirectorJob is a queued or running job on the director's board.
type DirectorJob = {
  id: number;
  name?: string;
  command: string;
  resource?: string;
  state: "queued" | "running" | string;
  stalled?: boolean;
  position?: number;
  started_at?: string;
};

// QueueWorker is one worker session counted in a board's queue summary.
export type QueueWorker = {
  session_id: number;
  ticket_id: number;
  slug: string;
  title: string;
  harness?: string;
  activity: string;
  column?: string;
  idle_seconds?: number;
};

// QueueSummary is GET /api/boards/{id}/queue: whether the board's work queue
// is running, stalled or idle, and why.
export type QueueSummary = {
  board_id: number;
  state: "running" | "stalled" | "idle" | string;
  reason?: string;
  running_workers: number;
  waiting_workers: number;
  reviewing_workers?: number;
  active_workers: number;
  slots: number;
  harness_slots?: Record<
    string,
    {
      used: number;
      limit?: number;
      limited_until?: string;
      usage_status?: string;
      // The same harness across all boards, when it has a limit there.
      global_used?: number;
      global_limit?: number;
    }
  >;
  // Workers on all boards and the limit on them, when one is set. slots
  // already leaves out what it forbids, so it can be 0.
  global_used?: number;
  global_limit?: number;
  // queued_count is the board's queue: the top of Backlog that isn't waiting
  // on a question, or Ready on a board that still has one. Servers that
  // predate it send only ready_count; read it through queuedCount().
  queued_count?: number;
  queue_column?: string;
  /** @deprecated Read queuedCount(q). */
  ready_count: number;
  doing_count: number;
  director_running: boolean;
  paused: boolean;
  director_waiting: boolean;
  stalled_session?: QueueWorker;
  workers: QueueWorker[];
};

// queuedCount is how many tickets wait in the board's queue.
export function queuedCount(q: Pick<QueueSummary, "queued_count" | "ready_count">): number {
  return q.queued_count ?? q.ready_count;
}

// Turn is one message of an agent's conversation.
export type Turn = { role: "user" | "assistant" | string; text: string };

// InboxItem is a question waiting on the user. A slug is only unique within a
// board, so board_id and slug together name the ticket.
export type InboxItem = {
  board_id: number;
  project_label: string;
  slug: string;
  title: string;
  column: string;
  question: string;
  options?: string[];
  recommended?: string;
  asked: string;
};

export const directorApi = {
  director: (boardId: number) => request<DirectorStatus>(`/api/boards/${boardId}/director`),
  queue: (boardId: number) => request<QueueSummary>(`/api/boards/${boardId}/queue`),
  setDirectorAgent: (boardId: number, agent: DirectorAgent) =>
    request<DirectorStatus>(`/api/boards/${boardId}/director/agent`, {
      method: "POST",
      body: JSON.stringify({ agent }),
    }),
  setDirectorLimits: (boardId: number, limits: DirectorSettingsPatch) =>
    request<DirectorStatus>(`/api/boards/${boardId}/director/limits`, {
      method: "PATCH",
      body: JSON.stringify(limits),
    }),
  directorBrief: (boardId: number) =>
    request<DirectorBrief>(`/api/boards/${boardId}/director/brief`),
  putDirectorBrief: (boardId: number, text: string) =>
    request<DirectorBrief>(`/api/boards/${boardId}/director/brief`, {
      method: "PUT",
      body: JSON.stringify({ text }),
    }),
  startDirector: (boardId: number) =>
    request<DirectorStatus>(`/api/boards/${boardId}/director/start`, { method: "POST" }),
  stopDirector: (boardId: number) =>
    request<DirectorStatus>(`/api/boards/${boardId}/director/stop`, {
      method: "POST",
    }),
  workerLimits: () => request<WorkerLimits>("/api/worker-limits"),
  setWorkerLimits: (patch: WorkerLimitsPatch) =>
    request<WorkerLimits>("/api/worker-limits", {
      method: "PATCH",
      body: JSON.stringify(patch),
    }),
  pauseState: () => request<PauseState>("/api/pause"),
  setPaused: (paused: boolean) =>
    request<PauseState>("/api/pause", {
      method: "PUT",
      body: JSON.stringify({ paused }),
    }),
  sendDirector: (boardId: number, text: string) =>
    request<void>(`/api/boards/${boardId}/director/send`, {
      method: "POST",
      body: JSON.stringify({ text }),
    }),
  directorLog: (boardId: number, n: number) =>
    request<Turn[]>(`/api/boards/${boardId}/director/log?n=${n}`),
  // Every board's open questions, oldest first.
  inbox: () => request<InboxItem[]>("/api/inbox"),
};
