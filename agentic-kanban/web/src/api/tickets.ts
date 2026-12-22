import { attachmentUrl, request } from "./http";

export type TicketWorkerProgress = {
  session_id: number;
  status: string;
  activity?: string;
  harness?: string;
  model?: string;
  started_at?: number;
  last_output_at?: number;
  idle_seconds?: number;
  limited_until?: number;
};

export type TicketWait = {
  kind:
    | "worker-running"
    | "worker-idle"
    | "limited"
    | "auto-review"
    | "worker-fixing"
    | "waiting-input"
    | "waiting-permission"
    | "landing-blocked"
    | "waiting-director"
    | "stale";
  since?: number;
  until?: number;
  round?: number;
  reason?: string;
};

export type TicketProgress = {
  doing_since?: number;
  review_round?: number;
  worker?: TicketWorkerProgress;
  wait?: TicketWait;
};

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
  progress?: TicketProgress;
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

type FileQuestion = {
  question: string;
  options?: string[];
  recommended?: string;
  answer?: string;
  asked: string;
};

type FileEvent = {
  at: string;
  actor: string;
  kind: string;
  from?: string;
  to?: string;
};

export type FileTicket = {
  // The ticket's database id, once the server has synced it.
  id?: number;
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

export type UsageTotals = {
  input_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
  output_tokens: number;
  reasoning_tokens: number;
  cost_usd: number | null;
  unpriced_tokens: number;
};

export type UsageSplit = UsageTotals & { models: (UsageTotals & { model: string })[] };

export type TicketUsage = {
  known: "full" | "partial" | "unknown";
  note: string;
  attempts: number;
  running: boolean;
  backfilled: boolean;
  total: UsageTotals;
  work: UsageSplit;
  reviews: UsageSplit;
  prices_checked: string;
};

export type ProgressStill = {
  slug: string;
  title: string;
  index: number;
  caption: string;
  group?: string;
  added: string;
  width?: number;
  height?: number;
  hash?: string;
  media?: "video" | "animated" | string;
  no_thumb?: boolean;
};

export const ticketsApi = {
  createTicket: (boardId: number, input: { column_id: number; title: string; body?: string }) =>
    request<Ticket>(`/api/boards/${boardId}/tickets`, {
      method: "POST",
      body: JSON.stringify(input),
    }),
  ticketUsage: (id: number) => request<TicketUsage>(`/api/tickets/${id}/usage`),
  archiveTicket: (id: number) => request<void>(`/api/tickets/${id}/archive`, { method: "POST" }),
  boardProgress: (boardId: number, caption?: string) =>
    request<ProgressStill[]>(
      `/api/boards/${boardId}/progress${caption ? `?caption=${encodeURIComponent(caption)}` : ""}`,
    ),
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
    request<{ director_notified?: boolean }>(
      `/api/boards/${boardId}/files/${encodeURIComponent(slug)}/answer`,
      {
        method: "POST",
        body: JSON.stringify({ text }),
      },
    ),
  // Closes a question that needs no answer. It is not recorded as one.
  dismissQuestion: (boardId: number, slug: string) =>
    request<{ director_notified?: boolean }>(
      `/api/boards/${boardId}/files/${encodeURIComponent(slug)}/dismiss`,
      { method: "POST", body: JSON.stringify({}) },
    ),
};
