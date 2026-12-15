import { expect, type Locator, type Page } from "@playwright/test";

// Page objects for the studio (`web/src/components/Studio.tsx`) and its
// director pane (`DirectorDrawer.tsx`), plus the phone's director view
// (`PhoneStudio.tsx`).

const DIRECTOR_KEYS = ["studio.director.maximized", "studio.active"];

// Opens the studio on the given board's director, once per page session so a
// reload keeps whatever the test changed.
async function primeStudio(page: Page, directorBoardId: number) {
  await page.addInitScript(
    ({ id, keys }) => {
      if (sessionStorage.getItem("__studio_test_init") === "1") return;
      sessionStorage.setItem("__studio_test_init", "1");
      localStorage.setItem("app.view", "studio");
      localStorage.setItem("studio.director.board", JSON.stringify(id));
      for (const k of keys) localStorage.removeItem(k);
    },
    { id: directorBoardId, keys: DIRECTOR_KEYS },
  );
}

export class StudioPage {
  readonly director: DirectorPane;
  readonly overview: Locator;

  constructor(readonly page: Page) {
    this.director = new DirectorPane(page);
    this.overview = page.getByRole("navigation", { name: "Overview" });
  }

  async goto(directorBoardId: number) {
    await primeStudio(this.page, directorBoardId);
    await this.page.goto("/");
    await expect(this.director.root).toBeVisible();
  }

  async reload() {
    await this.page.reload();
    await expect(this.director.root).toBeVisible();
  }
}

export class DirectorPane {
  readonly root: Locator;
  readonly terminal: Locator;
  readonly title: Locator;
  readonly maximizeButton: Locator;
  readonly restoreButton: Locator;

  constructor(readonly page: Page) {
    this.root = page.getByRole("complementary", { name: "Director" });
    this.terminal = this.root.locator('[data-terminal="true"]');
    this.title = this.root.getByText("Director", { exact: true });
    this.maximizeButton = this.root.getByRole("button", { name: "Maximize director pane" });
    this.restoreButton = this.root.getByRole("button", { name: "Restore director pane" });
  }

  question(slug: string): Locator {
    return this.root.getByRole("region", { name: "Needs you" }).getByText(slug);
  }

  async typeInTerminal(text: string) {
    await this.page.keyboard.type(text);
  }

  async focusTerminal() {
    await this.terminal.click();
    await expect(this.terminal).toBeFocused();
  }

  async toggleFullscreenByButton() {
    await (
      (await this.restoreButton.isVisible()) ? this.restoreButton : this.maximizeButton
    ).click();
  }

  async toggleFullscreenByKey() {
    await this.page.keyboard.press("Control+Shift+F");
  }

  async pressEscapeInTerminal() {
    await expect(this.terminal).toBeFocused();
    await this.page.keyboard.press("Escape");
  }

  // Escape from the pane's header, outside the terminal.
  async leaveFullscreenByEscape() {
    await this.title.click();
    await this.page.keyboard.press("Escape");
  }

  async expectFullscreen(on: boolean) {
    await expect(on ? this.restoreButton : this.maximizeButton).toBeVisible();
  }
}

export class PhoneDirector {
  readonly composer: Locator;
  readonly root: Locator;

  constructor(readonly page: Page) {
    this.composer = page.getByRole("textbox", { name: "Talk to the director" });
    this.root = page.locator("main");
  }

  async goto(directorBoardId: number) {
    await this.page.setViewportSize({ width: 390, height: 844 });
    await primeStudio(this.page, directorBoardId);
    await this.page.goto("/");
    await expect(this.composer).toBeVisible();
  }

  // Types the lines into the composer, Shift+Enter between them, with
  // between(i) run after line i (from 0) to interleave updates.
  async typeLines(lines: string[], between?: (i: number) => Promise<void>) {
    await this.composer.click();
    for (const [i, line] of lines.entries()) {
      if (i > 0) await this.page.keyboard.press("Shift+Enter");
      await this.page.keyboard.type(line);
      await between?.(i);
    }
  }

  async send() {
    await this.page.keyboard.press("Enter");
  }

  async expectMessage(text: string) {
    await expect(this.root.getByText(text)).toBeVisible();
  }

  // The composer shows its whole content, or caps at about half the screen
  // and scrolls inside, so every line can be reached.
  async expectComposerFits(maxFraction: number) {
    const viewport = this.page.viewportSize()!;
    await expect
      .poll(() =>
        this.composer.evaluate((el: HTMLTextAreaElement) => {
          const style = getComputedStyle(el);
          const fits = el.scrollHeight <= el.clientHeight + 1;
          return fits || style.overflowY === "auto" ? el.clientHeight : -1;
        }),
      )
      .toBeGreaterThan(viewport.height * maxFraction * 0.8);
    await expect
      .poll(() => this.composer.evaluate((el) => el.clientHeight))
      .toBeLessThanOrEqual(viewport.height * maxFraction);
  }

  // Scrolls the composer to its end and checks the last line is in view.
  async expectComposerReaches(lastLine: string) {
    await expect
      .poll(() =>
        this.composer.evaluate((el: HTMLTextAreaElement, last) => {
          el.scrollTop = el.scrollHeight;
          const atEnd = el.scrollTop + el.clientHeight >= el.scrollHeight - 1;
          return atEnd && el.value.endsWith(last);
        }, lastLine),
      )
      .toBe(true);
  }
}
