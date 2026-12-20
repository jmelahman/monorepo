import { expect, type Locator, type Page } from "@playwright/test";

// The New board modal, opened with the B shortcut as on native.
export class NewBoardPage {
  readonly dialog: Locator;
  readonly fields: Locator;
  readonly name: Locator;
  readonly repoPath: Locator;
  readonly projectDir: Locator;

  constructor(readonly page: Page) {
    this.dialog = page.getByRole("dialog").filter({ hasText: "New board" });
    this.fields = this.dialog.getByRole("textbox");
    this.name = this.dialog.getByLabel("Name");
    this.repoPath = this.dialog.getByLabel("Repository path");
    this.projectDir = this.dialog.getByLabel("Project directory");
  }

  // openWithShortcut loads the app and presses B away from any text field.
  async openWithShortcut() {
    await this.page.goto("/");
    await expect(this.page.getByRole("button", { name: "Settings", exact: true })).toBeVisible();
    await this.page.locator("body").click({ position: { x: 1, y: 1 } });
    await this.page.keyboard.press("b");
    await expect(this.dialog).toBeVisible();
  }

  async create(name: string, repoPath: string) {
    await this.name.fill(name);
    await this.repoPath.fill(repoPath);
    await this.dialog.getByRole("button", { name: "create" }).click();
    await expect(this.dialog).toBeHidden();
  }
}
