import { observeApiVersion } from "@/api/apiVersion";
import { trackRequestEnd, trackRequestStart } from "@/api/runtimeSignals";
import { ApiError } from "./errors";

export async function request<T>(path: string, init?: RequestInit): Promise<T> {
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
