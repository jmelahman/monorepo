import { test as base, expect } from "@playwright/test";
import { mkdir, rm, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { api, type Board } from "./fixtures/api";
import { createDirectorRepo, standInDirector } from "./fixtures/director";
import { git } from "./fixtures/repo";
import { mountRootFromConfig, test as seedTest } from "./fixtures/seed";
import { StudioPage } from "./pages/StudioPage";

// Board view: merges columns by name across visible project boards in
// native's order, obeys the top-bar project filter, and docks a clicked card
// in the ticket sidebar over the board (with Expand for the full Ticket view).

type MultiProjectFixture = {
  repo: string;
  director: Board;
  alpha: Board;
  beta: Board;
};

const test = base.extend<{ projects: MultiProjectFixture }>({
  projects: async ({}, use, testInfo) => {
    const repo = await createDirectorRepo(mountRootFromConfig(testInfo));
    await mkdir(join(repo, "alpha", ".board", "tickets"), { recursive: true });
    await mkdir(join(repo, "beta", ".board", "tickets"), { recursive: true });
    await writeFile(
      join(repo, "alpha", ".board", "board.json"),
      JSON.stringify({ version: 1, name: "alpha", columns: ["Backlog", "Doing", "Done"] }),
    );
    await writeFile(
      join(repo, "beta", ".board", "board.json"),
      JSON.stringify({ version: 1, name: "beta", columns: ["Ready", "doing", "Review", "Done"] }),
    );
    await writeFile(join(repo, "alpha", "README.md"), "# alpha\n");
    await writeFile(join(repo, "beta", "README.md"), "# beta\n");
    git(repo, "add", ".");
    git(
      repo,
      "-c",
      "user.name=E2E",
      "-c",
      "user.email=e2e@example.com",
      "commit",
      "--no-verify",
      "-m",
      "initial",
    );

    const suffix = `${Date.now()}-${testInfo.workerIndex}`;
    const director = await api.createBoard({
      name: `e2e-studio-board-${suffix}`,
      repo_path: repo,
    });
    const alpha = await api.createBoard({
      name: `alpha-${suffix}`,
      repo_path: repo,
      project_dir: "alpha",
    });
    const beta = await api.createBoard({
      name: `beta-${suffix}`,
      repo_path: repo,
      project_dir: "beta",
    });

    // File sync replaces a new board's default columns with board.json's, which
    // changes their ids.
    const columnsOf = async (id: number) => (await api.boardState(id)).columns.map((c) => c.name);
    await expect.poll(() => columnsOf(alpha.id)).toEqual(["Backlog", "Doing", "Done"]);
    await expect.poll(() => columnsOf(beta.id)).toEqual(["Ready", "doing", "Review", "Done"]);

    const alphaState = await api.boardState(alpha.id);
    const betaState = await api.boardState(beta.id);
    const colId = (cols: { id: number; name: string }[], name: string) =>
      cols.find((c) => c.name.toLowerCase() === name.toLowerCase())!.id;

    await api.createTicket(alpha.id, {
      title: "Alpha backlog item",
      column_id: colId(alphaState.columns, "Backlog"),
    });
    await api.createTicket(alpha.id, {
      title: "Alpha active work",
      column_id: colId(alphaState.columns, "Doing"),
    });
    await api.createTicket(beta.id, {
      title: "Beta active work",
      column_id: colId(betaState.columns, "doing"),
    });
    await api.createTicket(beta.id, {
      title: "Beta review item",
      column_id: colId(betaState.columns, "Review"),
    });

    await use({ repo, director, alpha, beta });

    await api.deleteBoard(beta.id).catch(() => {});
    await api.deleteBoard(alpha.id).catch(() => {});
    await api.deleteBoard(director.id).catch(() => {});
    await rm(repo, { recursive: true, force: true }).catch(() => {});
  },
});

test.describe("Studio board view", () => {
  test("merges columns across projects, filters by project, and docks clicked cards in the ticket sidebar", async ({
    page,
    projects: { director, alpha, beta },
  }, testInfo) => {
    await standInDirector(page, director.id);
    const studio = new StudioPage(page);
    await studio.goto(director.id);

    await studio.expectMainView("board");
    await expect(studio.boardView).toBeVisible();
    // Like native, the board has no header strip or New ticket button.
    await expect(studio.boardHeader).toHaveCount(0);
    await expect(studio.newTicketButton).toBeHidden();

    // Columns appear in native order, merged across alpha and beta (Doing + doing merged).
    const columnNames = studio.boardView.locator("[data-board-column]");
    await expect(columnNames).toHaveCount(5);
    await expect(columnNames.nth(0)).toHaveAttribute("data-board-column", "Backlog");
    await expect(columnNames.nth(1)).toHaveAttribute("data-board-column", "Ready");
    await expect(columnNames.nth(2)).toHaveAttribute("data-board-column", "Doing");
    await expect(columnNames.nth(3)).toHaveAttribute("data-board-column", "Review");
    await expect(columnNames.nth(4)).toHaveAttribute("data-board-column", "Done");

    // Doing merges both projects' cards and labels each with its project.
    const doing = studio.boardView.locator('[data-board-column="Doing"]');
    const alphaCard = doing.locator('[data-ticket-card="true"]', {
      hasText: "Alpha active work",
    });
    const betaCard = doing.locator('[data-ticket-card="true"]', {
      hasText: "Beta active work",
    });
    await expect(alphaCard).toBeVisible();
    await expect(betaCard).toBeVisible();
    await expect(alphaCard.locator("[data-card-project]")).toHaveText("alpha");
    await expect(betaCard.locator("[data-card-project]")).toHaveText("beta");

    // The bottom row is the project and, in the bottom-right corner, the agent's
    // state. The reporter is left to the Info tab.
    const reviewCard = studio.boardView.locator('[data-ticket-card="true"]', {
      hasText: "Beta review item",
    });
    const state = reviewCard.locator("[data-card-progress]");
    await expect(state).toHaveText("ready for review");
    await expect(reviewCard).not.toContainText("by user");
    const corner = async () => {
      const card = (await reviewCard.boundingBox())!;
      const chip = (await state.boundingBox())!;
      return {
        right: card.x + card.width - (chip.x + chip.width),
        bottom: card.y + card.height - (chip.y + chip.height),
      };
    };
    // The card's padding and border: 12+1 across, 10+1 down.
    const inCorner = async () => {
      const gap = await corner();
      expect(gap.right).toBeCloseTo(13, 0);
      expect(gap.bottom).toBeGreaterThan(9);
      expect(gap.bottom).toBeLessThan(15);
    };
    await inCorner();
    // With one project the card has no project name; the state stays put.
    await studio.topBar.selectProject(String(beta.id));
    await expect(reviewCard.locator("[data-card-project]")).toHaveCount(0);
    await inCorner();
    await studio.topBar.selectProject("all");

    // Filtering to one project hides the other project's cards and drops the redundant project tag.
    await studio.topBar.selectProject(String(alpha.id));
    await expect(alphaCard).toBeVisible();
    await expect(betaCard).toBeHidden();
    await expect(alphaCard.locator("[data-card-project]")).toHaveCount(0);

    // Restoring All projects brings beta back.
    await studio.topBar.selectProject("all");
    await expect(betaCard).toBeVisible();

    const still = async (name: string) => {
      const path = testInfo.outputPath(`web-${name}.png`);
      await page.screenshot({ path });
      await testInfo.attach(name, { path, contentType: "image/png" });
    };
    await still("board");

    // Clicking a card docks its ticket in the sidebar without leaving the board.
    await betaCard.click();
    await studio.expectMainView("board");
    await studio.ticketSidebar.expectOpen("Beta active work");
    await studio.ticketPane.expectHeaderControls(true);
    await expect(studio.boardView).toBeVisible();

    // Clicking another card swaps the sidebar's ticket.
    await alphaCard.click();
    await studio.ticketSidebar.expectOpen("Alpha active work");
    await still("sidebar");

    // Maximize opens the full-width TICKET view with the same ticket.
    await studio.ticketSidebar.maximize();
    await studio.expectMainView("ticket");
    await expect(studio.overview).toBeVisible();
    await expect(studio.ticketPane.root).toContainText("Alpha active work");
    await studio.ticketPane.expectHeaderControls(false);
    await still("maximized");
    await studio.ticketPane.close();
    await studio.expectMainView("board");
    await studio.ticketSidebar.expectClosed();
  });

  test("restores the board scroll and sidebar width after maximizing", async ({
    page,
    projects: { director, alpha },
  }) => {
    await standInDirector(page, director.id);
    const state = await api.boardState(alpha.id);
    const doing = state.columns.find(({ name }) => name === "Doing")!;
    for (let i = 1; i <= 20; i++) {
      await api.createTicket(alpha.id, { title: `Long column ticket ${i}`, column_id: doing.id });
    }
    const studio = new StudioPage(page);
    await studio.goto(director.id);
    // A narrow remembered Board sidebar: the Ticket view must ignore it and
    // fill everything beside the Overview column, while Board keeps using it.
    await page.evaluate(() => localStorage.setItem("studio.ticketSidebar.width", "400"));
    await studio.reload();

    await studio.expectMainView("board");
    const card = studio.boardView.locator('[data-ticket-card="true"]', {
      hasText: "Alpha active work",
    });
    await card.click();
    await studio.ticketSidebar.expectOpen("Alpha active work");
    await studio.ticketSidebar.expectWidth(400);

    // The Board sidebar still resizes by dragging its handle.
    await studio.ticketSidebar.resizeBy(-80);
    await studio.ticketSidebar.expectWidthGreaterThan(400);

    const scroll = studio.boardColumnScroll("Doing");
    await expect(studio.boardTicket("Long column ticket 20")).toBeAttached();
    await scroll.evaluate((column) => (column.scrollTop = 220));
    await expect.poll(() => scroll.evaluate((column) => column.scrollTop)).toBe(220);
    const updated = await api.createTicket(alpha.id, {
      title: "Ticket added during live update",
      column_id: doing.id,
    });
    await expect(studio.boardTicket(updated.title)).toBeAttached();
    await expect.poll(() => scroll.evaluate((column) => column.scrollTop)).toBe(220);

    await studio.ticketSidebar.maximize();
    await studio.expectMainView("ticket");
    await expect(studio.overview).toBeVisible();
    await studio.ticketPane.expectFillsTicketRegion();
    await studio.ticketPane.expectWidth(
      page.viewportSize()!.width - (await studio.overview.boundingBox())!.width,
    );
    await expect
      .poll(async () => Math.round((await studio.ticketPane.root.boundingBox())?.width ?? 0))
      .toBeGreaterThan(400);

    // Restore returns to the board at the resized sidebar width.
    await studio.ticketPane.restore();
    await studio.expectMainView("board");
    await expect.poll(() => scroll.evaluate((column) => column.scrollTop)).toBe(220);
    await studio.ticketSidebar.expectOpen("Alpha active work");
    await studio.ticketSidebar.expectWidthGreaterThan(400);
  });

  test("N creates in the selected project, and A archives the open ticket", async ({
    page,
    projects: { director, alpha },
  }) => {
    await standInDirector(page, director.id);
    const studio = new StudioPage(page);
    await studio.goto(director.id);
    await expect(studio.boardView).toBeVisible();
    await expect(studio.newTicketButton).toBeHidden();
    await studio.topBar.selectProject(String(alpha.id));

    await studio.openNewTicketByKey();
    await studio.newTicketModal.expectFields();
    const title = "Create in the selected project";
    await studio.newTicketModal.create(`  ${title}  `);
    await expect(studio.ticketPane.root).toContainText(title);
    const state = await api.boardState(alpha.id);
    const backlog = state.columns.find((column) => column.name === "Backlog");
    expect(state.tickets).toContainEqual(
      expect.objectContaining({
        title,
        column_id: backlog!.id,
      }),
    );

    await studio.ticketSidebar.expectOpen(title);
    await studio.expectBoardTicket(title, true);
    await studio.ticketPane.archiveByKey();
    await studio.ticketSidebar.expectClosed();
    await studio.expectBoardTicket(title, false);
  });

  test("creates a ticket with a description and starts it explicitly", async ({
    page,
    projects: { director },
  }, testInfo) => {
    await standInDirector(page, director.id);

    const sessionCreates: string[] = [];
    const sessionStarts: string[] = [];
    let createdTicketId = 0;
    let mockSession: Record<string, unknown> | null = null;
    await page.route(`**/api/boards/${director.id}/state`, async (route) => {
      const response = await route.fetch();
      if (!mockSession) return route.fulfill({ response });
      const data = (await response.json()) as { sessions: unknown[] };
      data.sessions = [...data.sessions, mockSession];
      await route.fulfill({ json: data });
    });
    await page.route(`**/api/boards/${director.id}/tickets`, async (route) => {
      if (route.request().method() !== "POST") return route.fallback();
      const response = await route.fetch();
      const ticket = (await response.json()) as { id: number };
      createdTicketId = ticket.id;
      await route.fulfill({ response });
    });
    await page.route("**/api/tickets/*/session", async (route) => {
      if (route.request().method() !== "POST") return route.fallback();
      sessionCreates.push(route.request().url());
      mockSession = {
        id: 941,
        ticket_id: createdTicketId,
        worktree_path: "/tmp/wt/visible-controls",
        branch_name: "kanban/visible-controls",
        status: "stopped",
        harness: "claude",
      };
      return route.fulfill({ json: mockSession });
    });
    await page.route("**/api/sessions/941/agent-start", (route) => route.fulfill({ status: 204 }));
    await page.route("**/api/sessions/941/start", async (route) => {
      if (route.request().method() !== "POST") return route.fallback();
      sessionStarts.push(route.request().url());
      mockSession = {
        id: 941,
        ticket_id: createdTicketId,
        worktree_path: "/tmp/wt/visible-controls",
        branch_name: "kanban/visible-controls",
        status: "idle",
        activity: "",
        harness: "claude",
      };
      return route.fulfill({ json: mockSession });
    });
    await page.route("**/api/sessions/941/worker-models", (route) =>
      route.fulfill({
        json: {
          harness: "claude",
          requested_model: "claude-sonnet-5-5",
          observed_models: ["claude-sonnet-5-5"],
        },
      }),
    );
    await page.route("**/api/sessions/941/diff", (route) =>
      route.fulfill({ json: { base: "master", patch: "" } }),
    );
    await page.routeWebSocket(/\/ws\/sessions\/941\/pty/, (ws) => {
      ws.send("worker ready\r\n");
    });

    const studio = new StudioPage(page);
    await studio.goto(director.id);
    await studio.expectMainView("board");

    // 1. Open New ticket with N.
    await studio.openNewTicketByKey();
    const title = "Visible create and start";
    const description = "Add a clear button and description field.\nThen start from Info.";
    await studio.newTicketModal.title.fill(title);
    await studio.newTicketModal.description.fill(description);
    const modalShot = testInfo.outputPath("web-new-ticket-modal.png");
    await page.screenshot({ path: modalShot });
    await testInfo.attach("web-new-ticket-modal", { path: modalShot, contentType: "image/png" });

    // 2. Submit using the visible Create button.
    await studio.newTicketModal.submit.click();
    await expect(studio.newTicketModal.root).toBeHidden();

    // 3. Ticket opens on Info with description and visible Start Session button.
    await studio.ticketPane.expectActiveTab("Info");
    await expect(studio.ticketPane.description).toHaveText(description);
    await expect(studio.ticketPane.startButton).toBeVisible();
    expect(sessionCreates).toEqual([]);
    expect(sessionStarts).toEqual([]);

    const state = await api.boardState(director.id);
    expect(state.tickets).toContainEqual(
      expect.objectContaining({
        id: createdTicketId,
        title,
        body: description,
      }),
    );

    const infoShot = testInfo.outputPath("web-ticket-info-start.png");
    await page.screenshot({ path: infoShot });
    await testInfo.attach("web-ticket-info-start", { path: infoShot, contentType: "image/png" });

    // 4. Start directly from the Info tab using its visible Start Session button.
    await studio.ticketPane.startButton.click();
    await studio.ticketPane.expectActiveTab("Agent");
    await expect.poll(() => sessionCreates.length).toBe(1);
    await expect.poll(() => sessionStarts.length).toBe(1);
    await expect(
      studio.ticketPane.root.getByText(/claude · Requested: claude-sonnet-5-5/),
    ).toBeVisible();
    await expect(studio.ticketPane.root.locator('[data-terminal="true"]')).toBeVisible();

    const startedShot = testInfo.outputPath("web-ticket-started-agent.png");
    await page.screenshot({ path: startedShot });
    await testInfo.attach("web-ticket-started-agent", {
      path: startedShot,
      contentType: "image/png",
    });
  });

  test("N creates on the director board when all projects are selected", async ({
    page,
    projects: { director },
  }) => {
    await standInDirector(page, director.id);
    const studio = new StudioPage(page);
    await studio.goto(director.id);
    await studio.topBar.selectProject("all");

    const title = "Create on the director board";
    await studio.openNewTicketByKey();
    await studio.newTicketModal.create(title);
    await studio.ticketSidebar.expectOpen(title);
    const state = await api.boardState(director.id);
    expect(state.tickets).toContainEqual(
      expect.objectContaining({
        title,
        column_id: state.columns.find((column) => column.name === "Backlog")!.id,
      }),
    );
  });

  test("closes the ticket sidebar with Close and Escape, but not from a terminal or fullscreen Escape", async ({
    page,
    projects: { director },
  }) => {
    await standInDirector(page, director.id);
    const studio = new StudioPage(page);
    await studio.goto(director.id);
    await studio.expectMainView("board");

    const doing = studio.boardView.locator('[data-board-column="Doing"]');
    const card = doing.locator('[data-ticket-card="true"]', { hasText: "Alpha active work" });

    // Close button closes the sidebar.
    await card.click();
    await studio.ticketSidebar.expectOpen("Alpha active work");
    await studio.ticketSidebar.close();
    await studio.ticketSidebar.expectClosed();

    // Escape outside a terminal closes it too.
    await card.click();
    await studio.ticketSidebar.expectOpen("Alpha active work");
    await doing.getByText("Doing", { exact: true }).click();
    await studio.ticketSidebar.pressEscape();
    await studio.ticketSidebar.expectClosed();

    // Escape inside a terminal belongs to the agent, so the sidebar stays open.
    await card.click();
    await studio.ticketSidebar.expectOpen("Alpha active work");
    await studio.director.focusTerminal();
    await studio.ticketSidebar.pressEscape();
    await studio.ticketSidebar.expectOpen("Alpha active work");

    // Escape that leaves director fullscreen must not also clear the sidebar.
    await studio.director.toggleFullscreenByButton();
    await studio.director.expectFullscreen(true);
    await expect(studio.ticketSidebar.root).toBeHidden();
    await studio.director.leaveFullscreenByEscape();
    await studio.director.expectFullscreen(false);
    await studio.ticketSidebar.expectOpen("Alpha active work");
  });
});

seedTest("N creates on the first board when there is no director", async ({ page, seed }) => {
  const studio = new StudioPage(page);
  // With no director, New ticket goes to the first board listed, which is any
  // board an earlier test or a second suite left on the server.
  await studio.showOnlyBoard(seed.board.id);
  await studio.goto();
  await studio.expectBoardTicket(seed.ticket.title, true);

  const title = "Create without a director";
  await studio.openNewTicketByKey();
  await studio.newTicketModal.create(title);
  await expect(studio.ticketPane.root).toContainText(title);
  const state = await api.boardState(seed.board.id);
  expect(state.tickets).toContainEqual(
    expect.objectContaining({ title, column_id: state.columns[0].id }),
  );
});
