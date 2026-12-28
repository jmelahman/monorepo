import { expect, type Locator, type Page } from "@playwright/test";

// Page objects for the studio (`web/src/components/Studio.tsx`), its top bar
// and director dock (`components/studio/`), plus the phone's director view
// (`PhoneStudio.tsx`).

const STUDIO_KEYS = [
  "studio.director.fullscreen",
  "studio.director.hidden",
  "studio.director.height",
  "studio.active",
  "studio.ticketSidebar.width",
];

// Opens the studio on the given board's director, once per page session so a
// reload keeps whatever the test changed. The studio picks its director like
// native (`pick_director_board`: the first repo-root board), so the board list
// is served with the given board's repo first; boards other specs left behind
// can't take the director.
async function primeStudio(page: Page, directorBoardId: number) {
  await page.route(/\/api\/boards$/, async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    const response = await route.fetch();
    const boards = (await response.json()) as { id: number; repo_path?: string }[];
    const repo = boards.find((b) => b.id === directorBoardId)?.repo_path;
    const mine = boards.filter((b) => b.id === directorBoardId || (repo && b.repo_path === repo));
    const rest = boards.filter((b) => !mine.includes(b));
    await route.fulfill({ response, json: [...mine, ...rest] });
  });
  await page.addInitScript(
    ({ keys }) => {
      if (sessionStorage.getItem("__studio_test_init") === "1") return;
      sessionStorage.setItem("__studio_test_init", "1");
      localStorage.setItem("app.view", "studio");
      for (const k of keys) localStorage.removeItem(k);
    },
    { keys: STUDIO_KEYS },
  );
}

export class StudioPage {
  readonly director: DirectorPane;
  readonly topBar: TopBar;
  readonly overview: Locator;
  readonly boardView: Locator;
  // Anything stacked above the Board columns region (the old web-only
  // header strip); native's board view is the columns alone.
  readonly boardHeader: Locator;
  readonly ticketSidebar: TicketSidebar;
  readonly ticketPane: TicketPane;
  readonly newTicketButton: Locator;
  readonly newTicketModal: NewTicketModal;

  constructor(readonly page: Page) {
    this.director = new DirectorPane(page);
    this.topBar = new TopBar(page);
    this.overview = page.getByRole("navigation", { name: "Overview" });
    this.boardView = page.getByRole("region", { name: "Board" });
    this.boardHeader = this.boardView.locator("xpath=preceding-sibling::*");
    this.ticketSidebar = new TicketSidebar(page);
    this.ticketPane = new TicketPane(page);
    this.newTicketModal = new NewTicketModal(page);
    this.newTicketButton = page.getByRole("button", { name: "New ticket", exact: true });
  }

  // showOnlyBoard hides every other board on the server from the page, for a
  // test of what Studio does with "the first board". Call it before goto.
  async showOnlyBoard(boardId: number) {
    await this.page.route("**/api/boards", async (route) => {
      if (route.request().method() !== "GET") return route.fallback();
      const response = await route.fetch();
      const boards = (await response.json()) as { id: number }[];
      await route.fulfill({ response, json: boards.filter((b) => b.id === boardId) });
    });
  }

  async goto(directorBoardId?: number) {
    if (directorBoardId != null) await primeStudio(this.page, directorBoardId);
    await this.page.goto("/");
    if (directorBoardId != null) await expect(this.director.root).toBeVisible();
  }

  async openNewTicketByKey() {
    await this.page.keyboard.press("n");
    await expect(this.newTicketModal.title).toBeFocused();
  }

  boardTicket(title: string) {
    return this.boardView.getByRole("button").filter({
      has: this.page.getByText(title, { exact: true }),
    });
  }

  boardColumnScroll(name: string) {
    return this.boardView.locator(`[data-board-column=${JSON.stringify(name)}] > :last-child`);
  }

  async expectMainView(view: "board" | "ticket") {
    if (view === "board") {
      await expect(this.boardView).toBeVisible();
      await expect(this.overview).toBeHidden();
    } else {
      await expect(this.boardView).toBeHidden();
      await expect(this.overview).toBeVisible();
    }
  }

  async toggleTicketSizeByKey() {
    await this.page.keyboard.press("Control+Shift+B");
  }

