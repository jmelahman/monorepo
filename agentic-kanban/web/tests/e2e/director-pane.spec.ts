import { test as base, expect } from "@playwright/test";
import { rm } from "node:fs/promises";
import { api, type Board } from "./fixtures/api";
import {
  askUser,
  createDirectorRepo,
  stalledQueue,
  standInDirector,
  standInDirectorShell,
} from "./fixtures/director";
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

  test("the Terminal tab attaches and focuses a shell PTY", async ({
    page,
    directorBoard: { board },
  }) => {
    const director = await standInDirector(page, board.id);
    const shell = await standInDirectorShell(page, board.id);
    const studio = new StudioPage(page);
    await studio.goto(board.id);
    await expect.poll(() => director.connected()).toBe(true);

    await studio.director.openTerminalTab();
    await expect.poll(() => shell.connected()).toBe(true);
    await expect(studio.director.terminal).toBeVisible();
    await expect(studio.director.terminal).toBeFocused();
    await studio.director.typeInTerminal("pwd");
    await expect.poll(() => shell.typed()).toBe("pwd");

    // Switching back reattaches the director agent terminal and focuses it.
    await studio.director.openDirectorTab();
    await expect.poll(() => director.connections()).toBe(2);
    await expect(studio.director.terminal).toBeVisible();
    await expect(studio.director.terminal).toBeFocused();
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

  test("answering a WAITING ON YOU question posts the answer and clears the row", async ({
    page,
    directorBoard: { board, repo },
  }) => {
    await standInDirector(page, board.id);
    await askUser(repo, "pick-a-colour", "Red or blue?", ["Red", "Blue"]);
    await askUser(repo, "free-text-note", "What should the tagline be?", []);

    const studio = new StudioPage(page);
    await studio.goto(board.id);

    await expect(studio.director.waitingOnYou).toBeVisible();
    await expect(studio.director.question("pick-a-colour")).toBeVisible();
    await expect(studio.director.question("free-text-note")).toBeVisible();

    // WAITING ON YOU sits to the right of the terminal, not stacked above it.
    const termBox = (await studio.director.terminal.boundingBox())!;
    const inboxBox = (await studio.director.waitingOnYou.boundingBox())!;
    expect(inboxBox.x).toBeGreaterThanOrEqual(termBox.x + termBox.width - 2);
    // And the terminal has left padding instead of sitting flush on pixel 0.
    expect(termBox.x).toBeGreaterThanOrEqual(16);

    // Click an option button to answer the first question.
    await studio.director.waitingOnYou.getByRole("button", { name: "Red" }).click();
    await expect(studio.director.question("pick-a-colour")).toBeHidden();

    // Submit a free-text answer to clear the last question and hide the column.
    await studio.director.waitingOnYou
      .getByRole("textbox", { name: "Answer: free-text-note" })
      .fill("Ship it");
    await studio.director.waitingOnYou.getByRole("button", { name: "Answer" }).click();
    await expect(studio.director.waitingOnYou).toBeHidden();
  });

  test("stopped director shows Start Director, and the driver chip switches agent and pauses", async ({
    page,
    directorBoard: { board },
  }) => {
    const director = await standInDirector(page, board.id, { running: false, agent: "agy" });
    const studio = new StudioPage(page);
    await studio.goto(board.id);

    await expect(studio.director.driverChip).toHaveText("Antigravity ▾");
    await expect(studio.director.root).toContainText("Director is stopped");
    await expect(studio.director.root).toContainText("Start the director (agy)");
    await expect(studio.director.startButton).toHaveText("Start Director");

    await studio.director.startButton.click();
    await expect.poll(() => director.connected()).toBe(true);
    await expect(studio.director.terminal).toBeVisible();

    // Open the driver chip menu: switch harness to Claude Code, then pause.
    await studio.director.driverChip.click();
    await expect(studio.director.driverMenu).toBeVisible();
    await studio.director.driverMenu.getByRole("button", { name: "Claude Code" }).click();
    await expect(studio.director.driverChip).toHaveText("Claude Code ▾");
    await studio.director.driverMenu.getByRole("button", { name: "OpenCode" }).click();
    await expect(studio.director.driverChip).toHaveText("OpenCode ▾");
    await studio.director.driverMenu.getByRole("button", { name: "Claude Code" }).click();
    await expect(studio.director.driverChip).toHaveText("Claude Code ▾");

    await studio.director.driverMenu.getByRole("button", { name: "Pause" }).click();
    await expect(studio.director.root).toContainText("Director is paused");
    await expect(studio.director.root).toContainText("Resume the director (claude)");
    await expect(studio.director.startButton).toHaveText("Resume Director");
  });

  test("switching director boards via the driver chip reattaches the terminal", async ({
    page,
    directorBoard: { board: boardA },
  }, testInfo) => {
    const repoB = await createDirectorRepo(mountRootFromConfig(testInfo));
    const boardB = await api.createBoard({
      name: `e2e-director-b-${Date.now()}-${testInfo.workerIndex}`,
      repo_path: repoB,
    });
    try {
      const dirA = await standInDirector(page, boardA.id);
      const dirB = await standInDirector(page, boardB.id);
      const studio = new StudioPage(page);
      await studio.goto(boardA.id);

      await expect.poll(() => dirA.connected()).toBe(true);
      await studio.director.focusTerminal();
      await studio.director.typeInTerminal("alpha");
      await expect.poll(() => dirA.typed()).toBe("alpha");

      await studio.director.driverChip.click();
      await studio.director.driverMenu
        .getByRole("combobox", { name: "Director board" })
        .selectOption(String(boardB.id));

      await expect.poll(() => dirB.connected()).toBe(true);
      await studio.director.focusTerminal();
      await studio.director.typeInTerminal("beta");
      await expect.poll(() => dirB.typed()).toBe("beta");
      expect(dirA.typed()).toBe("alpha");
    } finally {
      await api.deleteBoard(boardB.id).catch(() => {});
      await rm(repoB, { recursive: true, force: true }).catch(() => {});
    }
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
