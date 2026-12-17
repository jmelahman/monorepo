import { test, expect } from "./fixtures/seed";
import { AppSettingsPage } from "./pages/AppSettingsPage";

// The legacy board header's reachable actions live in Settings → Boards:
// New board, Board settings and Archived tickets.
test.describe("Settings / Boards", () => {
  test("opens New board, Board settings and Archived tickets from Settings", async ({
    page,
    seed,
  }) => {
    const settings = new AppSettingsPage(page);
    await settings.open();

    await settings.openTab("boards");
    await expect(settings.boards.root).toContainText(seed.board.name);

    await settings.boards.archivedButton(seed.board.name).click();
    await expect(page.getByRole("heading", { name: "Archived tickets" })).toBeVisible();
    await page.keyboard.press("Escape");

    await settings.open();
    await settings.openTab("boards");
    await settings.boards.settingsButton(seed.board.name).click();
    await expect(page.getByRole("heading", { name: "Board settings" })).toBeVisible();
    await page.keyboard.press("Escape");

    await settings.open();
    await settings.openTab("boards");
    await settings.boards.newBoardButton().click();
    await expect(page.getByRole("heading", { name: "New board" })).toBeVisible();
  });
});
