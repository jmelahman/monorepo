import { expect, type Page } from "@playwright/test";
import { StudioPage } from "./StudioPage";

export class ProgressPage {
  constructor(readonly page: Page) {}

  async open(boardId: number) {
    await new StudioPage(this.page).goto(boardId);
    await this.page.getByRole("button", { name: "Progress", exact: true }).click();
  }

  async openCamera(name: string) {
    await this.page
      .getByRole("navigation", { name: "Cameras" })
      .getByRole("button", { name, exact: false })
      .click();
  }

  async showStacked() {
    await this.page.getByRole("button", { name: "Stacked", exact: true }).click();
  }

  async chooseScale(step: number) {
    const slider = this.page.getByRole("slider", { name: "Preview scale" });
    await slider.fill(String(step));
    await expect(slider).toHaveValue(String(step));
  }

  async expectScale(camera: string, ratio: number) {
    const a = this.page.getByRole("img", { name: `${camera} (A: v1)`, exact: true });
    await expect(a).toBeVisible();
    await expect
      .poll(() =>
        a.evaluate((image) => {
          const first = image.parentElement!;
          const second = first.nextElementSibling!;
          const column = first.parentElement!.parentElement!.parentElement!;
          const ap = first.getBoundingClientRect();
          const bp = second.getBoundingClientRect();
          return {
            percent: Math.round((ap.width / column.getBoundingClientRect().width) * 100),
            stacked: ap.bottom < bp.top && ap.left === bp.left && ap.width === bp.width,
            overflows: column.scrollWidth > column.clientWidth,
          };
        }),
      )
      .toEqual({ percent: ratio, stacked: true, overflows: false });
  }

  async cameraSidebarSize() {
    return this.page.getByRole("navigation", { name: "Cameras" }).evaluate((sidebar) => ({
      width: sidebar.getBoundingClientRect().width,
      images: Array.from(
        sidebar.querySelectorAll("img"),
        (img) => img.getBoundingClientRect().width,
      ),
    }));
  }

  async expectSingleAtFullWidth(camera: string) {
    const image = this.page.getByRole("img", { name: `${camera} (solo)`, exact: true });
    await expect(image).toHaveCount(1);
    await expect(image).toBeVisible();
    await expect
      .poll(() =>
        image.evaluate((img) => {
          const column = img.parentElement!.parentElement!.parentElement!;
          return (
            img.getBoundingClientRect().width === column.getBoundingClientRect().width &&
            column.querySelectorAll("img").length === 1 &&
            column.scrollWidth === column.clientWidth
          );
        }),
      )
      .toBe(true);
    await expect(this.page.getByRole("button", { name: "Stacked", exact: true })).toHaveCount(0);
  }

  async expectNoSelection() {
    await expect(this.page.getByRole("checkbox", { name: /^Select / })).toHaveCount(0);
    await expect(this.page.getByRole("button", { name: /^Delete / })).toHaveCount(0);
  }

  async startSelection() {
    await this.page.getByRole("button", { name: "Select", exact: true }).click();
  }

  async chooseStill(name: string) {
    await this.page.getByRole("checkbox", { name, exact: true }).check();
  }

  async cancelWithEscape() {
    await this.page.keyboard.press("Escape");
  }

  async reviewDelete(count: number) {
    await this.page.getByRole("button", { name: `Delete ${count}`, exact: true }).click();
    await expect(
      this.page.getByRole("dialog", { name: `Delete ${count} screenshots?` }),
    ).toBeVisible();
  }

  async confirmDelete(count: number) {
    await this.page
      .getByRole("dialog")
      .getByRole("button", { name: `Delete ${count}`, exact: true })
      .click();
  }
}
