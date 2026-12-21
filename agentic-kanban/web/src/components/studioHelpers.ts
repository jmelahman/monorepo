import { ApiError, type Board, type LabParam } from "@/api/client";

// ignoreNotFound swallows 404 responses on optional file-backed endpoints
// (.board/labs, .board/tickets, director log) so boards without .board/ files
// don't trigger global error toasts.
export async function ignoreNotFound<T>(fn: () => Promise<T>, fallback: T): Promise<T> {
  try {
    return await fn();
  } catch (err) {
    if (err instanceof ApiError && err.status === 404) return fallback;
    throw err;
  }
}

// ticketKey names a ticket across boards: two boards can hold the same slug.
export function ticketKey(boardId: number, slug: string): string {
  return `${boardId}:${slug}`;
}

// directors returns the boards that run a director: each repo's root board
// (which also runs the boards in that repo's project directories), or each
// board of a repo that has no root board.
export function directors(boards: Board[]): Board[] {
  const withRepo = boards.filter((b) => b.repo_path);
  return withRepo.filter(
    (b) => !b.project_dir || !withRepo.some((o) => o.repo_path === b.repo_path && !o.project_dir),
  );
}

// directorBoard picks whose director the studio talks to: a repo-root board
// (the monorepo's), else the first. Mirrors native
// `native/linux/src/protocol.rs::pick_director_board`.
export function directorBoard(all: Board[]): Board | null {
  return all.find((b) => !b.project_dir) ?? all[0] ?? null;
}

// projectBoardsFor returns the boards shown in the studio overview for the
// active director: its child project boards when the director is a monorepo
// root with project sub-boards, or all boards in its repo / all boards.
export function projectBoardsFor(
  boards: Board[],
  director: Board | null,
  selectedProject?: string,
): Board[] {
  if (director && director.project_dir === "" && director.repo_path) {
    const inRepo = boards.filter((b) => b.repo_path === director.repo_path);
    const children = inRepo.filter((b) => b.project_dir !== "");
    const projects = children.length > 0 ? children : inRepo;
    if (projects.length > 0) {
      // The palette can pick a board outside the director's project group.
      const selected = boards.find((b) => String(b.id) === selectedProject);
      return selected && !projects.includes(selected) ? [...projects, selected] : projects;
    }
  }
  return boards;
}

// Match native's creation target independently of which ticket is open.
export function newTicketBoardFor(
  projects: Board[],
  director: Board | null,
  selectedProject?: string,
): Board | null {
  return projects.find((b) => String(b.id) === selectedProject) ?? director ?? projects[0] ?? null;
}

export function projectLabel(board: Board, director: Board | null): string {
  if (director && director.project_dir === "" && board.project_dir) {
    return board.project_dir;
  }
  return board.name;
}

export function labParamLabel(param: LabParam): string {
  const explicit = param.label?.trim();
  if (explicit) return explicit;
  const words = param.name.replace(/[_-]+/g, " ").trim();
  if (!words) return param.name;
  return words.charAt(0).toUpperCase() + words.slice(1);
}

export function readJSON<T>(key: string, fallback: T): T {
  try {
    const raw = localStorage.getItem(key);
    return raw == null ? fallback : (JSON.parse(raw) as T);
  } catch {
    return fallback;
  }
}

export function writeJSON(key: string, value: unknown) {
  try {
    localStorage.setItem(key, JSON.stringify(value));
  } catch {
    // ignore
  }
}
