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

  async expectScaleColumns(step: number, columns: number) {
    await this.chooseScale(step);
    const label = `${columns} ${columns === 1 ? "column" : "columns"}`;
    await expect(this.page.getByRole("slider", { name: "Preview scale" })).toHaveAttribute(
      "aria-valuetext",
      label,
    );
  }

  async expectPairLayout(
    camera: string,
    layout: "columns" | "stacked",
    view: "overview" | "compare",
  ) {
    const name = view === "overview" ? `${camera} (v1)` : `${camera} (A: v1)`;
    const a = this.page.getByRole("img", { name, exact: true });
    await expect(a).toBeVisible();
    await expect
      .poll(() =>
        a.evaluate((image) => {
          const first = image.parentElement!;
          const second = first.nextElementSibling!;
          const ap = first.getBoundingClientRect();
          const bp = second.getBoundingClientRect();
          return {
            layout:
              Math.abs(ap.width - bp.width) > 1
                ? "unequal"
                : ap.bottom <= bp.top + 1
                  ? "stacked"
                  : ap.right <= bp.left + 1
                    ? "columns"
                    : "overlap",
            overflows: document.documentElement.scrollWidth > document.documentElement.clientWidth,
          };
        }),
      )
      .toEqual({ layout, overflows: false });
  }

  async expectGridColumns(count: number) {
    const grid = this.page.getByRole("list", { name: "Camera cards" });
    await expect
      .poll(() =>
        grid.evaluate((el) => {
          const cards = Array.from(el.children, (li) => li.getBoundingClientRect());
          if (cards.length === 0) return 0;
          return cards.filter((r) => Math.abs(r.top - cards[0].top) < 2).length;
        }),
      )
      .toBe(count);
  }

  async cardWidth(camera: string) {
    return this.page
      .locator('[aria-label="Camera cards"] > li')
      .filter({ hasText: camera })
      .first()
      .evaluate((li) => li.getBoundingClientRect().width);
  }

  // Every overview card wraps its still without adding a fixed-ratio box
  // around it: the rendered image keeps its natural aspect and the card's
  // height is exactly its header plus image plus padding and gap.
  async expectCardFitsContent(camera: string) {
    const card = this.page
      .locator('[aria-label="Camera cards"] > li')
      .filter({ hasText: camera })
      .first();
    await expect(card).toBeVisible();
    await expect
      .poll(() =>
        card.evaluate((li) => {
          const img = li.querySelector("img")!;
          const inner = li.firstElementChild as HTMLElement;
          const r = img.getBoundingClientRect();
          const innerRect = inner.getBoundingClientRect();
          const cs = getComputedStyle(inner);
          const kids = Array.from(inner.children).filter(
            (el): el is HTMLElement =>
              el instanceof HTMLElement && getComputedStyle(el).display !== "none",
          );
          const content =
            (parseFloat(cs.borderTopWidth) || 0) +
            (parseFloat(cs.borderBottomWidth) || 0) +
            (parseFloat(cs.paddingTop) || 0) +
            (parseFloat(cs.paddingBottom) || 0) +
            (parseFloat(cs.rowGap) || 0) * Math.max(0, kids.length - 1) +
            kids.reduce((sum, el) => sum + el.getBoundingClientRect().height, 0);
          const natural = img.naturalWidth / img.naturalHeight;
          return {
            ratioOk: r.height > 0 && Math.abs(r.width / r.height - natural) < 0.03,
            noExtraHeight: Math.abs(innerRect.height - content) < 2,
            notStretched: Math.abs(li.getBoundingClientRect().height - innerRect.height) < 2,
          };
        }),
      )
      .toEqual({ ratioOk: true, noExtraHeight: true, notStretched: true });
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

  async expectSingleFitted(camera: string) {
    const image = this.page.getByRole("img", { name: `${camera} (solo)`, exact: true });
    await expect(image).toHaveCount(1);
    await expect(image).toBeVisible();
    await expect
      .poll(() =>
        image.evaluate((img) => {
          const box = img.parentElement!;
          const host = box.parentElement!;
          const column = host.parentElement!;
          const meta = host.nextElementSibling as HTMLElement;
          const br = box.getBoundingClientRect();
          const natural = img.naturalWidth / img.naturalHeight;
          const metaRect = meta.getBoundingClientRect();
          return {
            ratioOk: br.height > 0 && Math.abs(br.width / br.height - natural) < 0.03,
            notFullWidth: br.width < column.clientWidth - 2,
            fitsViewport: br.bottom <= window.innerHeight + 1,
            metaBelowImage: metaRect.top >= br.bottom - 1,
            metaInViewport: metaRect.bottom <= window.innerHeight + 1,
            noVerticalScroll: column.scrollHeight <= column.clientHeight + 1,
            noHorizontalScroll: column.scrollWidth <= column.clientWidth + 1,
          };
        }),
      )
      .toEqual({
        ratioOk: true,
        notFullWidth: true,
        fitsViewport: true,
        metaBelowImage: true,
        metaInViewport: true,
        noVerticalScroll: true,
        noHorizontalScroll: true,
      });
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
