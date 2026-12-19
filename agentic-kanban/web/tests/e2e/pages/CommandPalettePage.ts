import { expect, type Locator, type Page } from "@playwright/test";

export class CommandPalettePage {
  readonly dialog: Locator;
  readonly query: Locator;
  readonly selected: Locator;

  constructor(readonly page: Page) {
    this.dialog = page.getByRole("dialog", { name: "Command palette" });
    this.query = this.dialog.getByRole("combobox", { name: "Search tickets and commands" });
    this.selected = this.dialog.getByRole("option", { selected: true });
  }

  async open(binding = "Control+k") {
    await this.page.keyboard.press(binding);
    await expect(this.query).toBeFocused();
  }

  async search(text: string) {
    await this.query.fill(text);
  }

  async moveDown() {
    await this.page.keyboard.press("ArrowDown");
  }

  async moveUp() {
    await this.page.keyboard.press("ArrowUp");
  }

  async run() {
    await this.page.keyboard.press("Enter");
    await expect(this.dialog).toBeHidden();
  }

  async dismissByClick() {
    await this.page.mouse.click(4, 4);
    await expect(this.dialog).toBeHidden();
  }

  async dismiss() {
    await this.page.keyboard.press("Escape");
    await expect(this.dialog).toBeHidden();
  }
}