  overviewTicket(title: string) {
    // By its title attribute: the accessible name also carries the status flag.
    return this.overview.locator(`button[title=${JSON.stringify(title)}]`);
  }

  async expectBoardTicket(title: string, visible: boolean) {
    const ticket = this.boardView.getByText(title, { exact: true });
    if (visible) await expect(ticket).toBeVisible();
    else await expect(ticket).toBeHidden();
  }

  // reload waits for the dock or, when it's hidden, its folded bar.
  async reload() {
    await this.page.reload();
    await expect(this.director.root.or(this.director.folded)).toBeVisible();
  }
}

export class TicketPane {
  readonly root: Locator;
  readonly tabs: Locator;
  readonly header: Locator;
  readonly description: Locator;
  readonly startButton: Locator;
  // The Info tab's open question, and its confirmation once answered.
  readonly question: Locator;
  readonly answered: AnsweredCard;

  constructor(readonly page: Page) {
    this.root = page.locator("[data-session-view]");
    this.question = this.root.locator("[data-ticket-question]");
    this.answered = new AnsweredCard(page, this.root);
    this.tabs = this.root.getByRole("navigation", { name: "Ticket views" }).getByRole("button");
    this.header = this.root.locator(":scope > header");
    this.description = this.root.locator("[data-ticket-description]");
    this.startButton = this.root.getByRole("button", { name: "Start Session", exact: true });
  }

  async expectWidth(width: number) {
    await expect
      .poll(async () => Math.round((await this.root.boundingBox())?.width ?? 0))
      .toBe(width);
  }

  // Guards the web Ticket main view layout: the pane is a stretched flex
  // child of the Ticket section, so it fills all width beside the Overview
  // column instead of the narrower saved Board-sidebar width.
  async expectFillsTicketRegion() {
    const region = this.page.getByRole("region", { name: "Ticket" });
    await expect
      .poll(async () => {
        const [paneBox, regionBox] = await Promise.all([
          this.root.boundingBox(),
          region.boundingBox(),
        ]);
        return paneBox && regionBox ? Math.round(paneBox.width - regionBox.width) : null;
      })
      .toBe(0);
  }

  async expectHeaderControls(expandable: boolean) {
    const names = [expandable ? "Maximize ticket" : "Restore ticket", "Close ticket"];
    const buttons = this.header.getByRole("button");
    await expect(buttons).toHaveCount(names.length);
    for (const [i, name] of names.entries()) {
      await expect(buttons.nth(i)).toHaveAccessibleName(name);
    }
    await expect(this.header.getByRole("link")).toHaveCount(0);
  }

  async restore() {
    await this.header.getByRole("button", { name: "Restore ticket" }).click();
  }

  async close() {
    await this.header.getByRole("button", { name: "Close ticket" }).click();
  }

  async expectActiveTab(name: string) {
    await expect(
      this.tabs.and(this.root.getByRole("button", { name, exact: true })),
    ).toHaveAttribute("aria-current", "true");
  }

  async cycleTab(direction: "next" | "prev") {
    await this.page.keyboard.press(
      direction === "next" ? "Control+Alt+PageDown" : "Control+Alt+PageUp",
    );
  }

  async archiveByKey() {
    await this.page.keyboard.press("a");
  }
}

class NewTicketModal {
  readonly root: Locator;
  readonly title: Locator;
  readonly description: Locator;
  readonly submit: Locator;

  constructor(page: Page) {
    this.root = page.getByRole("dialog", { name: "New ticket" });
    this.title = this.root.getByRole("textbox", { name: "Title" });
    this.description = this.root.getByRole("textbox", { name: "Description" });
    this.submit = this.root.getByRole("button", { name: "Create", exact: true });
  }

  async expectFields() {
    await expect(this.title).toHaveAttribute("placeholder", "ticket title");
    await expect(this.description).toHaveAttribute("placeholder", "optional description");
    await expect(this.root.locator("input, select, textarea")).toHaveCount(2);
    await expect(this.submit).toBeDisabled();
    await this.title.fill("   ");
    await expect(this.submit).toBeDisabled();
  }

