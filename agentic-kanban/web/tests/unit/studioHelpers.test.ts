import { describe, expect, test } from "bun:test";
import type { Board } from "@/api/client";
import { directorBoard, directors } from "@/components/studioHelpers";

function board(id: number, repo_path: string, project_dir = ""): Board {
  return {
    id,
    name: `b${id}`,
    slug: `b${id}`,
    repo_path,
    mount_path: "",
    project_dir,
    worktree_root: "",
    base_branch: "main",
    branch_prefix: "",
    git_author_name: "",
    git_author_email: "",
    created_at: 0,
    position: id,
  };
}

// directorBoard mirrors native `protocol.rs::pick_director_board`: the
// repo-root director, else the first. There is no user choice to honour.
describe("directorBoard", () => {
  test("prefers the repo-root board over an earlier project board", () => {
    const solo = board(1, "/solo", "app");
    const root = board(2, "/mono");
    expect(directorBoard([solo, root])?.id).toBe(2);
  });

  test("falls back to the first director when none is a repo root", () => {
    expect(directorBoard([board(3, "/a", "x"), board(4, "/b", "y")])?.id).toBe(3);
  });

  test("returns null without directors", () => {
    expect(directorBoard([])).toBeNull();
  });

  test("picks the monorepo root out of all boards", () => {
    const all = [board(5, "/mono", "web"), board(6, "/mono"), board(7, "/other", "svc")];
    expect(directorBoard(directors(all))?.id).toBe(6);
  });
});
