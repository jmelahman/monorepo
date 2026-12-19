import type { ModelInsightsReport, WorkerModels } from "./modelInsights";
import { observeApiVersion } from "@/api/apiVersion";
import { sseStatus, trackRequestEnd, trackRequestStart } from "@/api/runtimeSignals";

export type Board = {
  id: number;
  name: string;
  staff?: string[];
  slug: string;
  repo_path: string;
  mount_path: string;
  project_dir: string;
  worktree_root: string;
  base_branch: string;
  branch_prefix: string;
  git_author_name: string;
  git_author_email: string;
  created_at: number;
  position: number;
};

// BoardEnv lists env var key names for a board. Values are write-only
// secrets and never leave the server.
export type BoardEnv = { keys: string[] };

export type Column = { id: number; board_id: number; name: string; position: number };

export type Ticket = {
  id: number;
  board_id: number;
  column_id: number;
  title: string;
  slug: string;
  body: string;
  position: number;
  created_at: number;
  archived_at?: number;
  labels?: string[];
  reporter?: string;
};

export type PRState = "draft" | "open" | "merged" | "closed";

export const PR_STATE_COLOR: Record<PRState, string> = {
  draft: "text-fg-muted",
  open: "text-success",
  merged: "text-merged",
  closed: "text-danger",
};

export type Session = {
  id: number;
  ticket_id: number;
  worktree_path: string;
  branch_name: string;
  container_id?: string;
  container_name?: string;
  status: string;
  activity?: string;
  started_at?: number;
  stopped_at?: number;
  pr_state?: PRState | "";
  pr_number?: number;
  pr_url?: string;
  pr_title?: string;
  claude_session_id?: string;
  harness?: string;
  model?: string;
  worktree_cleaned_at?: number;
};

// SessionSummary is an instance-wide count of running containers, broken down
// by status. `running` is the sum of the four active states (working, awaiting,
// idle, starting); stopped and error sessions are excluded.
export type SessionSummary = {
  running: number;
  working: number;
  awaiting_perm: number;
  idle: number;
  starting: number;
};

export type PRReviewDecision = "approved" | "changes_requested" | "review_required" | "";

export type PRCheckEntry = { name: string; url?: string };

export type PRChecks = {
  total: number;
  success: number;
  failure: number;
  pending: number;
  failing: PRCheckEntry[];
};

export type PRDetail = {
  additions: number;
  deletions: number;
  review_decision: PRReviewDecision;
  checks: PRChecks;
};

export type MergeConfig = {
  allow_merge_commit: boolean;
  allow_squash: boolean;
  allow_rebase: boolean;
  /** Strategy used when a merge omits one; "" when unset. */
  default_strategy: string;
};

export type SyncConfig = {
  allow_rebase: boolean;
  allow_merge: boolean;
};

export type BoardState = {
  board: Board;
  columns: Column[];
  tickets: Ticket[];
  sessions: Session[];
  merge_config: MergeConfig;
  sync_config: SyncConfig;
  default_harness?: string;
};

export type DiscoveredTask = {
  label: string;
  command: string;
  args: string[];
  cwd: string;
  env: Record<string, string>;
  container_port?: number;
  has_port: boolean;
};

export type DiscoverTasksResult = {
  tasks: DiscoveredTask[];
  warnings: string[];
};

export type TaskRun = {
  id: number;
  session_id: number;
  task_label: string;
  command: string;
  status: string;
  exit_code?: number;
  started_at: number;
  stopped_at?: number;
};

export type PortAllocation = {
  id: number;
  session_id: number;
  label: string;
  container_port: number;
  host_port: number;
  proxy_active: boolean;
};

export type AppSettings = {
  harness: string;
  worktrees_root: string;
  worktrees_root_resolved: string;
  worktrees_root_locked: boolean;
  sign_commits: boolean;
};

export type Harness = { id: string; label: string; pty_command: string[]; default?: boolean };

export type Version = { version: string };

export class ApiError extends Error {
  status: number;
  body: string;
  constructor(status: number, message: string, body: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.body = body;
  }
}

