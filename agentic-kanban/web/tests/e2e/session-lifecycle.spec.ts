import { test as base, expect } from "@playwright/test";
import { mkdir, rm, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { deflateSync } from "node:zlib";
import { api, type Board, waitForSession, isAttachable } from "./fixtures/api";
import { createDirectorRepo, standInDirector } from "./fixtures/director";
import { mountRootFromConfig, test as seedTest } from "./fixtures/seed";
import { BoardPage } from "./pages/BoardPage";
import { StudioPage } from "./pages/StudioPage";

// Build a minimal valid 1x1 RGB PNG for stills tests.
function make1x1Png(r: number, g: number, b: number): Buffer {
  const crcTable = new Uint32Array(256);
  for (let n = 0; n < 256; n++) {
    let c = n;
    for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
    crcTable[n] = c >>> 0;
  }
  const crc32 = (buf: Buffer) => {
    let c = 0xffffffff;
    for (let i = 0; i < buf.length; i++) c = crcTable[(c ^ buf[i]) & 0xff] ^ (c >>> 8);
    return (c ^ 0xffffffff) >>> 0;
  };
  const chunk = (type: string, data: Buffer) => {
    const len = Buffer.alloc(4);
    len.writeUInt32BE(data.length, 0);
    const t = Buffer.from(type, "ascii");
    const crc = Buffer.alloc(4);
    crc.writeUInt32BE(crc32(Buffer.concat([t, data])), 0);
    return Buffer.concat([len, t, data, crc]);
  };
  const ihdr = Buffer.from([0, 0, 0, 1, 0, 0, 0, 1, 8, 2, 0, 0, 0]);
  const idat = deflateSync(Buffer.from([0, r, g, b]));
  return Buffer.concat([
    Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]),
    chunk("IHDR", ihdr),
    chunk("IDAT", idat),
    chunk("IEND", Buffer.alloc(0)),
  ]);
}

const PNG_A = make1x1Png(140, 150, 160);
const PNG_B = make1x1Png(130, 80, 55);

const studioTest = base.extend<{ studioBoard: { board: Board; repo: string } }>({
  studioBoard: async ({}, use, testInfo) => {
    const repo = await createDirectorRepo(mountRootFromConfig(testInfo));
    const board = await api.createBoard({
      name: `e2e-ticket-pane-${Date.now()}-${testInfo.workerIndex}`,
      repo_path: repo,
    });
    await use({ board, repo });
    await api.deleteBoard(board.id).catch(() => {});
    await rm(repo, { recursive: true, force: true }).catch(() => {});
  },
});

async function seedRichFileTicket(
  repo: string,
  boardId: number,
  opts: { slug: string; title: string; column: string; lane: string },
) {
  await writeFile(
    join(repo, ".board", "board.json"),
    JSON.stringify({
      version: 1,
      name: "director e2e",
      columns: ["Backlog", "Doing", "Review", "Done"],
      lanes: [opts.lane],
    }),
  );
  const attDir = join(repo, ".board", "attachments", opts.slug);
  await mkdir(attDir, { recursive: true });
  const beforePath = join(attDir, "before.png");
  const afterPath = join(attDir, "after.png");
  await writeFile(beforePath, PNG_A);
  await writeFile(afterPath, PNG_B);

  const now = "2026-12-16T05:28:00Z";
  await writeFile(
    join(repo, ".board", "tickets", `${opts.slug}.json`),
    JSON.stringify({
      title: opts.title,
      column: opts.column,
      lane: opts.lane,
      rank: 1,
      body: "Add rust streaks along the rail and darken the steel about a stop.",
      notes: [
        {
          at: "2026-12-16T05:10:00Z",
          author: "worker",
          text: "Started on the rail material; the posts stay as they are.",
        },
        {
          at: now,
          author: "worker",
          text: "Rendered two variants. B adds rust streaks running down the rail.",
        },
      ],
      attachments: [
        {
          path: beforePath,
          kind: "still",
          group: "before",
          caption: "Steel rail",
          added: "2026-12-16T05:12:00Z",
        },
        {
          path: afterPath,
          kind: "still",
          group: "rust",
          caption: "Rust streaks, a stop darker",
          added: now,
        },
      ],
      created: "2026-12-16T05:00:00Z",
      updated: now,
    }),
  );

  // Create the matching DB ticket so the board state lists it.
  const state = await api.boardState(boardId);
  const col = state.columns.find((c) => c.name === opts.column) ?? state.columns[0];
  return api.createTicket(boardId, {
    column_id: col.id,
    title: opts.title,
    body: "Add rust streaks along the rail and darken the steel about a stop.",
  });
}

