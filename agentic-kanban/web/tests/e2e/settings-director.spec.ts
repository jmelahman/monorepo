import { test as base, expect } from "@playwright/test";
import { rm } from "node:fs/promises";
import { api, type Board } from "./fixtures/api";
import { createDirectorRepo } from "./fixtures/director";
import { mountRootFromConfig } from "./fixtures/seed";
import { AppSettingsPage } from "./pages/AppSettingsPage";
import { StudioPage } from "./pages/StudioPage";

// Settings → Director writes straight to the board, as native does: the
// "The director may" checkboxes edit director.forbid and the brief editor
// writes .board/director.md. Settings → Terminal sets the UI font too.

const test = base.extend<{ directorBoard: { board: Board; repo: string } }>({
  directorBoard: async ({}, use, testInfo) => {
    const repo = await createDirectorRepo(mountRootFromConfig(testInfo));
    const board = await api.createBoard({
      name: `e2e-settings-${Date.now()}-${testInfo.workerIndex}`,
      repo_path: repo,
    });
    await use({ board, repo });
    await api.deleteBoard(board.id).catch(() => {});
    await rm(repo, { recursive: true, force: true }).catch(() => {});
  },
});

test.describe("Settings", () => {
  test("has only native's tabs and opens on director", async ({
    page,
    directorBoard: { board },
  }) => {
    const studio = new StudioPage(page);
    const settings = new AppSettingsPage(page);
    await studio.goto(board.id);
    await settings.openFromStudio();

    await expect(settings.tabs).toHaveText(["director", "terminal", "appearance", "shortcuts"]);
    await expect(settings.director.root).toBeVisible();
    // No server-version footer, as on native.
    await expect(settings.footer).toHaveCount(0);
  });

  test("a forbid box and the brief are saved to the board", async ({
    page,
    directorBoard: { board },
  }) => {
    const studio = new StudioPage(page);
    const settings = new AppSettingsPage(page);
    await studio.goto(board.id);
    await settings.openFromStudio();
    await settings.openTab("director");

    const land = settings.director.may("Land finished tickets");
    await expect(land).toBeChecked();
    await expect(settings.director.attachCommand).toHaveText(
      `kanban director attach --board ${board.id}`,
    );
    await land.uncheck();
    await expect
      .poll(async () => (await api.director(board.id)).limits?.forbid ?? [])
      .toEqual(["land"]);

    await settings.director.openBrief();
    await settings.director.brief.write("# Brief\n\nShip the settings ticket first.\n");
    await settings.director.brief.save();
    await expect
      .poll(async () => (await api.directorBrief(board.id)).text)
      .toBe("# Brief\n\nShip the settings ticket first.\n");

    await studio.reload();
    await settings.openFromStudio();
    await settings.openTab("director");
    await expect(settings.director.may("Land finished tickets")).not.toBeChecked();
    await expect(settings.director.may("Start and stop workers")).toBeChecked();
    await settings.director.openBrief();
    await expect(settings.director.brief.textarea).toHaveValue(
      "# Brief\n\nShip the settings ticket first.\n",
    );
  });

  test("the terminal font family becomes the UI font and survives reload", async ({
    page,
    directorBoard: { board },
  }) => {
    const studio = new StudioPage(page);
    const settings = new AppSettingsPage(page);
    await studio.goto(board.id);
    await settings.openFromStudio();
    await settings.openTab("terminal");

    await settings.terminal.expectUIFont(/^"IBM Plex Mono"/);
    await settings.terminal.setFontFamily("Courier New");
    await settings.terminal.expectUIFont(/^"Courier New", "IBM Plex Mono"/);

    await studio.reload();
    await settings.terminal.expectUIFont(/^"Courier New"/);
  });
});
