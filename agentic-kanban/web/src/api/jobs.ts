import { request } from "./http";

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
  oom_killed?: boolean;
  stalled?: boolean;
  position?: number;
  wait_reason?: string;
  memory_wait_since?: string;
  created_at: string;
  started_at?: string;
  finished_at?: string;
};

export const jobsApi = {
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
};
