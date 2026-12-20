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
};
