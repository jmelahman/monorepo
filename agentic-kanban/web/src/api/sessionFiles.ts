import { ApiError } from "./errors";
import { request } from "./http";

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

export const sessionFilesApi = {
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
};
