import { request } from "./http";
import type { Ticket } from "./tickets";
import type { Session } from "./sessions";

export type Board = {
  id: number;
  name: string;
  staff?: string[];
  slug: string;
  repo_path: string;
  mount_path: string;
  project_dir: string;
  worktree_root: string;
  base_branch: string;
  branch_prefix: string;
  git_author_name: string;
  git_author_email: string;
  created_at: number;
  position: number;
};

// BoardEnv lists env var key names for a board. Values are write-only
// secrets and never leave the server.
export type BoardEnv = { keys: string[] };

export type Column = { id: number; board_id: number; name: string; position: number };

export type MergeConfig = {
  allow_merge_commit: boolean;
  allow_squash: boolean;
  allow_rebase: boolean;
  /** Strategy used when a merge omits one; "" when unset. */
  default_strategy: string;
};

export type SyncConfig = {
  allow_rebase: boolean;
  allow_merge: boolean;
};

export type BoardState = {
  board: Board;
  columns: Column[];
  tickets: Ticket[];
  sessions: Session[];
  merge_config: MergeConfig;
  sync_config: SyncConfig;
  default_harness?: string;
};

export const boardsApi = {
  listBoards: () => request<Board[]>("/api/boards"),
  createBoard: (input: {
    name: string;
    repo_path?: string;
    mount_path?: string;
    project_dir?: string;
    worktree_root?: string;
    base_branch?: string;
    branch_prefix?: string;
    git_author_name?: string;
    git_author_email?: string;
  }) => request<Board>("/api/boards", { method: "POST", body: JSON.stringify(input) }),
  updateBoard: (
    id: number,
    input: {
      name?: string;
      repo_path?: string;
      mount_path?: string;
      project_dir?: string;
      worktree_root?: string;
      base_branch?: string;
      branch_prefix?: string;
      git_author_name?: string;
      git_author_email?: string;
    },
  ) => request<Board>(`/api/boards/${id}`, { method: "PATCH", body: JSON.stringify(input) }),
  deleteBoard: (id: number) => request<void>(`/api/boards/${id}`, { method: "DELETE" }),
  moveBoard: (id: number, position: number) =>
    request<void>(`/api/boards/${id}/move`, {
      method: "PATCH",
      body: JSON.stringify({ position }),
    }),
  boardState: (id: number) => request<BoardState>(`/api/boards/${id}/state`),
  // Board env vars are write-only: responses carry key names only, never values.
  listBoardEnv: (id: number) => request<BoardEnv>(`/api/boards/${id}/env`),
  patchBoardEnv: (id: number, input: { set?: Record<string, string>; unset?: string[] }) =>
    request<BoardEnv>(`/api/boards/${id}/env`, { method: "PATCH", body: JSON.stringify(input) }),
};
