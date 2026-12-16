import { test as base, expect } from "@playwright/test";
import { rm } from "node:fs/promises";
import { api, type Board } from "./fixtures/api";
import { askUser, createDirectorRepo, stalledQueue, standInDirector } from "./fixtures/director";
import { mountRootFromConfig } from "./fixtures/seed";
import { PhoneDirector, StudioPage } from "./pages/StudioPage";

// The director dock and the Studio shell around it: typing survives the
// director's updates; fullscreen, hide, the divider's height and the
// BOARD | TICKET switch are remembered; the queue chip reports a stall; and
// the phone's composer grows to fit long messages.

const test = base.extend<{ directorBoard: { board: Board; repo: string } }>({
  directorBoard: async ({}, use, testInfo) => {
    const repo = await createDirectorRepo(mountRootFromConfig(testInfo));
    const board = await api.createBoard({
      name: `e2e-director-${Date.now()}-${testInfo.workerIndex}`,
      repo_path: repo,
    });
    await use({ board, repo });
    await api.deleteBoard(board.id).catch(() => {});
    await rm(repo, { recursive: true, force: true }).catch(() => {});
  },
});

test.describe("Director pane", () => {
  test("typing in the terminal survives director updates and a new question", async ({
    page,
    directorBoard: { board, repo },
  }) => {
    const director = await standInDirector(page, board.id);
    const studio = new StudioPage(page);
    await studio.goto(board.id);

    await expect.poll(() => director.connected()).toBe(true);
    await studio.director.focusTerminal();
    await studio.director.typeInTerminal("hello ");

    // The terminal paints to a canvas, so the updates are checked as sent.
    expect(director.say("update one")).toBe(1);
    await askUser(repo, "pick-a-colour", "Red or blue?", ["Red", "Blue"]);
    await expect(studio.director.question("pick-a-colour")).toBeVisible();
    expect(director.say("update two")).toBe(2);

    await expect(studio.director.terminal).toBeFocused();
    await studio.director.typeInTerminal("world");
    await expect.poll(() => director.typed()).toBe("hello world");
  });

  test("fullscreen toggles by key and button, survives reload, and Esc leaves it", async ({
    page,
    directorBoard: { board },
  }) => {
    await standInDirector(page, board.id);
    const studio = new StudioPage(page);
    await studio.goto(board.id);
    await studio.director.expectFullscreen(false);
    await expect(studio.overview).toBeVisible();

    // The key works while typing in the terminal.
    await studio.director.focusTerminal();
    await studio.director.toggleFullscreenByKey();
    await studio.director.expectFullscreen(true);
    await expect(studio.overview).toBeHidden();
    await expect(studio.director.terminal).toBeFocused();

    // Escape inside the terminal is the agent's, not the pane's.
    await studio.director.pressEscapeInTerminal();
    await studio.director.expectFullscreen(true);

    await studio.reload();
    await studio.director.expectFullscreen(true);
    await expect(studio.overview).toBeHidden();

    await studio.director.leaveFullscreenByEscape();
    await studio.director.expectFullscreen(false);
    await studio.reload();
    await studio.director.expectFullscreen(false);

    await studio.director.toggleFullscreenByButton();
    await studio.director.expectFullscreen(true);
    await studio.director.toggleFullscreenByButton();
    await studio.director.expectFullscreen(false);
  });

  test("hide folds the dock to a bar, by button and by key, and survives reload", async ({
    page,
    directorBoard: { board },
  }) => {
    await standInDirector(page, board.id);
    const studio = new StudioPage(page);
    await studio.goto(board.id);
    await studio.director.expectHidden(false);

    await studio.director.hideByButton();
    await studio.director.expectHidden(true);
    await expect(studio.director.folded).toContainText("Running");
    await studio.reload();
    await studio.director.expectHidden(true);

    await studio.director.toggleHiddenByKey();
    await studio.director.expectHidden(false);
    await studio.director.toggleHiddenByKey();
    await studio.director.expectHidden(true);
    await studio.director.folded.click();
    await studio.director.expectHidden(false);

    // Hiding leaves fullscreen, so showing again restores the split.
    await studio.director.toggleFullscreenByKey();
    await studio.director.expectFullscreen(true);
    await studio.director.toggleHiddenByKey();
    await studio.director.expectHidden(true);
    await expect(studio.overview).toBeVisible();
    await studio.director.toggleHiddenByKey();
    await studio.director.expectFullscreen(false);
  });

  test("the divider's height survives a reload", async ({ page, directorBoard: { board } }) => {
    await standInDirector(page, board.id);
    const studio = new StudioPage(page);
    await studio.goto(board.id);
    const before = await studio.director.height();

    await studio.director.dragDividerBy(-150);
    await expect.poll(() => studio.director.height()).toBeGreaterThan(before + 140);
    const dragged = await studio.director.height();

    await studio.reload();
    await expect.poll(() => studio.director.height()).toBe(dragged);
  });

  test("BOARD | TICKET switches the main area and is remembered", async ({
    page,
    directorBoard: { board },
  }) => {
    await standInDirector(page, board.id);
    const studio = new StudioPage(page);
    await studio.goto(board.id);
    await studio.topBar.expectMainView("ticket");
    await expect(studio.overview).toBeVisible();

    await studio.topBar.toggleMainViewByKey();
    await studio.topBar.expectMainView("board");
    await expect(studio.boardView).toBeVisible();
    await expect(studio.overview).toBeHidden();
    await studio.reload();
    await studio.topBar.expectMainView("board");

    await studio.topBar.ticketSwitch.click();
    await studio.topBar.expectMainView("ticket");
    await expect(studio.overview).toBeVisible();
  });

  test("the queue chip shows a stalled queue and brings back a hidden director", async ({
    page,
    directorBoard: { board },
  }) => {
    await standInDirector(page, board.id);
    await stalledQueue(page, board.id, 3);
    const studio = new StudioPage(page);
    await studio.goto(board.id);
    await studio.topBar.expectQueue("stalled", "● STALLED · director not running · READY 3");

    await studio.director.hideByButton();
    await studio.director.expectHidden(true);
    await studio.topBar.queueChip.click();
    await studio.director.expectHidden(false);
  });

  test("the phone composer keeps focus through updates and grows for a long message", async ({
    page,
    directorBoard: { board },
  }) => {
    const director = await standInDirector(page, board.id);
    const phone = new PhoneDirector(page);
    await phone.goto(board.id);

    const lines = Array.from({ length: 30 }, (_, i) => `line ${i + 1}`);
    await phone.typeLines(lines, async (i) => {
      if (i !== 0) return;
      director.reply("A new update from the director.");
      await phone.expectMessage("A new update from the director.");
      await expect(phone.composer).toBeFocused();
    });
    await expect(phone.composer).toHaveValue(lines.join("\n"));
    await phone.expectComposerFits(0.5);
    await phone.expectComposerReaches("line 30");

    await phone.send();
    await expect.poll(() => director.sent()).toEqual([lines.join("\n")]);
    await expect(phone.composer).toHaveValue("");
  });
});