studioTest.describe("Studio ticket pane", () => {
  studioTest(
    "opening a ticket creates nothing, shows Info with A/B stills & latest note, and Start Session creates + starts on click",
    async ({ page, studioBoard: { board, repo } }) => {
      await standInDirector(page, board.id);
      const ticket = await seedRichFileTicket(repo, board.id, {
        slug: "rustier-guard-rail",
        title: "Rustier guard rail",
        column: "Doing",
        lane: "Coast",
      });

      const sessionCreates: string[] = [];
      const sessionStarts: string[] = [];
      const ptySockets: string[] = [];
      let jobRequests = 0;

      // Intercept ensure/start/PTY so clicking Start Session tests the exact
      // HTTP + WebSocket sequence without launching a real agent CLI.
      await page.route(`**/api/tickets/${ticket.id}/session`, async (route) => {
        if (route.request().method() === "POST") {
          sessionCreates.push(route.request().url());
          return route.fulfill({
            json: {
              id: 901,
              ticket_id: ticket.id,
              worktree_path: "/tmp/wt/rustier-guard-rail",
              branch_name: "kanban/rustier-guard-rail",
              status: "stopped",
              harness: "claude",
            },
          });
        }
        return route.fallback();
      });
      await page.route("**/api/sessions/901/start", async (route) => {
        if (route.request().method() === "POST") {
          sessionStarts.push(route.request().url());
          return route.fulfill({
            json: {
              id: 901,
              ticket_id: ticket.id,
              worktree_path: "/tmp/wt/rustier-guard-rail",
              branch_name: "kanban/rustier-guard-rail",
              status: "idle",
              activity: "",
              harness: "claude",
            },
          });
        }
        return route.fallback();
      });
      await page.route("**/api/jobs?ticket_id=*", async (route) => {
        jobRequests++;
        return route.fulfill({
          json: [
            {
              id: 77,
              name: "render coast stills",
              board_id: board.id,
              ticket_id: ticket.id,
              session_id: 0,
              resource: "Unreal",
              command: "ue render",
              dir: "",
              state: "succeeded",
              created_at: "2026-12-16T05:20:00Z",
              started_at: "2026-12-16T05:20:00Z",
              finished_at: "2026-12-16T05:20:42Z",
            },
          ],
        });
      });
      await page.routeWebSocket(/\/ws\/sessions\/\d+\/pty/, (ws) => {
        ptySockets.push(ws.url());
        ws.send("stub agent ready\r\n");
      });

      const studio = new StudioPage(page);
      await studio.goto(board.id);

      // Open the ticket from the sidebar.
      await studio.overview.getByRole("button", { name: "Rustier guard rail" }).click();

      const ticketPane = page.locator("[data-session-view]");
      await expect(ticketPane).toBeVisible();

      // Header tag: project · lane · column.
      await expect(ticketPane).toContainText("Coast · Doing");

      // Native tab order: AGENT / TERMINAL / DIFF / TASKS / INFO (no PLANS).
      const tabs = ticketPane.getByRole("navigation", { name: "Ticket views" }).getByRole("button");
      await expect(tabs).toHaveText(["Agent", "Terminal", "Diff", "Tasks", "Info"]);

      // Opens on Info when no worker is running.
      await expect(tabs.nth(4)).toHaveAttribute("aria-current", "true");

      // Info works without a session: shows B still by default, A/B toggle, hint,
      // STATUS, WHAT CHANGED (latest note), DESCRIPTION, and no Session section.
      await expect(ticketPane.getByText("A is the earlier still, B the latest")).toBeVisible();
      const imgB = ticketPane.getByRole("img", { name: "rust · Rust streaks, a stop darker" });
      await expect(imgB).toBeVisible();
      await expect
        .poll(() => imgB.evaluate((el: HTMLImageElement) => el.naturalWidth))
        .toBeGreaterThan(0);

      await ticketPane.getByRole("button", { name: /A · before · Steel rail/ }).click();
      const imgA = ticketPane.getByRole("img", { name: "before · Steel rail" });
      await expect(imgA).toBeVisible();
      await expect
        .poll(() => imgA.evaluate((el: HTMLImageElement) => el.naturalWidth))
        .toBeGreaterThan(0);

      await ticketPane.getByRole("button", { name: /B · rust · Rust streaks/ }).click();
      await expect(imgB).toBeVisible();

      await expect(ticketPane.getByText("No session · Doing")).toBeVisible();
      await expect(ticketPane.getByText("worker · 2026-12-16 05:28")).toBeVisible();
      await expect(
        ticketPane.getByText("Rendered two variants. B adds rust streaks running down the rail."),
      ).toBeVisible();
      await expect(
        ticketPane.getByText("Add rust streaks along the rail and darken the steel about a stop."),
      ).toBeVisible();
      await expect(ticketPane.getByText("Session ID")).toHaveCount(0);

      // Opening the ticket made zero session create or start requests.
      expect(sessionCreates).toEqual([]);
      expect(sessionStarts).toEqual([]);
      expect(ptySockets).toEqual([]);

      // Tasks tab lists the ticket's jobs even without a session.
      await tabs.nth(3).click();
      await expect(ticketPane.getByText("Unreal: render coast stills")).toBeVisible();
      await expect(ticketPane.getByText("done · 42 s")).toBeVisible();
      expect(jobRequests).toBeGreaterThan(0);

      // Agent tab shows "NO AGENT RUNNING" + Start Session button; still no POSTs.
      await tabs.nth(0).click();
      await expect(ticketPane.getByText("NO AGENT RUNNING")).toBeVisible();
      await expect(
        ticketPane.getByText("This ticket has no session. Opening a ticket never starts an agent."),
      ).toBeVisible();
      expect(sessionCreates).toEqual([]);
      expect(sessionStarts).toEqual([]);

      // Clicking Start Session ensures, then starts.
      await ticketPane.getByRole("button", { name: "Start Session" }).click();
      await expect.poll(() => sessionCreates.length).toBe(1);
      await expect.poll(() => sessionStarts.length).toBe(1);
    },
  );

  studioTest(
    "an exited agent shows ● exited in the sidebar and the exited state on the Agent tab",
    async ({ page, studioBoard: { board } }) => {
      await standInDirector(page, board.id);
      const state = await api.boardState(board.id);
      const doing = state.columns.find((c) => c.name === "Doing") ?? state.columns[0];
      const ticket = await api.createTicket(board.id, {
        column_id: doing.id,
        title: "Bound the job queue",
      });

      const ptySockets: string[] = [];
      await page.routeWebSocket(/\/ws\/sessions\/\d+\/pty/, (ws) => {
        ptySockets.push(ws.url());
      });

      // Inject an idle session whose agent exited into the board state.
      await page.route(`**/api/boards/${board.id}/state`, async (route) => {
        const res = await route.fetch();
        const data = (await res.json()) as { sessions: unknown[] };
        data.sessions = [
          {
            id: 505,
            ticket_id: ticket.id,
            worktree_path: "/tmp/wt/bound-the-job-queue",
            branch_name: "kanban/bound-the-job-queue",
            status: "idle",
            activity: "exited",
            harness: "claude",
          },
        ];
        return route.fulfill({ json: data });
      });

      const studio = new StudioPage(page);
      await studio.goto(board.id);

      const row = studio.overview.getByRole("button", { name: /Bound the job queue/ });
      await expect(row).toContainText("● exited");
      await row.click();

      const ticketPane = page.locator("[data-session-view]");
      await expect(ticketPane).toBeVisible();
      // Opens on Info because the agent exited.
      const tabs = ticketPane.getByRole("navigation", { name: "Ticket views" }).getByRole("button");
      await expect(tabs.nth(4)).toHaveAttribute("aria-current", "true");

      // Agent tab shows the exited state and never opens a PTY socket.
      await tabs.nth(0).click();
      await expect(ticketPane.getByText("NO AGENT RUNNING")).toBeVisible();
      await expect(
        ticketPane.getByText("Its agent exited. Opening a ticket never starts an agent."),
      ).toBeVisible();
      await expect(ticketPane.getByRole("button", { name: "Start Session" })).toBeVisible();
      expect(ptySockets).toEqual([]);
    },
  );

  studioTest(
    "a running worker opens on Agent and attaches with ?attach=existing",
    async ({ page, studioBoard: { board } }) => {
      await standInDirector(page, board.id);
      const state = await api.boardState(board.id);
      const doing = state.columns.find((c) => c.name === "Doing") ?? state.columns[0];
      const ticket = await api.createTicket(board.id, {
        column_id: doing.id,
        title: "Active worker ticket",
      });

      const ptySockets: string[] = [];
      await page.routeWebSocket(/\/ws\/sessions\/606\/pty/, (ws) => {
        ptySockets.push(ws.url());
        ws.send("worker output\r\n");
      });

      await page.route(`**/api/boards/${board.id}/state`, async (route) => {
        const res = await route.fetch();
        const data = (await res.json()) as { sessions: unknown[] };
        data.sessions = [
          {
            id: 606,
            ticket_id: ticket.id,
            worktree_path: "/tmp/wt/active-worker",
            branch_name: "kanban/active-worker",
            status: "working",
            activity: "working",
            harness: "claude",
          },
        ];
        return route.fulfill({ json: data });
      });

      const studio = new StudioPage(page);
      await studio.goto(board.id);

      const row = studio.overview.getByRole("button", { name: /Active worker ticket/ });
      await expect(row).toContainText("● working");
      await row.click();

      const ticketPane = page.locator("[data-session-view]");
      const tabs = ticketPane.getByRole("navigation", { name: "Ticket views" }).getByRole("button");
      await expect(tabs.nth(0)).toHaveAttribute("aria-current", "true");
      await expect(ticketPane.getByText("claude · /tmp/wt/active-worker")).toBeVisible();

      await expect
        .poll(() => ptySockets.some((u) => u.includes("/ws/sessions/606/pty?attach=existing")))
        .toBe(true);
    },
  );
});

