import { request } from "./http";

type Harness = { id: string; label: string; pty_command: string[]; default?: boolean };

export const settingsApi = {
  listHarnesses: () => request<Harness[]>("/api/harnesses"),
};