  async create(title: string, description?: string) {
    await this.title.fill(title);
    if (description !== undefined) {
      await this.description.fill(description);
    }
    await this.submit.click();
    await expect(this.root).toBeHidden();
  }
}

export class TicketSidebar {
  readonly root: Locator;
  readonly maximizeButton: Locator;
  readonly closeButton: Locator;

  constructor(readonly page: Page) {
    this.root = page.getByRole("complementary", { name: "Ticket sidebar" });
    this.maximizeButton = this.root.getByRole("button", { name: "Maximize ticket" });
    this.closeButton = this.root.getByRole("button", { name: "Close ticket" });
  }

  async expectOpen(ticketTitle: string) {
    await expect(this.root).toBeVisible();
    await expect(this.root).toContainText(ticketTitle);
  }

  async expectWidth(width: number) {
    await expect
      .poll(async () => Math.round((await this.root.boundingBox())?.width ?? 0))
      .toBe(width);
  }

  async expectWidthGreaterThan(width: number) {
    await expect
      .poll(async () => Math.round((await this.root.boundingBox())?.width ?? 0))
      .toBeGreaterThan(width);
  }

  async resizeBy(dx: number) {
    const handle = this.page.locator("[data-ticket-sidebar-divider]");
    const box = (await handle.boundingBox())!;
    const x = box.x + box.width / 2;
    const y = box.y + box.height / 2;
    await this.page.mouse.move(x, y);
    await this.page.mouse.down();
    await this.page.mouse.move(x + dx, y, { steps: 5 });
    await this.page.mouse.up();
  }

  async expectClosed() {
    await expect(this.root).toBeHidden();
  }

  async maximize() {
    await this.maximizeButton.click();
  }

  async close() {
    await this.closeButton.click();
  }

  async pressEscape() {
    await this.page.keyboard.press("Escape");
  }
}

export class TopBar {
  readonly root: Locator;
  readonly queueChip: Locator;
  // The popover the chip opens, and the stall reason in it that links to the
  // stalled worker's ticket.
  readonly agentStatus: Locator;
  readonly stallLink: Locator;
  readonly filtersButton: Locator;
  readonly projectFilter: Locator;

  constructor(readonly page: Page) {
    this.root = page.getByRole("banner");
    this.queueChip = this.root.locator("[data-queue-state]");
    this.agentStatus = this.root.getByRole("dialog", { name: "Agent status and usage" });
    this.stallLink = this.agentStatus.getByRole("region", { name: "Queue" }).getByRole("button");
    this.filtersButton = this.root.getByRole("button", { name: /^Filters/ });
    this.projectFilter = this.root.getByRole("combobox", { name: "Project" });
  }

  // selectProject picks a project in the Filters popover, then closes it.
  async selectProject(value: string) {
    await this.filtersButton.click();
    await this.projectFilter.selectOption(value);
    await this.page.keyboard.press("Escape");
    await expect(this.projectFilter).toBeHidden();
  }

  async expectPage(label: string) {
    await expect(this.root.getByRole("button", { name: label, exact: true })).toHaveAttribute(
      "aria-current",
      "true",
    );
  }

  async expectQueue(state: "running" | "stalled" | "idle", label: string) {
    await expect(this.queueChip).toHaveAttribute("data-queue-state", state);
    await expect(this.queueChip).toHaveText(label);
  }
}

export class DirectorPane {
  readonly root: Locator;
  readonly terminal: Locator;
  readonly title: Locator;
  readonly directorTab: Locator;
  readonly terminalTab: Locator;
  readonly driverChip: Locator;
  readonly driverMenu: Locator;
  readonly directorBoardSelect: Locator;
  readonly waitingOnYou: Locator;
  readonly answered: AnsweredCard;
  readonly startButton: Locator;
  readonly fullscreenButton: Locator;
  readonly hideButton: Locator;
  readonly divider: Locator;
  // folded is the thin bar the dock becomes when hidden.
  readonly folded: Locator;

