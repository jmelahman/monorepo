import { test, expect } from "@playwright/test";
import { execFileSync } from "node:child_process";
import { mkdtemp, rm } from "node:fs/promises";
import { join } from "node:path";
import { api } from "./fixtures/api";
import { mountRootFromConfig } from "./fixtures/seed";
import { NewBoardPage } from "./pages/NewBoardPage";

// New board opens from the B shortcut, as on native: Name, Repository path
// and Project directory, then create. There is no board edit, env or delete UI.
test.describe("New board", () => {
  test("B opens New board and creates the board", async ({ page }, testInfo) => {
    const repo = await mkdtemp(join(mountRootFromConfig(testInfo), "kanban-e2e-newboard-"));
    execFileSync("git", ["init", "-q", "-b", "main", repo]);
    const name = `e2e-new-board-${Date.now()}-${testInfo.workerIndex}`;
    const findBoard = async () => (await api.listBoards()).find((b) => b.name === name);
    try {
      const newBoard = new NewBoardPage(page);
      await newBoard.openWithShortcut();
      await expect(newBoard.fields).toHaveCount(3);
      await newBoard.create(name, repo);
      await expect.poll(findBoard).toBeTruthy();
    } finally {
      const board = await findBoard();
      if (board) await api.deleteBoard(board.id).catch(() => {});
      await rm(repo, { recursive: true, force: true }).catch(() => {});
    }
  });
});
