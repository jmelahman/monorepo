import { test as base, expect } from "@playwright/test";
import { rm } from "node:fs/promises";
import { api, type Board, type Ticket } from "./fixtures/api";
import { createDirectorRepo } from "./fixtures/director";
import { git } from "./fixtures/repo";
import { mountRootFromConfig } from "./fixtures/seed";
import { AppSettingsPage } from "./pages/AppSettingsPage";
import { StudioPage } from "./pages/StudioPage";

const test = base.extend<{ seed: { board: Board; ticket: Ticket } }>({
  seed: async ({}, use, testInfo) => {
    const repo = await createDirectorRepo(mountRootFromConfig(testInfo));
    // Starting a session branches a worktree off main, which needs a commit.
    const author = ["-c", "user.name=kanban e2e", "-c", "user.email=e2e@example.com"];
    git(repo, ...author, "commit", "--allow-empty", "-m", "init");
    const board = await api.createBoard({
      name: `e2e-workers-${Date.now()}-${testInfo.workerIndex}`,
      repo_path: repo,
    });
    const ticket = await api.createTicket(board.id, { title: "session ticket" });
    await use({ board, ticket });
    await api.deleteBoard(board.id).catch(() => {});
    await rm(repo, { recursive: true, force: true }).catch(() => {});
  },
});

// Settings → Workers sets the limits counted across all boards. They are
// server-wide, so each test clears what it set.
test.describe("Worker limits across all boards", () => {
  test.afterEach(async () => {
    const { harnesses } = await api.workerLimits();
    await api.setWorkerLimits({
      total: null,
      harnesses: Object.fromEntries(Object.keys(harnesses).map((id) => [id, null])),
    });
  });

  test("limits are saved, kept over a reload and removed again", async ({
    page,
    seed,
  }, testInfo) => {
    const studio = new StudioPage(page);
    const settings = new AppSettingsPage(page);
    await studio.goto(seed.board.id);
    await settings.openFromStudio();
    await settings.openTab("workers");
    await expect(settings.workers.limit("All workers")).toHaveValue("");

    await settings.workers.setLimit("All workers", "8");
    await settings.workers.setLimit("Claude Code", "4");
    await expect.poll(async () => (await api.workerLimits()).total.limit).toBe(8);
    await expect.poll(async () => (await api.workerLimits()).harnesses.claude.limit).toBe(4);

    await studio.reload();
    await settings.openFromStudio();
    await settings.openTab("workers");
    await expect(settings.workers.limit("All workers")).toHaveValue("8");
    await expect(settings.workers.limit("Claude Code")).toHaveValue("4");
    const shot = testInfo.outputPath("settings-workers.png");
    await page.screenshot({ path: shot });
    await testInfo.attach("settings-workers", { path: shot, contentType: "image/png" });

    await settings.workers.setLimit("All workers", "many");
    await expect(settings.workers.root).toContainText("Enter a whole number");
    await settings.workers.setLimit("All workers", "");
    await expect.poll(async () => (await api.workerLimits()).total.limit).toBeNull();
    expect((await api.workerLimits()).harnesses.claude.limit).toBe(4);
  });

  test("Start Session says which limit is full", async ({ page, seed }) => {
    await api.setWorkerLimits({ total: 0 });
    const studio = new StudioPage(page);
    await studio.goto(seed.board.id);
    await studio.overviewTicket("session ticket").click();
    await studio.ticketPane.startButton.click();
    await expect(studio.ticketPane.root).toContainText(
      "workers are at their global limit (0/0 across all boards)",
    );
  });
});
