import { request } from "./http";

// SessionDiff is the unified patch of a session worktree vs. where its branch
// diverged from the board base (committed + uncommitted tracked changes).
// `patch` is empty when there are no changes (or the session has no worktree).
export type SessionDiff = {
  base: string;
  patch: string;
};

export const sessionFilesApi = {
  getSessionDiff: (sessionId: number) => request<SessionDiff>(`/api/sessions/${sessionId}/diff`),
};