// Error-handling convention: mutations should not call toast.push("error", ...)
// for the default case. The QueryClient in main.tsx is configured with a global
// onError handler that toasts every mutation/query failure via this helper.
// Per-mutation onError is reserved for behaviors beyond toasting (closing a
// menu, rolling back optimistic state, resetting a ref, etc.).
export function formatApiError(err: unknown): string {
  if (err instanceof ApiError) return `${err.status}: ${err.message}`;
  if (err instanceof Error) return err.message;
  return String(err);
}

// Notification kinds a device can opt into (internal/push Events).
export const PUSH_EVENTS = ["awaiting_perm", "finished", "error"] as const;
export type PushEvent = (typeof PUSH_EVENTS)[number];

export type DirectorAgent = "claude" | "agy" | "opencode" | "codex";

// DirectorAct is something the director may be kept from doing on its own
// (board.json director.forbid): starting and stopping workers, submitting
// jobs, landing tickets.
export type DirectorAct = "workers" | "jobs" | "land";

// DirectorLimits is the director block of the board's .board/board.json.
export type DirectorLimits = {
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
export type DirectorWorker = { session_id: number; slug: string; title: string; status: string };

// DirectorJob is a queued or running job on the director's board.
export type DirectorJob = {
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
  ready_count: number;
  doing_count: number;
  director_running: boolean;
  paused: boolean;
  director_waiting: boolean;
  stalled_session?: QueueWorker;
  workers: QueueWorker[];
};

// UsageTokens breaks down OpenCode's token usage over a rolling window.
export type UsageTokens = {
  input: number;
  output: number;
  reasoning: number;
  cache_read: number;
  cache_write: number;
  total: number;
};

// PlanUsage is a harness's locally-read plan usage (Claude limits, OpenCode
// cost/tokens). Numeric fields are optional so zero is distinguishable from
// "not available".
export type PlanUsage = {
  source: string;
  last_seen_at?: string;
  weekly_percent?: number;
  weekly_resets_at?: string;
  weekly_reset_text?: string;
  weekly_as_of?: string;
  session_percent?: number;
  session_resets_at?: string;
  session_reset_text?: string;
  session_as_of?: string;
  monthly_percent?: number;
  window_days?: number;
  cost_usd?: number;
  tokens?: UsageTokens;
};

export type HarnessUsage = {
  id: string;
  label: string;
  used: number;
  limit?: number;
  plan?: PlanUsage;
};

export type UsageWorker = {
  session_id: number;
  board_id: number;
  project: string;
  ticket_id: number;
  slug: string;
  title: string;
  harness: string;
  activity: string;
  idle_seconds?: number;
  running_seconds?: number;
  last_output_at?: string;
};

// UsageResponse is GET /api/usage: per-harness workers vs caps and local plan
// usage, plus the running workers behind the counts.
export type UsageResponse = {
  generated_at: string;
  harnesses: HarnessUsage[];
  workers: UsageWorker[];
};

// Turn is one message of an agent's conversation.
export type Turn = { role: "user" | "assistant" | string; text: string };

// InboxItem is a question the director put to the user.
export type InboxItem = {
  slug: string;
  title: string;
  column: string;
  question: string;
  options?: string[];
  recommended?: string;
  asked: string;
};

export type FileAttachment = {
  path: string;
  kind?: string;
  caption?: string;
  group?: string;
  added: string;
};

export type FileNote = {
  at: string;
  author: string;
  text: string;
  on?: string;
  x?: number;
  y?: number;
};

export type FileQuestion = {
  question: string;
  options?: string[];
  recommended?: string;
  answer?: string;
  asked: string;
};

export type FileEvent = {
  at: string;
  actor: string;
  kind: string;
  from?: string;
  to?: string;
};

export type FileTicket = {
  slug: string;
  title: string;
  column: string;
  rank: number;
  lane?: string;
  labels?: string[];
  reporter?: string;
  parent?: string;
  body?: string;
  needs_user?: FileQuestion;
  notes?: FileNote[];
  attachments?: FileAttachment[];
  history?: FileEvent[];
  created: string;
  updated: string;
  archived?: boolean;
};

export type ProgressStill = {
  slug: string;
  title: string;
  index: number;
  caption: string;
  group?: string;
  added: string;
};

export type LabParam = {
  name: string;
  label?: string;
  type: "number" | "enum" | "bool";
  min?: number;
  max?: number;
  step?: number;
  options?: string[];
  default?: number | string | boolean;
};

export type Lab = {
  name: string;
  title: string;
  params?: LabParam[];
  command: string;
  resource?: string;
  shots?: string[];
};

export type Job = {
  id: number;
  name?: string;
  board_id: number;
  ticket_id?: number;
  session_id: number;
  resource?: string;
  command: string;
  dir: string;
  artifacts?: string[];
  outputs?: string[];
  state: "queued" | "running" | "succeeded" | "failed" | "timed_out" | "canceled";
  exit_code?: number;
  error?: string;
  stalled?: boolean;
  position?: number;
  created_at: string;
  started_at?: string;
  finished_at?: string;
};

export function attachmentUrl(boardId: number, slug: string, n: number): string {
  return `/api/boards/${boardId}/files/${encodeURIComponent(slug)}/attachments/${n}`;
}

export function jobOutputUrl(jobId: number, n: number): string {
  return `/api/jobs/${jobId}/outputs/${n}`;
}

// sessionPtyWsPath builds the agent PTY WebSocket path. Opening a ticket passes
// attachExisting=true so the server joins an already-running agent (or returns
// 409) instead of launching a stray agent. Only an explicit Start Session click
// omits the flag. See REGRESSIONS.md: "Opening a ticket starts its agent".
export function sessionPtyWsPath(sessionId: number, opts?: { attachExisting?: boolean }): string {
  const base = `/ws/sessions/${sessionId}/pty`;
  return opts?.attachExisting ? `${base}?attach=existing` : base;
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  // Count the request as in-flight for the developer toolbar. finally covers
  // every exit (network reject, !ok throw, 204, JSON body) so the gauge can't
  // leak. Long-lived SSE streams go through EventSource, not request(), so
  // they're excluded by construction.
  trackRequestStart();
  try {
    const res = await fetch(path, {
      headers: { "Content-Type": "application/json", ...(init?.headers ?? {}) },
      ...init,
    });
    observeApiVersion(res);
    if (!res.ok) {
      const text = await res.text();
      let message = text;
      try {
        const parsed = JSON.parse(text);
        if (parsed && typeof parsed.error === "string") message = parsed.error;
      } catch {
        // not JSON; use raw body
      }
      throw new ApiError(res.status, message || `HTTP ${res.status}`, text);
    }
    if (res.status === 204) return undefined as T;
    return (await res.json()) as T;
  } finally {
    trackRequestEnd();
  }
}

export const api = {
  workerModels: (id: number) => request<WorkerModels>(`/api/sessions/${id}/worker-models`),
  modelInsights: (boardIds: number[], hours: number, signal?: AbortSignal) =>
    request<ModelInsightsReport>(`/api/insights?hours=${hours}&board_ids=${boardIds.join(",")}`, {
      signal,
    }),
  listBoards: () => request<Board[]>("/api/boards"),
  createBoard: (input: {
    name: string;
    repo_path?: string;
    mount_path?: string;
    project_dir?: string;
    worktree_root?: string;
    base_branch?: string;
    branch_prefix?: string;
    git_author_name?: string;
    git_author_email?: string;
  }) => request<Board>("/api/boards", { method: "POST", body: JSON.stringify(input) }),
  updateBoard: (
    id: number,
    input: {
      name?: string;
      repo_path?: string;
      mount_path?: string;
      project_dir?: string;
      worktree_root?: string;
      base_branch?: string;
      branch_prefix?: string;
      git_author_name?: string;
      git_author_email?: string;
    },
  ) => request<Board>(`/api/boards/${id}`, { method: "PATCH", body: JSON.stringify(input) }),
  deleteBoard: (id: number) => request<void>(`/api/boards/${id}`, { method: "DELETE" }),
  moveBoard: (id: number, position: number) =>
    request<void>(`/api/boards/${id}/move`, {
      method: "PATCH",
      body: JSON.stringify({ position }),
    }),
  boardState: (id: number) => request<BoardState>(`/api/boards/${id}/state`),
  // Board env vars are write-only: responses carry key names only, never values.
  listBoardEnv: (id: number) => request<BoardEnv>(`/api/boards/${id}/env`),
  patchBoardEnv: (id: number, input: { set?: Record<string, string>; unset?: string[] }) =>
    request<BoardEnv>(`/api/boards/${id}/env`, { method: "PATCH", body: JSON.stringify(input) }),

  createTicket: (boardId: number, input: { column_id: number; title: string; body?: string }) =>
    request<Ticket>(`/api/boards/${boardId}/tickets`, {
      method: "POST",
      body: JSON.stringify(input),
    }),
  updateTicket: (id: number, input: { title?: string; body?: string }) =>
    request<Ticket>(`/api/tickets/${id}`, { method: "PATCH", body: JSON.stringify(input) }),
  moveTicket: (id: number, input: { column_id: number; position: number }) =>
    request<void>(`/api/tickets/${id}/move`, { method: "PATCH", body: JSON.stringify(input) }),
  archiveTicket: (id: number) => request<void>(`/api/tickets/${id}/archive`, { method: "POST" }),
  archiveColumnTickets: (columnId: number) =>
    request<void>(`/api/columns/${columnId}/archive-all`, { method: "POST" }),
  unarchiveTicket: (id: number) =>
    request<void>(`/api/tickets/${id}/unarchive`, { method: "POST" }),
  listArchivedTickets: (boardId: number) => request<Ticket[]>(`/api/boards/${boardId}/archived`),
  director: (boardId: number) => request<DirectorStatus>(`/api/boards/${boardId}/director`),
  queue: (boardId: number) => request<QueueSummary>(`/api/boards/${boardId}/queue`),
  usage: () => request<UsageResponse>("/api/usage"),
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
  inbox: (boardId: number) => request<InboxItem[]>(`/api/boards/${boardId}/inbox`),
  boardProgress: (boardId: number, caption?: string) =>
    request<ProgressStill[]>(
      `/api/boards/${boardId}/progress${caption ? `?caption=${encodeURIComponent(caption)}` : ""}`,
    ),
  listLabs: (boardId: number) => request<Lab[]>(`/api/boards/${boardId}/labs`),
  runLab: (
    boardId: number,
    name: string,
    values: Record<string, number | string | boolean>,
    sessionId?: number,
  ) =>
    request<Job>(`/api/boards/${boardId}/labs/${encodeURIComponent(name)}/run`, {
      method: "POST",
      body: JSON.stringify(sessionId ? { values, session_id: sessionId } : { values }),
    }),
  listBoardJobs: (boardId: number) => request<Job[]>(`/api/jobs?board_id=${boardId}&limit=50`),
  listTicketJobs: (ticketId: number) => request<Job[]>(`/api/jobs?ticket_id=${ticketId}&limit=50`),
  // Removes a ticket's attachment n and the server's stored copy of its file.
  deleteFileAttachment: (boardId: number, slug: string, n: number) =>
    request<FileTicket>(attachmentUrl(boardId, slug, n), { method: "DELETE" }),
  getFileTicket: (boardId: number, slug: string) =>
    request<FileTicket>(`/api/boards/${boardId}/files/${encodeURIComponent(slug)}`),
  setFileLabels: (boardId: number, slug: string, labels: string[]) =>
    request<FileTicket>(`/api/boards/${boardId}/files/${encodeURIComponent(slug)}/labels`, {
      method: "POST",
      body: JSON.stringify({ labels }),
    }),
  answerQuestion: (boardId: number, slug: string, text: string) =>
    request<unknown>(`/api/boards/${boardId}/files/${encodeURIComponent(slug)}/answer`, {
      method: "POST",
      body: JSON.stringify({ text }),
    }),
  addFileNote: (
    boardId: number,
    slug: string,
    input: { text: string; as?: string; on?: string; x?: number; y?: number },
  ) =>
    request<FileTicket>(`/api/boards/${boardId}/files/${encodeURIComponent(slug)}/note`, {
      method: "POST",
      body: JSON.stringify(input),
    }),
  deleteTicket: (id: number) => request<void>(`/api/tickets/${id}`, { method: "DELETE" }),
  deleteAllArchived: (boardId: number) =>
    request<void>(`/api/boards/${boardId}/archived`, { method: "DELETE" }),
  syncTicket: (id: number, strategy: "rebase" | "merge") =>
    request<void>(`/api/tickets/${id}/sync`, {
      method: "POST",
      body: JSON.stringify({ strategy }),
    }),
  mergeTicket: (id: number, strategy: "merge-commit" | "squash" | "rebase") =>
    request<void>(`/api/tickets/${id}/merge`, {
      method: "POST",
      body: JSON.stringify({ strategy }),
    }),
  doneTicket: (id: number) => request<void>(`/api/tickets/${id}/done`, { method: "POST" }),

  sessionSummary: () => request<SessionSummary>("/api/sessions/summary"),

  ensureSession: (ticketId: number) =>
    request<Session>(`/api/tickets/${ticketId}/session`, { method: "POST" }),
  startSession: (id: number) => request<Session>(`/api/sessions/${id}/start`, { method: "POST" }),
  stopSession: (id: number) => request<void>(`/api/sessions/${id}/stop`, { method: "POST" }),
  restartSession: (id: number) =>
    request<Session>(`/api/sessions/${id}/restart`, { method: "POST" }),
  repointSessionBranch: (id: number, branch_name: string) =>
    request<Session>(`/api/sessions/${id}/branch`, {
      method: "PATCH",
      body: JSON.stringify({ branch_name }),
    }),

  discoverTasks: (sessionId: number) =>
    request<DiscoverTasksResult>(`/api/sessions/${sessionId}/discover-tasks`),
  listTaskRuns: (sessionId: number) => request<TaskRun[]>(`/api/sessions/${sessionId}/task-runs`),
  startTaskRun: (sessionId: number, label: string) =>
    request<TaskRun>(`/api/sessions/${sessionId}/task-runs`, {
      method: "POST",
      body: JSON.stringify({ label }),
    }),
  stopTaskRun: (id: number) => request<void>(`/api/task-runs/${id}`, { method: "DELETE" }),

  prDetail: (sessionId: number) => request<PRDetail>(`/api/sessions/${sessionId}/pr-detail`),

  listPorts: (sessionId: number) => request<PortAllocation[]>(`/api/sessions/${sessionId}/ports`),
  createPort: (sessionId: number, input: { label: string; container_port: number }) =>
    request<PortAllocation[]>(`/api/sessions/${sessionId}/ports`, {
      method: "POST",
      body: JSON.stringify(input),
    }),
  deletePort: (id: number) => request<void>(`/api/ports/${id}`, { method: "DELETE" }),

  getSettings: () => request<AppSettings>("/api/settings"),
  updateSettings: (input: { harness?: string; worktrees_root?: string; sign_commits?: boolean }) =>
    request<AppSettings>("/api/settings", { method: "PATCH", body: JSON.stringify(input) }),
  listHarnesses: () => request<Harness[]>("/api/harnesses"),

  fsCheck: (path: string) =>
    request<{ state: "git" | "not_git" | "unknown" }>(
      `/api/fs/check?path=${encodeURIComponent(path)}`,
    ),

  listSessionPlans: (sessionId: number) => request<PlanMeta[]>(`/api/sessions/${sessionId}/plans`),
  getSessionPlan: async (sessionId: number, name: string): Promise<string> => {
    const res = await fetch(`/api/sessions/${sessionId}/plans/${encodeURIComponent(name)}`);
    if (!res.ok) {
      const text = await res.text();
      let message = text;
      try {
        const parsed = JSON.parse(text);
        if (parsed && typeof parsed.error === "string") message = parsed.error;
      } catch {
        // not JSON; use raw body
      }
      throw new ApiError(res.status, message || `HTTP ${res.status}`, text);
    }
    return res.text();
  },

  getSessionDiff: (sessionId: number) => request<SessionDiff>(`/api/sessions/${sessionId}/diff`),

  getSessionFile: (sessionId: number, path: string) =>
    request<SessionFile>(`/api/sessions/${sessionId}/file?path=${encodeURIComponent(path)}`),

  getSessionFileDiff: (sessionId: number, path: string, oldPath?: string) => {
    const params = new URLSearchParams({ path });
    if (oldPath && oldPath !== path) params.set("old_path", oldPath);
    return request<SessionFileDiff>(`/api/sessions/${sessionId}/file-diff?${params}`);
  },

  getVersion: () => request<Version>("/api/version"),

  // Web Push. The subscription body is PushSubscription.toJSON() plus the
  // notification kinds this device wants; see internal/api/push.go.
  getVapidKey: () => request<{ public_key: string }>("/api/push/vapid-key"),
  putPushSubscription: (sub: PushSubscriptionJSON, events: PushEvent[]) =>
    request<{ endpoint: string; events: PushEvent[] }>("/api/push/subscription", {
      method: "PUT",
      body: JSON.stringify({ ...sub, events }),
    }),
  deletePushSubscription: (endpoint: string) =>
    request<void>("/api/push/subscription", {
      method: "DELETE",
      body: JSON.stringify({ endpoint }),
    }),
  testPush: (endpoint: string) =>
    request<void>("/api/push/test", { method: "POST", body: JSON.stringify({ endpoint }) }),

  // Reads the merged config surface (GET /api/config). scope defaults to
  // "effective" (project file + user file merged). Entries are the registered
  // dotted keys plus a few read-only runtime values.
  getConfig: (scope: ConfigScope = "effective") =>
    request<ConfigView>(`/api/config?scope=${encodeURIComponent(scope)}`),
};

export type ConfigScope = "effective" | "global" | "local";

export type ConfigEntry = {
  key: string;
  value: unknown;
  source: string;
  writable: boolean;
};

export type ConfigView = {
  scope: string;
  board?: string;
  entries: ConfigEntry[];
};

export type PlanMeta = {
  name: string;
  mod_time: string;
  size: number;
};

// SessionDiff is the unified patch of a session worktree vs. where its branch
// diverged from the board base (committed + uncommitted tracked changes).
// `patch` is empty when there are no changes (or the session has no worktree).
export type SessionDiff = {
  base: string;
  patch: string;
};

// SessionFile is the current working-tree contents of a single file in a
// session worktree — the "new" side of SessionDiff — used by the diff viewer's
// per-file "View file" (whole-file) view.
export type SessionFile = {
  path: string;
  contents: string;
};

// SessionFileDiff carries both sides of one changed file — the merge-base
// version and the current working-tree version — so the diff viewer can rebuild
// the file's diff with full surrounding context and offer GitHub-style
// expand-up/down. A side that doesn't exist at its ref comes back empty: an
// empty `old_contents` is a newly-added file, an empty `new_contents` a deleted
// one.
export type SessionFileDiff = {
  path: string;
  old_contents: string;
  new_contents: string;
};

export type SubscribeOptions = {
  onEvent: (type: string, data: unknown) => void;
  onStatus?: (status: "open" | "error" | "closed") => void;
};

// postError reports a frontend exception to the backend, which may file a
// kanban ticket if error reporting is enabled in `.kanban.toml`. Always
// best-effort: failures are silently swallowed.
//
// Uses raw fetch (not request<T>) so an HTTP error here can't throw into the
// React Query global onError and re-trigger this function.
//
// Concurrency: capped at POST_ERROR_MAX_IN_FLIGHT concurrent requests so a
// burst (PerformanceObserver flushing many buffered longtasks at once) can't
// be silenced by a single in-flight call. Each request gets a hard timeout
// via AbortController — without this, a wedged backend would permanently
// stick the in-flight count at the cap and mute all future reports.
const POST_ERROR_MAX_IN_FLIGHT = 4;
const POST_ERROR_TIMEOUT_MS = 3000;
let postErrorInFlight = 0;
export async function postError(p: {
  message: string;
  stack?: string;
  source: string;
  url?: string;
  user_agent?: string;
  meta?: Record<string, string>;
}): Promise<void> {
  if (postErrorInFlight >= POST_ERROR_MAX_IN_FLIGHT) return;
  postErrorInFlight++;
  const controller = new AbortController();
  const timeoutID = setTimeout(() => controller.abort(), POST_ERROR_TIMEOUT_MS);
  try {
    await fetch("/api/errors", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        message: p.message,
        stack: p.stack ?? "",
        source: p.source,
        url: p.url ?? (typeof window !== "undefined" ? window.location.href : ""),
        user_agent: p.user_agent ?? (typeof navigator !== "undefined" ? navigator.userAgent : ""),
        meta: p.meta,
      }),
      signal: controller.signal,
    });
  } catch {
    // never toast, never recurse
  } finally {
    clearTimeout(timeoutID);
    postErrorInFlight--;
  }
}

