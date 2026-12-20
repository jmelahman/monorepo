import { request } from "./http";

export type Harness = { id: string; label: string; pty_command: string[]; default?: boolean };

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
  listHarnesses: () => request<Harness[]>("/api/harnesses"),

  // Reads the merged config surface (GET /api/config). scope defaults to
  // "effective" (project file + user file merged). Entries are the registered
  // dotted keys plus a few read-only runtime values.
  getConfig: (scope: ConfigScope = "effective") =>
    request<ConfigView>(`/api/config?scope=${encodeURIComponent(scope)}`),
};
