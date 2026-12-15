import type { Board } from "@/api/client";

// directors returns the boards that run a director: each repo's root board
// (which also runs the boards in that repo's project directories), or each
// board of a repo that has no root board.
export function directors(boards: Board[]): Board[] {
  const withRepo = boards.filter((b) => b.repo_path);
  return withRepo.filter(
    (b) => !b.project_dir || !withRepo.some((o) => o.repo_path === b.repo_path && !o.project_dir),
  );
}

// directorBoard picks whose director the studio talks to: the one the user
// chose, else a repo-root board (the monorepo's), else the first.
export function directorBoard(all: Board[], chosen: number | null): Board | null {
  return all.find((b) => b.id === chosen) ?? all.find((b) => !b.project_dir) ?? all[0] ?? null;
}

// projectBoardsFor returns the boards shown in the studio overview for the
// active director: all boards in its repo when the director is a monorepo root,
// or all boards otherwise.
export function projectBoardsFor(boards: Board[], director: Board | null): Board[] {
  if (director && director.project_dir === "" && director.repo_path) {
    const inRepo = boards.filter((b) => b.repo_path === director.repo_path);
    if (inRepo.length > 0) return inRepo;
  }
  return boards;
}

export function projectLabel(board: Board, director: Board | null): string {
  if (director && director.project_dir === "" && board.project_dir) {
    return board.project_dir;
  }
  return board.name;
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
