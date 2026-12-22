import type { WorkerModels } from "./modelInsights";
import { request } from "./http";

type PRState = "draft" | "open" | "merged" | "closed";

export type Session = {
  id: number;
  ticket_id: number;
  worktree_path: string;
  branch_name: string;
  container_id?: string;
  container_name?: string;
  status: string;
  activity?: string;
  // How the last agent ended when it exited on its own; -1 for a signal.
  agent_exit_code?: number;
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

type PRReviewDecision = "approved" | "changes_requested" | "review_required" | "";

type PRCheckEntry = { name: string; url?: string };

type PRChecks = {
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

export const sessionsApi = {
  workerModels: (id: number) => request<WorkerModels>(`/api/sessions/${id}/worker-models`),

  ensureSession: (ticketId: number) =>
    request<Session>(`/api/tickets/${ticketId}/session`, { method: "POST" }),
  // Fails with the reason when a limit across all boards leaves no room for the
  // session's agent; the terminal socket can't tell the page why it closed.
  checkAgentStart: (id: number) => request<void>(`/api/sessions/${id}/agent-start`),
  startSession: (id: number) => request<Session>(`/api/sessions/${id}/start`, { method: "POST" }),

  listTaskRuns: (sessionId: number) => request<TaskRun[]>(`/api/sessions/${sessionId}/task-runs`),

  prDetail: (sessionId: number) => request<PRDetail>(`/api/sessions/${sessionId}/pr-detail`),
};
