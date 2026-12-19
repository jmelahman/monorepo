import { request } from "./http";

export type AppSettings = {
  harness: string;
  worktrees_root: string;
  worktrees_root_resolved: string;
  worktrees_root_locked: boolean;
  sign_commits: boolean;
};

export type Harness = { id: string; label: string; pty_command: string[]; default?: boolean };

export type Version = { version: string };

export type ConfigScope = "effective" | "global" | "local";

export type ConfigEntry = {
  key: string;
  value: unknown;
  source: string;
  writable: boolean;
};

export type ConfigView = {
  scope: string;
  board?: string;
  entries: ConfigEntry[];
};

export const settingsApi = {
  getSettings: () => request<AppSettings>("/api/settings"),
  updateSettings: (input: { harness?: string; worktrees_root?: string; sign_commits?: boolean }) =>
    request<AppSettings>("/api/settings", { method: "PATCH", body: JSON.stringify(input) }),
  listHarnesses: () => request<Harness[]>("/api/harnesses"),

  fsCheck: (path: string) =>
    request<{ state: "git" | "not_git" | "unknown" }>(
      `/api/fs/check?path=${encodeURIComponent(path)}`,
    ),

  getVersion: () => request<Version>("/api/version"),

  // Reads the merged config surface (GET /api/config). scope defaults to
  // "effective" (project file + user file merged). Entries are the registered
  // dotted keys plus a few read-only runtime values.
  getConfig: (scope: ConfigScope = "effective") =>
    request<ConfigView>(`/api/config?scope=${encodeURIComponent(scope)}`),
};
