import { request } from "./http";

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
  // Set while a running job is frozen because its resource is held.
  frozen_at?: string;
  frozen_ms?: number;
  created_at: string;
  started_at?: string;
  finished_at?: string;
};

export const jobsApi = {
  listTicketJobs: (ticketId: number) => request<Job[]>(`/api/jobs?ticket_id=${ticketId}&limit=50`),
};