  constructor(readonly page: Page) {
    this.root = page.getByRole("complementary", { name: "Director" });
    this.terminal = this.root.locator('[data-terminal="true"]');
    this.title = this.root.getByText("Director", { exact: true });
    this.directorTab = this.root.getByRole("tab", { name: "Director" });
    this.terminalTab = this.root.getByRole("tab", { name: "Terminal" });
    this.driverChip = this.root.getByRole("button", { name: /▾$/ });
    this.driverMenu = this.root.getByRole("dialog", { name: "Director controls" });
    this.directorBoardSelect = this.driverMenu.getByRole("combobox", { name: "Director board" });
    this.waitingOnYou = this.root.getByRole("region", { name: "Waiting on you" });
    this.answered = new AnsweredCard(page, this.root);
    this.startButton = this.root.getByRole("button", { name: /^Start Director$/ });
    this.fullscreenButton = this.root.getByRole("button", { name: /^(Fullscreen|Restore)$/ });
    this.hideButton = this.root.getByRole("button", { name: "Hide" });
    this.divider = this.root.locator("[data-dock-divider]");
    this.folded = page.getByRole("button", { name: "Show the director" });
  }

  question(slug: string): Locator {
    return this.waitingOnYou.getByText(slug);
  }

  textAnswer(slug: string): Locator {
    return this.waitingOnYou.getByRole("textbox", { name: `Answer: ${slug}` });
  }

  // The inbox card asking the given question.
  card(question: string): Locator {
    return this.waitingOnYou.locator("[data-question-card]").filter({ hasText: question });
  }

  async typeInTerminal(text: string) {
    await this.page.keyboard.type(text);
  }

  async focusTerminal() {
    await this.terminal.click();
    await expect(this.terminal).toBeFocused();
  }

  async openTerminalTab() {
    await this.terminalTab.click();
  }

  async openDirectorTab() {
    await this.directorTab.click();
  }

  async toggleFullscreenByButton() {
    await this.fullscreenButton.click();
  }

  async hideByButton() {
    await this.hideButton.click();
  }

  async toggleHiddenByKey() {
    await this.page.keyboard.press("Control+Shift+D");
  }

  async expectHidden(hidden: boolean) {
    await expect(hidden ? this.folded : this.root).toBeVisible();
    await expect(hidden ? this.root : this.folded).toBeHidden();
  }

  // dragDividerBy moves the divider dy pixels (negative is up, a taller dock).
  async dragDividerBy(dy: number) {
    const box = (await this.divider.boundingBox())!;
    const x = box.x + box.width / 2;
    const y = box.y + box.height / 2;
    await this.page.mouse.move(x, y);
    await this.page.mouse.down();
    await this.page.mouse.move(x, y + dy / 2);
    await this.page.mouse.move(x, y + dy);
    await this.page.mouse.up();
  }

  async height(): Promise<number> {
    return Math.round((await this.root.boundingBox())?.height ?? 0);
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
    await expect(this.fullscreenButton).toHaveAttribute("aria-pressed", String(on));
    await expect(this.fullscreenButton).toHaveAccessibleName(on ? "Restore" : "Fullscreen");
  }
}

// A confirmed answer: what was asked, what was said, and the way onward.
export class AnsweredCard {
  readonly root: Locator;
  readonly next: Locator;

  constructor(page: Page, within?: Locator) {
    this.root = (within ?? page).locator("[data-answered-card]");
    this.next = this.root.getByRole("button", { name: /^(Next question|Done)$/ });
  }
}

export class PhoneDirector {
  readonly composer: Locator;
  readonly root: Locator;
  readonly answered: AnsweredCard;
  readonly later: Locator;
  readonly other: Locator;
  readonly showPutOff: Locator;

  constructor(readonly page: Page) {
    this.answered = new AnsweredCard(page);
    this.later = page.getByRole("button", { name: "Later", exact: true });
    this.other = page.getByRole("button", { name: "Other…" });
    this.showPutOff = page.getByRole("button", { name: "Show", exact: true });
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

  option(name: string): Locator {
    return this.root.getByRole("button", { name, exact: true });
  }

  answerField(slug: string): Locator {
    return this.root.getByRole("textbox", { name: `Answer: ${slug}` });
  }

  async answer(slug: string, text: string) {
    await this.answerField(slug).fill(text);
    await this.root.getByRole("button", { name: "Answer", exact: true }).click();
  }

  ticketLink(title: string): Locator {
    return this.root.getByRole("button", { name: title, exact: true });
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
