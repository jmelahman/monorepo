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

  async expectPairLayout(
    camera: string,
    ratio: number,
    layout: "columns" | "stacked",
    view: "overview" | "compare",
  ) {
    const name = view === "overview" ? `${camera} (v1)` : `${camera} (A: v1)`;
    const a = this.page.getByRole("img", { name, exact: true });
    await expect(a).toBeVisible();
    await expect
      .poll(() =>
        a.evaluate(
          (image, { view, ratio }) => {
            const first = image.parentElement!;
            const second = first.nextElementSibling!;
            const wrapper = first.parentElement!.parentElement!;
            const column = view === "overview" ? wrapper : wrapper.parentElement!;
            const { paddingLeft, paddingRight } = getComputedStyle(column);
            const available =
              column.clientWidth - parseFloat(paddingLeft) - parseFloat(paddingRight);
            const ap = first.getBoundingClientRect();
            const bp = second.getBoundingClientRect();
            return {
              // Half-width slots leave room for the inter-column gap.
              scaled: Math.abs((ap.width / available) * 100 - ratio) < 1,
              layout:
                Math.abs(ap.width - bp.width) > 1
                  ? "unequal"
                  : ap.bottom < bp.top && ap.left === bp.left
                    ? "stacked"
                    : ap.right < bp.left && ap.top === bp.top
                      ? "columns"
                      : "overlap",
              overflows: column.scrollWidth > column.clientWidth,
            };
          },
          { view, ratio },
        ),
      )
      .toEqual({ scaled: true, layout, overflows: false });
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

  async backToAll() {
    await this.page.getByRole("button", { name: "← All cameras" }).click();
  }

  async expectDetailChromeHidden() {
    await expect(this.page.getByRole("slider", { name: "Preview scale" })).toHaveCount(0);
    await expect(this.page.getByRole("button", { name: "Select", exact: true })).toHaveCount(0);
  }

  async expectNoSelection() {
    await expect(this.page.getByRole("checkbox", { name: /^Select / })).toHaveCount(0);
    await expect(this.page.getByRole("button", { name: /^Delete / })).toHaveCount(0);
    // Leaving select mode brings the Select button back.
    await expect(this.page.getByRole("button", { name: "Select", exact: true })).toBeVisible();
  }

  async startSelection() {
    await this.page.getByRole("button", { name: "Select", exact: true }).click();
    // While selecting, the toolbar shows only Cancel and Delete N.
    await expect(this.page.getByRole("button", { name: "Select", exact: true })).toHaveCount(0);
    await expect(this.page.getByRole("button", { name: "Cancel", exact: true })).toBeVisible();
  }

  async cancelSelection() {
    await this.page.getByRole("button", { name: "Cancel", exact: true }).click();
  }

  async chooseStill(name: string) {
    await this.page.getByRole("checkbox", { name, exact: true }).check();
  }

  // Clicks the checkbox itself: it must toggle exactly once, not once for
  // the checkbox and once for the card under it.
  async clickStillCheckbox(name: string) {
    await this.page.getByRole("checkbox", { name, exact: true }).click();
  }

  // Clicks a preview card's body (the image), not its checkbox: in select
  // mode that toggles the card's still.
  async clickStillBody(name: string) {
    await this.page.getByRole("img", { name, exact: true }).click();
  }

  async expectDeleteCount(count: number) {
    await expect(
      this.page.getByRole("button", { name: `Delete ${count}`, exact: true }),
    ).toBeVisible();
  }

  async expectNothingSelected() {
    await expect(this.page.getByRole("button", { name: "Delete 0", exact: true })).toBeDisabled();
  }

  // The detail view's back button is absent on the all-cameras overview.
  async expectOverviewShown() {
    await expect(this.page.getByRole("button", { name: "← All cameras" })).toHaveCount(0);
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
