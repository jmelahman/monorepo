import { attachmentUrl, request } from "./http";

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

export const ticketsApi = {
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
};
