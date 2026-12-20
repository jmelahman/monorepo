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

export type Column = { id: number; board_id: number; name: string; position: number };

export type BoardState = {
  board: Board;
  columns: Column[];
  tickets: Ticket[];
  sessions: Session[];
  default_harness?: string;
};

export const boardsApi = {
  listBoards: () => request<Board[]>("/api/boards"),
  createBoard: (input: { name: string; repo_path?: string; project_dir?: string }) =>
    request<Board>("/api/boards", { method: "POST", body: JSON.stringify(input) }),
  boardState: (id: number) => request<BoardState>(`/api/boards/${id}/state`),
};
