import type { WorkerModels } from "./modelInsights";
import { request } from "./http";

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
  sessionSummary: () => request<SessionSummary>("/api/sessions/summary"),

  ensureSession: (ticketId: number) =>
    request<Session>(`/api/tickets/${ticketId}/session`, { method: "POST" }),
  startSession: (id: number) => request<Session>(`/api/sessions/${id}/start`, { method: "POST" }),
  stopSession: (id: number) => request<void>(`/api/sessions/${id}/stop`, { method: "POST" }),
  restartSession: (id: number) =>
    request<Session>(`/api/sessions/${id}/restart`, { method: "POST" }),

  listTaskRuns: (sessionId: number) => request<TaskRun[]>(`/api/sessions/${sessionId}/task-runs`),

  prDetail: (sessionId: number) => request<PRDetail>(`/api/sessions/${sessionId}/pr-detail`),
};