// Event types fanned out from the backend bus. Kept in sync with the
// handlers in internal/api/handlers.go that call h.bus.Publish.
export const BOARD_EVENT_TYPES = [
  "ticket_created",
  "ticket_updated",
  "ticket_moved",
  "ticket_archived",
  "ticket_unarchived",
  "ticket_deleted",
  "session_updated",
  "board_updated",
  "ready",
] as const;

type MultiplexListener = {
  boardID: number;
  onEvent: (type: string, data: unknown) => void;
  onStatus?: (status: "open" | "error" | "closed") => void;
};

// boardEventManager keeps a single EventSource open for the union of board
// ids any consumer is currently listening on, and demultiplexes incoming
// events by board_id. The dedicated /api/boards/{id}/events endpoint still
// works for one-off callers, but the multiplexed /api/events?boards=… stream
// avoids saturating the browser's HTTP/1.1 per-origin connection pool (6
// connections on Chrome/Firefox) when Overview subscribes to many boards at
// once. Without this, a freshly-started session's WebSocket handshake gets
// queued behind the SSE streams and never opens — the terminal hangs on a
// blank cursor until the user refreshes.
// See REGRESSIONS.md: "Per-origin SSE streams starve the WebSocket pool".
class BoardEventManager {
  private listeners = new Set<MultiplexListener>();
  private es: EventSource | null = null;
  private currentKey = "";
  private syncQueued = false;

