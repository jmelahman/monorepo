import { expect, type Locator, type Page } from "@playwright/test";

// The app-wide Settings modal, opened from the header.
export class AppSettingsPage {
  readonly dialog: Locator;
  readonly notifications: {
    enable: Locator;
    // The enable toggle plus one checkbox per notification kind.
    checkboxes: Locator;
    testButton: Locator;
  };

  readonly director: DirectorSection;
  readonly terminal: TerminalSection;
  readonly boards: BoardsSection;

  constructor(readonly page: Page) {
    const dialog = page.getByRole("dialog");
    this.dialog = dialog;
    this.notifications = {
      enable: dialog.getByRole("checkbox", { name: "Send notifications to this device" }),
      checkboxes: dialog.getByRole("group").getByRole("checkbox"),
      testButton: dialog.getByRole("button", { name: "send test notification" }),
    };
    this.director = new DirectorSection(page);
    this.terminal = new TerminalSection(page);
    this.boards = new BoardsSection(page);
  }

  // openFromStudio opens Settings from the Studio header that's already up.
  async openFromStudio() {
    await this.page.getByRole("button", { name: "Settings", exact: true }).click();
    await expect(this.dialog).toBeVisible();
  }

  async open() {
    await this.page.goto("/");
    // The studio header (and the phone's director header) carries it.
    await this.page.getByRole("button", { name: "Settings", exact: true }).click();
    await expect(this.dialog).toBeVisible();
  }

  async openTab(
    name:
      "director" | "general" | "boards" | "terminal" | "appearance" | "notifications" | "shortcuts",
  ) {
    await this.page.getByRole("dialog").getByRole("button", { name, exact: true }).click();
  }

  // The app is served with a web manifest and the service worker script the
  // browser needs to offer "install" and to receive pushes.
  async expectInstallable() {
    await expect(this.page.locator('link[rel="manifest"]')).toHaveAttribute(
      "href",
      "/manifest.webmanifest",
    );
    const manifest = await this.page.request.get("/manifest.webmanifest");
    expect(manifest.ok()).toBe(true);
    const body = await manifest.json();
    expect(body.display).toBe("standalone");
    for (const icon of body.icons) {
      expect((await this.page.request.get(icon.src)).ok(), icon.src).toBe(true);
    }
    const worker = await this.page.request.get("/sw.js");
    expect(worker.ok()).toBe(true);
    expect(worker.headers()["content-type"]).toContain("javascript");
  }

  async expectServiceWorkerActive() {
    await expect
      .poll(() =>
        this.page.evaluate(async () => {
          const reg = await navigator.serviceWorker.getRegistration();
          return reg?.active?.scriptURL ?? null;
        }),
      )
      .toMatch(/\/sw\.js$/);
  }
}

// Settings → Director.
export class DirectorSection {
  readonly root: Locator;
  readonly brief: BriefEditor;
  readonly attachCommand: Locator;

  constructor(readonly page: Page) {
    this.root = page.locator('[data-settings-section="director"]');
    this.brief = new BriefEditor(page);
    this.attachCommand = this.root.locator("[data-attach-command]");
  }

  // may is a "The director may" checkbox, such as "Land finished tickets" or
  // "Run the board on its own".
  may(label: string): Locator {
    return this.root.getByRole("group", { name: "The director may" }).getByLabel(label);
  }

  workersRunOn(label: string): Locator {
    return this.root.getByRole("button", { name: label, exact: true });
  }

  async openBrief() {
    await this.root.getByRole("button", { name: /^(Edit|Write)$/ }).click();
    await expect(this.brief.textarea).toBeVisible();
  }
}

// The brief editor that opens over Settings.
export class BriefEditor {
  readonly dialog: Locator;
  readonly textarea: Locator;

  constructor(readonly page: Page) {
    this.dialog = page.getByRole("dialog", { name: "Brief" });
    this.textarea = this.dialog.getByRole("textbox", { name: "Brief" });
  }

  async write(text: string) {
    await expect(this.textarea).toBeEnabled();
    await this.textarea.fill(text);
  }

  async save() {
    await this.dialog.getByRole("button", { name: "Save" }).click();
    await expect(this.dialog).toBeHidden();
  }
}

// Settings → Boards.
export class BoardsSection {
  readonly root: Locator;

  constructor(readonly page: Page) {
    this.root = page.locator('[data-settings-section="boards"]');
  }

  newBoardButton(): Locator {
    return this.root.getByRole("button", { name: "New board" });
  }

  archivedButton(boardName: string): Locator {
    return this.root.getByRole("button", { name: `Archived tickets for ${boardName}` });
  }

  settingsButton(boardName: string): Locator {
    return this.root.getByRole("button", { name: `Board settings for ${boardName}` });
  }
}

// Settings → Terminal.
export class TerminalSection {
  readonly root: Locator;
  readonly fontFamily: Locator;
  readonly fontSize: Locator;

  constructor(readonly page: Page) {
    this.root = page.locator('[data-settings-section="terminal"]');
    this.fontFamily = this.root.getByLabel("Font family");
    this.fontSize = this.root.getByLabel("Font size");
  }

  async setFontFamily(family: string) {
    await this.fontFamily.fill(family);
    await this.fontFamily.press("Enter");
  }

  // expectUIFont checks the UI chrome draws in the family's font stack.
  async expectUIFont(pattern: RegExp) {
    await expect
      .poll(() => this.page.evaluate(() => getComputedStyle(document.body).fontFamily))
      .toMatch(pattern);
  }
}
