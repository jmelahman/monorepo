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

  test("connecting, reconnecting and redrawing never takes focus from a text field", async ({
    page,
    directorBoard: { board, repo },
  }) => {
    const director = await standInDirector(page, board.id, { running: false });
    await askUser(repo, "free-text-note", "What should the tagline be?", []);
    const studio = new StudioPage(page);
    await studio.goto(board.id);
    await expect(studio.director.root).toContainText("Director is stopped");
    const field = studio.director.textAnswer("free-text-note");
    await field.fill("ship");
    await expect(field).toBeFocused();

    // The director connects while the text field is in use.
    director.setRunning(true);
    await expect.poll(() => director.connections()).toBe(1);
    await expect(studio.director.terminal).toBeVisible();
    await expect(field).toBeFocused();
    await page.keyboard.type(" it");
    await expect(field).toHaveValue("ship it");

    // It reconnects after a stop/start cycle.
    director.setRunning(false);
    await expect(studio.director.root).toContainText("Director is stopped");
    director.setRunning(true);
    await expect.poll(() => director.connections()).toBe(2);
    await expect(studio.director.terminal).toBeVisible();
    await expect(field).toBeFocused();
    await page.keyboard.type(" now");
    await expect(field).toHaveValue("ship it now");

    // New output redraws the terminal.
    director.say("an update");
    await expect(field).toBeFocused();
    await page.keyboard.type("!");
    await expect(field).toHaveValue("ship it now!");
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
    await expect(studio.boardView).toBeVisible();

    // The key works while typing in the terminal.
    await studio.director.focusTerminal();
    await studio.director.toggleFullscreenByKey();
    await studio.director.expectFullscreen(true);
    await expect(studio.boardView).toBeHidden();
    await expect(studio.director.terminal).toBeFocused();

    // Escape inside the terminal is the agent's, not the pane's.
    await studio.director.pressEscapeInTerminal();
    await studio.director.expectFullscreen(true);

    await studio.reload();
    await studio.director.expectFullscreen(true);
    await expect(studio.boardView).toBeHidden();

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
    await expect(studio.director.terminal).toBeFocused();
    await studio.director.toggleHiddenByKey();
    await studio.director.expectHidden(true);
    await studio.director.folded.click();
    await studio.director.expectHidden(false);
    await expect(studio.director.terminal).toBeFocused();

    // Hiding leaves fullscreen, so showing again restores the split.
    await studio.director.toggleFullscreenByKey();
    await studio.director.expectFullscreen(true);
    await studio.director.toggleHiddenByKey();
    await studio.director.expectHidden(true);
    await expect(studio.boardView).toBeVisible();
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

  test("ignores a saved Ticket view and toggles only with an open ticket", async ({
    page,
    directorBoard: { board },
  }) => {
    await standInDirector(page, board.id);
    const ticket = await api.createTicket(board.id, { title: "Maximize from the board" });
    const studio = new StudioPage(page);
    await studio.goto(board.id);
    await page.evaluate(() => localStorage.setItem("studio.main", JSON.stringify("ticket")));
    await studio.reload();
    await studio.expectMainView("board");
    await studio.toggleTicketSizeByKey();
    await studio.expectMainView("board");

    await studio.boardTicket(ticket.title).click();
    await studio.toggleTicketSizeByKey();
    await studio.expectMainView("ticket");
    await studio.toggleTicketSizeByKey();
    await studio.expectMainView("board");
    await studio.ticketSidebar.expectOpen(ticket.title);
    await studio.toggleTicketSizeByKey();
    await studio.expectMainView("ticket");
    await studio.reload();
    await studio.expectMainView("board");
    await studio.ticketSidebar.expectOpen(ticket.title);
  });

  test("the queue chip shows a stalled queue and brings back a hidden director", async ({
    page,
    directorBoard: { board },
  }) => {
    await standInDirector(page, board.id);
    const stalled = await api.createTicket(board.id, { title: "stalled worker" });
    await stalledQueue(page, board.id, 3, stalled.id);
    const studio = new StudioPage(page);
    await studio.goto(board.id);
    await studio.topBar.expectQueue("stalled", "● STALLED · director not running · QUEUED 3");

    await studio.director.hideByButton();
    await studio.director.expectHidden(true);
    await studio.topBar.queueChip.click();
    await expect(studio.topBar.agentStatus).toContainText("director not running");
    await studio.topBar.stallLink.click();
    await studio.director.expectHidden(false);
  });

  test("answering a WAITING ON YOU question posts the answer and confirms it", async ({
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
    await expect(studio.director.answered.root).toContainText("You answered: Red");

    // Submit a free-text answer to the last question; Done hides the column.
    await studio.director.waitingOnYou
      .getByRole("textbox", { name: "Answer: free-text-note" })
      .fill("Ship it");
    await studio.director.waitingOnYou.getByRole("button", { name: "Answer" }).click();
    await expect(studio.director.answered.root).toContainText("You answered: Ship it");
    await studio.director.answered.next.click();
    await expect(studio.director.waitingOnYou).toBeHidden();
  });

  test("stopped director shows Start Director, and the driver chip switches agent and stops", async ({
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

    // Open the driver chip menu: switch harness to Claude Code, then stop.
    await studio.director.driverChip.click();
    await expect(studio.director.driverMenu).toBeVisible();
    await studio.director.driverMenu.getByRole("button", { name: "Claude Code" }).click();
    await expect(studio.director.driverChip).toHaveText("Claude Code ▾");
    await studio.director.driverMenu.getByRole("button", { name: "OpenCode" }).click();
    await expect(studio.director.driverChip).toHaveText("OpenCode ▾");
    await studio.director.driverMenu.getByRole("button", { name: "Claude Code" }).click();
    await expect(studio.director.driverChip).toHaveText("Claude Code ▾");

    await studio.director.driverMenu.getByRole("button", { name: "Stop" }).click();
    await expect(studio.director.root).toContainText("Director is stopped");
    await expect(studio.director.root).toContainText("Start the director (claude)");
    await expect(studio.director.startButton).toHaveText("Start Director");
  });

  test("the driver chip has no board selector; the studio keeps its auto-picked director", async ({
    page,
    directorBoard: { board },
  }) => {
    const director = await standInDirector(page, board.id);
    const studio = new StudioPage(page);
    await studio.goto(board.id);

    await expect.poll(() => director.connected()).toBe(true);
    await studio.director.driverChip.click();
    await expect(studio.director.driverMenu).toBeVisible();
    await expect(studio.director.directorBoardSelect).toHaveCount(0);
    await expect(studio.director.driverMenu).not.toContainText("Board");

    await studio.page.keyboard.press("Escape");
    await studio.director.focusTerminal();
    await studio.director.typeInTerminal("alpha");
    await expect.poll(() => director.typed()).toBe("alpha");
    await expect
      .poll(() => studio.page.evaluate(() => localStorage.getItem("studio.director.board")))
      .toBeNull();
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