  subscribe(l: MultiplexListener): () => void {
    this.listeners.add(l);
    this.scheduleSync();
    return () => {
      this.listeners.delete(l);
      this.scheduleSync();
    };
  }

  // Coalesces rapid add/remove sequences (e.g. BoardTree mounting subscribers
  // for N boards in one render) into one EventSource open instead of N.
  private scheduleSync(): void {
    if (this.syncQueued) return;
    this.syncQueued = true;
    queueMicrotask(() => {
      this.syncQueued = false;
      this.sync();
    });
  }

  private sync(): void {
    const ids = Array.from(new Set(Array.from(this.listeners, (l) => l.boardID))).sort(
      (a, b) => a - b,
    );
    const key = ids.join(",");
    if (key === this.currentKey) return;
    if (this.es) {
      this.es.close();
      this.es = null;
      sseStatus.set("closed");
    }
    this.currentKey = key;
    if (ids.length === 0) return;

    const es = new EventSource(`/api/events?boards=${key}`);
    const handler = (e: MessageEvent) => {
      let parsed: unknown;
      try {
        parsed = JSON.parse(e.data);
      } catch {
        return;
      }
      if (!parsed || typeof parsed !== "object") return;
      const obj = parsed as { board_id?: unknown; data?: unknown };
      const boardID = typeof obj.board_id === "number" ? obj.board_id : null;
      if (boardID == null) return;
      const data = obj.data;
      for (const l of this.listeners) {
        if (l.boardID === boardID) l.onEvent(e.type, data);
      }
    };
    for (const t of BOARD_EVENT_TYPES) {
      es.addEventListener(t, handler as EventListener);
    }
    es.onopen = () => {
      sseStatus.set("open");
      for (const l of this.listeners) l.onStatus?.("open");
    };
    es.onerror = () => {
      sseStatus.set("error");
      for (const l of this.listeners) l.onStatus?.("error");
    };
    this.es = es;
  }
}

const boardEventManager = new BoardEventManager();

export function subscribeBoard(boardId: number, opts: SubscribeOptions): () => void {
  const cleanup = boardEventManager.subscribe({
    boardID: boardId,
    onEvent: opts.onEvent,
    onStatus: opts.onStatus,
  });
  return () => {
    cleanup();
    opts.onStatus?.("closed");
  };
}
