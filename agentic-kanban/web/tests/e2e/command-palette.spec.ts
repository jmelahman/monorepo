import { expect, test } from "@playwright/test";
import { rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { api } from "./fixtures/api";
import { createDirectorRepo } from "./fixtures/director";
import { AppSettingsPage } from "./pages/AppSettingsPage";
import { CommandPalettePage } from "./pages/CommandPalettePage";
import { StudioPage } from "./pages/StudioPage";

test("navigates across pages and opens an exact ticket by keyboard", async ({ page }) => {
  const repo = await createDirectorRepo(tmpdir());
  const board = await api.createBoard({ name: `Palette E2E ${Date.now()}`, repo_path: repo });
  try {
    const ticket = await api.createTicket(board.id, {
      title: "Progress reporting",
      body: "Summarize weekly changes",
    });
    await page.setViewportSize({ width: 1440, height: 900 });
    const studio = new StudioPage(page);
    await studio.goto(board.id);
    await studio.expectMainView("board");

    const palette = new CommandPalettePage(page);
    await page.keyboard.press("Control+f");
    await expect(palette.dialog).toBeHidden();

    await palette.open();
    await palette.search("prog");
    await expect(palette.selected).toHaveText("Go to Progress");
    const out = process.env.KANBAN_PALETTE_SCREENSHOTS;
    if (out) await page.screenshot({ path: join(out, "web-palette-prog.png") });
    await palette.moveDown();
    await expect(palette.selected).toContainText(ticket.title);
    await palette.moveUp();
    await palette.run();
    await studio.topBar.expectPage("Progress");

    await palette.open();
    await palette.search(`#${ticket.id}`);
    await expect(palette.selected).toContainText(ticket.title);
    if (out) await page.screenshot({ path: join(out, "web-palette-ticket.png") });
    await palette.run();
    await studio.ticketSidebar.expectOpen(ticket.title);

    await palette.open();
    await palette.search("maximize");
    await palette.run();
    await studio.expectMainView("ticket");
    await palette.open();
    await palette.search("restore");
    await palette.run();
    await studio.ticketSidebar.expectOpen(ticket.title);

    await palette.open();
    await palette.dismiss();
    await studio.ticketSidebar.expectOpen(ticket.title);

    await palette.open();
    await palette.search("research");
    await palette.run();
    await studio.topBar.expectPage("Research");

    await palette.open();
    await palette.search("preferences");
    await expect(palette.selected).toHaveText("Open SettingsCtrl+Shift+P");
    await palette.run();
    const settings = new AppSettingsPage(page);
    await expect(settings.dialog).toBeVisible();
    await page.keyboard.press("Control+k");
    await expect(palette.dialog).toBeHidden();
    await expect(settings.dialog).toBeVisible();
  } finally {
    await api.deleteBoard(board.id);
    await rm(repo, { recursive: true, force: true });
  }
});

test("ignores a stored binding override and dismisses on an outside click", async ({ page }) => {
  // Shortcuts are fixed, as on native: an old Settings override doesn't apply.
  await page.addInitScript(() => {
    localStorage.setItem("kanban.keybindings", JSON.stringify({ "board.search": "Ctrl+J" }));
  });
  await page.goto("/");
  const palette = new CommandPalettePage(page);
  await page.keyboard.press("Control+j");
  await expect(palette.dialog).toBeHidden();
  await palette.open("Control+k");
  await palette.dismissByClick();
});

test("switching boards can reach a different repository", async ({ page }) => {
  const source = await createDirectorRepo(tmpdir());
  const destination = await createDirectorRepo(tmpdir());
  const id = Date.now();
  const original = await api.createBoard({ name: `Palette origin ${id}`, repo_path: source });
  const other = await api.createBoard({
    name: `Palette destination ${id}`,
    repo_path: destination,
  });
  try {
    const title = "Ticket on the other board";
    await api.createTicket(other.id, { title });
    const studio = new StudioPage(page);
    await studio.goto(original.id);
    await studio.expectBoardTicket(title, false);

    const palette = new CommandPalettePage(page);
    await palette.open();
    await palette.search(`switch destination ${id}`);
    await expect(palette.selected).toContainText(other.name);
    await palette.run();
    await studio.expectBoardTicket(title, true);
  } finally {
    await api.deleteBoard(other.id);
    await api.deleteBoard(original.id);
    await rm(source, { recursive: true, force: true });
    await rm(destination, { recursive: true, force: true });
  }
});
