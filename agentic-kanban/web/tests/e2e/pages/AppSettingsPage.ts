import { expect, type Locator, type Page } from "@playwright/test";

// The app-wide Settings modal, opened from the header.
export class AppSettingsPage {
  readonly dialog: Locator;
  // The tab strip: web's WORKERS and INSIGHTS and native's DIRECTOR / TERMINAL / APPEARANCE / SHORTCUTS.
  readonly tabs: Locator;
  // Native's Settings has no server-version footer; neither does web's.
  readonly footer: Locator;

  readonly director: DirectorSection;
  readonly workers: WorkersSection;
  readonly insights: InsightsSection;
  readonly terminal: TerminalSection;
  readonly appearance: AppearanceSection;
  readonly shortcuts: ShortcutsSection;

  constructor(readonly page: Page) {
    const dialog = page.getByRole("dialog");
    this.dialog = dialog;
    this.tabs = dialog.locator("[data-settings-tabs] > button");
    this.footer = dialog.locator("footer");
    this.director = new DirectorSection(page);
    this.workers = new WorkersSection(page);
    this.insights = new InsightsSection(page);
    this.terminal = new TerminalSection(page);
    this.appearance = new AppearanceSection(page);
    this.shortcuts = new ShortcutsSection(page);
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
    name: "director" | "workers" | "insights" | "terminal" | "appearance" | "shortcuts",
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
  // Web-only extras native's Director page doesn't have; both are gone.
  readonly autocompact: Locator;
  readonly attachFromShell: Locator;

  constructor(readonly page: Page) {
    this.root = page.locator('[data-settings-section="director"]');
    this.brief = new BriefEditor(page);
    this.autocompact = this.root.getByText("Context limit (auto-compact)");
    this.attachFromShell = this.root.getByText("Attach from a shell");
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

// Settings → Workers: the limits counted across all boards.
export class WorkersSection {
  readonly root: Locator;

  constructor(readonly page: Page) {
    this.root = page.locator('[data-settings-section="workers"]');
  }

  // limit is one field, such as "All workers" or a harness's name.
  limit(label: string): Locator {
    return this.root.getByLabel(label, { exact: true });
  }

  async setLimit(label: string, value: string) {
    await this.limit(label).fill(value);
    await this.limit(label).press("Enter");
  }
}

// Settings → Insights: the targets of the five numbers.
export class InsightsSection {
  readonly root: Locator;
  readonly fillIn: Locator;

  constructor(readonly page: Page) {
    this.root = page.locator('[data-settings-section="insights"]');
    this.fillIn = this.root.getByRole("button", { name: "Fill in from the last 7 days" });
  }

  target(label: string): Locator {
    return this.root.getByLabel(label, { exact: true });
  }

  async setTarget(label: string, value: string) {
    await this.target(label).fill(value);
    await this.target(label).press("Enter");
  }
}

// Settings → Terminal.
export class TerminalSection {
  readonly root: Locator;
  readonly fontFamily: Locator;
  readonly fontSize: Locator;
  readonly useBackground: Locator;
  // Native has no custom background picker; neither does web.
  readonly backgroundColor: Locator;

  constructor(readonly page: Page) {
    this.root = page.locator('[data-settings-section="terminal"]');
    this.fontFamily = this.root.getByLabel("Font family");
    this.fontSize = this.root.getByLabel("Font size");
    this.useBackground = this.root.getByLabel("Use the terminal's background");
    this.backgroundColor = this.root.getByLabel("Background color");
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

// Settings → Appearance: native's dark-only page, one row of accent presets.
export class AppearanceSection {
  readonly root: Locator;
  readonly swatches: Locator;
  readonly accentName: Locator;
  // Theme mode and contrast controls native doesn't have.
  readonly themeMode: Locator;
  readonly highContrast: Locator;

  constructor(readonly page: Page) {
    this.root = page.locator('[data-settings-section="appearance"]');
    this.swatches = this.root.locator("[data-accent-swatch]");
    this.accentName = this.root.locator("span.font-mono");
    this.themeMode = page.getByRole("dialog").getByRole("radiogroup");
    this.highContrast = page.getByRole("dialog").getByLabel("High contrast");
  }

  async pick(label: string) {
    await this.root.getByRole("button", { name: label, exact: true }).click();
  }

  // expectAccent checks the page draws with the preset: <html data-accent>.
  async expectAccent(key: string) {
    await expect(this.page.locator("html")).toHaveAttribute("data-accent", key);
  }
}

// Settings → Shortcuts: native's read-only table.
export class ShortcutsSection {
  readonly root: Locator;
  readonly rows: Locator;
  readonly groups: Locator;

  constructor(readonly page: Page) {
    this.root = page.locator('[data-settings-section="shortcuts"]');
    this.rows = this.root.locator("[data-shortcut]");
    this.groups = this.root.locator("h3");
  }

  binding(id: string): Locator {
    return this.root.locator(`[data-shortcut="${id}"] kbd`);
  }
}