// Written for Docker session containers. Sessions run in a bubblewrap
// sandbox now, and starting one launches the real agent CLI, so this stays
// off until it is ported.
seedTest.describe("Legacy board session lifecycle", () => {
  seedTest.fixme(true, "sessions run under bwrap, not Docker: port this spec");

  seedTest("ticket click ensures, starts, and stops a session via UI", async ({ page, seed }) => {
    const board = new BoardPage(page);

    const wsOpens: string[] = [];
    page.on("websocket", (ws) => wsOpens.push(ws.url()));

    await board.goto(seed.board.id);

    const ticketCard = board.ticketCard(seed.ticket.title);
    await ticketCard.expectVisible();
    await ticketCard.click();

    const sessionId = await firstSessionId(seed.board.id, seed.ticket.id);
    const session = await waitForSession(seed.board.id, sessionId, isAttachable, {
      timeoutMs: 60_000,
    });
    expect(["idle", "working"]).toContain(session.status);

    await ticketCard.expectStatus(session.status);
    await board.sessionPane.expectTerminalMounted();

    await expect
      .poll(() => wsOpens.some((u) => u.includes(`/ws/sessions/${session.id}/pty`)))
      .toBe(true);

    await board.sessionPane.stop();

    await waitForSession(seed.board.id, session.id, (s) => s.status === "stopped", {
      timeoutMs: 30_000,
    });
    await ticketCard.expectStatus("stopped");
    await board.sessionPane.expectTerminalAbsent();
  });
});

async function firstSessionId(boardId: number, ticketId: number): Promise<number> {
  const deadline = Date.now() + 20_000;
  while (Date.now() < deadline) {
    const state = await api.boardState(boardId);
    const found = state.sessions.find((s) => s.ticket_id === ticketId);
    if (found) return found.id;
    await new Promise((r) => setTimeout(r, 150));
  }
  throw new Error(`no session created for ticket ${ticketId} within 20s`);
}
