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
  test("has native's tabs plus workers and insights, and opens on director", async ({
    page,
    directorBoard: { board },
  }) => {
    const studio = new StudioPage(page);
    const settings = new AppSettingsPage(page);
    await studio.goto(board.id);
    await settings.openFromStudio();

    await expect(settings.tabs).toHaveText([
      "director",
      "workers",
      "insights",
      "terminal",
      "appearance",
      "shortcuts",
    ]);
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
    // Native's Director page has no auto-compact field or shell attach row.
    await expect(settings.director.autocompact).toHaveCount(0);
    await expect(settings.director.attachFromShell).toHaveCount(0);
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

    await expect(settings.terminal.useBackground).toBeVisible();
    await expect(settings.terminal.backgroundColor).toHaveCount(0);
    await settings.terminal.expectUIFont(/^"IBM Plex Mono"/);
    await settings.terminal.setFontFamily("Courier New");
    await settings.terminal.expectUIFont(/^"Courier New", "IBM Plex Mono"/);

    await studio.reload();
    await settings.terminal.expectUIFont(/^"Courier New"/);
  });

  test("appearance is dark-only with native's six accents", async ({
    page,
    directorBoard: { board },
  }) => {
    await page.addInitScript(() => {
      // A preset and theme from before the native six are ignored.
      if (!sessionStorage.getItem("seeded")) {
        sessionStorage.setItem("seeded", "1");
        localStorage.setItem("kanban.accent", "teal");
        localStorage.setItem("kanban.themeMode", "light");
        localStorage.setItem("kanban.contrast", "high");
      }
    });
    const studio = new StudioPage(page);
    const settings = new AppSettingsPage(page);
    await studio.goto(board.id);
    await expect(page.locator("html")).not.toHaveAttribute("data-theme", /.*/);
    await expect(page.locator("html")).not.toHaveAttribute("data-contrast", /.*/);
    await settings.appearance.expectAccent("sky");

    await settings.openFromStudio();
    await settings.openTab("appearance");
    await expect(settings.appearance.swatches).toHaveCount(6);
    for (const [i, label] of ["Sky", "Red", "Orange", "Amber", "Green", "Violet"].entries()) {
      await expect(settings.appearance.swatches.nth(i)).toHaveAttribute("aria-label", label);
    }
    await expect(settings.appearance.accentName).toHaveText("Sky");
    await expect(settings.appearance.themeMode).toHaveCount(0);
    await expect(settings.appearance.highContrast).toHaveCount(0);

    await settings.appearance.pick("Violet");
    await expect(settings.appearance.accentName).toHaveText("Violet");
    await settings.appearance.expectAccent("violet");
    await studio.reload();
    await settings.appearance.expectAccent("violet");
  });

  test("shortcuts are native's read-only defaults", async ({ page, directorBoard: { board } }) => {
    await page.addInitScript(() => {
      localStorage.setItem("kanban.keybindings", JSON.stringify({ "board.search": "Ctrl+J" }));
    });
    const studio = new StudioPage(page);
    const settings = new AppSettingsPage(page);
    await studio.goto(board.id);
    await settings.openFromStudio();
    await settings.openTab("shortcuts");

    await expect(settings.shortcuts.groups).toHaveText(["Session", "Navigation", "Ticket"]);
    await expect(settings.shortcuts.rows).toHaveCount(12);
    await expect(settings.shortcuts.binding("board.search")).toHaveText("Ctrl+K");
    await expect(settings.shortcuts.binding("tab.next")).toHaveText("Ctrl+Alt+PageDown");
    await expect(settings.shortcuts.root.getByRole("button")).toHaveCount(0);
    await expect(settings.shortcuts.root).toContainText("Read-only");
  });
});
