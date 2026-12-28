import { test as base, expect } from "@playwright/test";
import { mkdir, rm, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { deflateSync } from "node:zlib";
import { api, type Board } from "./fixtures/api";
import { createDirectorRepo, standInDirector } from "./fixtures/director";
import { mountRootFromConfig } from "./fixtures/seed";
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
      await page.route("**/api/sessions/901/agent-start", (route) =>
        route.fulfill({ status: 204 }),
      );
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
      await studio.boardTicket("Rustier guard rail").click();

      const ticketPane = studio.ticketPane.root;
      await expect(ticketPane).toBeVisible();

      // Header tag: project · lane · column.
      await expect(ticketPane).toContainText("Coast · Doing");

      // Native tab order: AGENT / TERMINAL / DIFF / TASKS / INFO (no PLANS).
      const tabs = studio.ticketPane.tabs;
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

      await expect(ticketPane.getByText("No agent · Doing")).toBeVisible();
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
    "an exited agent shows exited in the sidebar and the exited state on the Agent tab",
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

      await studio.boardTicket("Bound the job queue").click();
      await studio.ticketSidebar.maximize();
      const row = studio.overview.getByRole("button", { name: /Bound the job queue/ });
      await expect(row).toContainText("exited");
      await row.click();

      const ticketPane = studio.ticketPane.root;
      await expect(ticketPane).toBeVisible();
      // Opens on Info because the agent exited.
      const tabs = studio.ticketPane.tabs;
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
    "Info matches native: plain read-only description, no Session/Workspace/PR/Ports",
    async ({ page, studioBoard: { board } }) => {
      await standInDirector(page, board.id);
      const state = await api.boardState(board.id);
      const doing = state.columns.find((c) => c.name === "Doing") ?? state.columns[0];
      const body = "Cap the queue at **64** jobs.\n\n- drop oldest first";
      const ticket = await api.createTicket(board.id, {
        column_id: doing.id,
        title: "Plain description ticket",
        body,
      });

      // A session with a PR and a forwarded port: Info still shows none of it.
      await page.route(`**/api/boards/${board.id}/state`, async (route) => {
        const res = await route.fetch();
        const data = (await res.json()) as { sessions: unknown[] };
        data.sessions = [
          {
            id: 707,
            ticket_id: ticket.id,
            worktree_path: "/tmp/wt/plain-description",
            branch_name: "kanban/plain-description",
            status: "idle",
            activity: "exited",
            harness: "claude",
            pr_number: 42,
            pr_url: "https://github.com/example/repo/pull/42",
            pr_title: "Plain description",
            pr_state: "open",
          },
        ];
        return route.fulfill({ json: data });
      });
      const infoOnlyRequests: string[] = [];
      page.on("request", (req) => {
        const url = new URL(req.url());
        if (/^\/api\/sessions\/707\/(pr-detail|ports|branch)$/.test(url.pathname)) {
          infoOnlyRequests.push(`${req.method()} ${url.pathname}`);
        }
        if (req.method() === "PATCH" && url.pathname === `/api/tickets/${ticket.id}`) {
          infoOnlyRequests.push(`PATCH ${url.pathname}`);
        }
      });

      const studio = new StudioPage(page);
      await studio.goto(board.id);
      await studio.boardTicket("Plain description ticket").click();

      const ticketPane = page.locator("[data-session-view]");
      const tabs = ticketPane.getByRole("navigation", { name: "Ticket views" }).getByRole("button");
      await expect(tabs.nth(4)).toHaveAttribute("aria-current", "true");

      // Description is the raw text: no Markdown rendering, edit or copy controls.
      const description = ticketPane.locator("[data-ticket-description]");
      await expect(description).toHaveText(body);
      await expect(description.locator("strong, ul, li, a")).toHaveCount(0);
      await expect(ticketPane.getByTitle("edit description")).toHaveCount(0);
      await expect(ticketPane.getByTitle("copy description")).toHaveCount(0);
      await expect(ticketPane.locator("textarea")).toHaveCount(0);

      // Native sections only.
      await expect(ticketPane.getByRole("heading", { name: "Reported by" })).toBeVisible();
      await expect(ticketPane.getByRole("heading", { name: "Labels" })).toBeVisible();
      for (const gone of ["Session", "Workspace", "Pull request", "Ports"]) {
        await expect(ticketPane.getByRole("heading", { name: gone, exact: true })).toHaveCount(0);
      }
      await expect(ticketPane.getByText("Session ID")).toHaveCount(0);
      await expect(ticketPane.getByText("/tmp/wt/plain-description")).toHaveCount(0);
      await expect(ticketPane.getByTitle("re-point branch")).toHaveCount(0);
      await expect(ticketPane.getByTitle("copy link for Slack")).toHaveCount(0);

      expect(infoOnlyRequests).toEqual([]);
    },
  );

  studioTest(
    "Tasks matches native: read-only rows with PR checks, no run controls or output stream",
    async ({ page, studioBoard: { board } }) => {
      await standInDirector(page, board.id);
      const state = await api.boardState(board.id);
      const doing = state.columns.find((c) => c.name === "Doing") ?? state.columns[0];
      const withPr = await api.createTicket(board.id, {
        column_id: doing.id,
        title: "Ticket with a PR",
      });
      const noPr = await api.createTicket(board.id, {
        column_id: doing.id,
        title: "Ticket without a PR",
      });
      const now = Math.floor(Date.now() / 1000);

      const session = (id: number, ticketId: number, extra: object = {}) => ({
        id,
        ticket_id: ticketId,
        worktree_path: `/tmp/wt/${id}`,
        branch_name: `kanban/${id}`,
        status: "idle",
        activity: "exited",
        harness: "claude",
        ...extra,
      });
      await page.route(`**/api/boards/${board.id}/state`, async (route) => {
        const res = await route.fetch();
        const data = (await res.json()) as { sessions: unknown[] };
        data.sessions = [session(808, withPr.id, { pr_number: 42 }), session(809, noPr.id)];
        return route.fulfill({ json: data });
      });
      await page.route("**/api/jobs?ticket_id=*", (route) =>
        route.fulfill({
          json: [
            {
              id: 77,
              name: "render coast stills",
              board_id: board.id,
              ticket_id: withPr.id,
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
        }),
      );
      await page.route(/\/api\/sessions\/80[89]\/task-runs$/, (route) =>
        route.fulfill({
          json: [
            {
              id: 5,
              session_id: 808,
              task_label: "go test",
              command: "go test ./...",
              status: "exited",
              exit_code: 1,
              started_at: now - 300,
              stopped_at: now - 210,
            },
          ],
        }),
      );
      await page.route("**/api/sessions/808/pr-detail", (route) =>
        route.fulfill({
          json: {
            additions: 1,
            deletions: 1,
            review_decision: "",
            checks: { total: 4, success: 2, failure: 1, pending: 1, failing: [{ name: "lint" }] },
          },
        }),
      );

      const prDetailRequests: string[] = [];
      const removedRequests: string[] = [];
      page.on("request", (req) => {
        const url = new URL(req.url());
        if (/^\/api\/sessions\/\d+\/pr-detail$/.test(url.pathname)) {
          prDetailRequests.push(url.pathname);
        }
        if (
          /^\/api\/sessions\/\d+\/(discover-tasks|ports)$/.test(url.pathname) ||
          url.pathname.startsWith("/api/task-runs/") ||
          (req.method() === "POST" && url.pathname.endsWith("/task-runs"))
        ) {
          removedRequests.push(`${req.method()} ${url.pathname}`);
        }
      });

      const studio = new StudioPage(page);
      await studio.goto(board.id);
      const ticketPane = page.locator("[data-session-view]");
      const tasksTab = ticketPane
        .getByRole("navigation", { name: "Ticket views" })
        .getByRole("button", { name: "Tasks" });

      // Ticket without a PR: jobs and runs, but no pr-detail request.
      await studio.boardTicket("Ticket without a PR").click();
      await tasksTab.click();
      await expect(ticketPane.getByText("go test")).toBeVisible();
      await expect(ticketPane.getByText("failed · 1 min")).toBeVisible();
      await expect(ticketPane.getByText("PR checks")).toHaveCount(0);
      expect(prDetailRequests).toEqual([]);

      // Ticket with a PR: one flat list, running PR checks first, like native.
      await studio.boardTicket("Ticket with a PR").click();
      await tasksTab.click();
      const rows = ticketPane.locator("[data-tasks-list] > li");
      await expect(rows).toHaveText([
        /^PR checks\s*running · 2\/4 passed$/,
        /^go test\s*failed · 1 min$/,
        /^Unreal: render coast stills\s*done · 42 s$/,
        /^lint\s*failed$/,
      ]);
      expect(prDetailRequests).toContain("/api/sessions/808/pr-detail");

      // Read-only: no section headings, run/stop/output/copy controls, or
      // detected tasks and port links.
      for (const gone of ["Jobs", "Runs", "Detected tasks"]) {
        await expect(ticketPane.getByRole("heading", { name: gone, exact: true })).toHaveCount(0);
      }
      for (const name of ["run", "stop", "output", "hide"]) {
        await expect(ticketPane.getByRole("button", { name, exact: true })).toHaveCount(0);
      }
      await expect(ticketPane.getByTitle("copy output")).toHaveCount(0);
      await expect(ticketPane.locator("[data-tasks-list] a")).toHaveCount(0);
      expect(removedRequests).toEqual([]);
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
      // The Agent line shows the worker's requested and observed models.
      await page.route("**/api/sessions/606/worker-models", (route) =>
        route.fulfill({
          json: {
            harness: "claude",
            requested_model: "claude-sonnet-5-5",
            observed_models: ["claude-sonnet-5-5"],
          },
        }),
      );

      await page.route(`**/api/boards/${board.id}/state`, async (route) => {
        const res = await route.fetch();
        const data = (await res.json()) as { sessions: unknown[] };
        data.sessions = [
          {
            id: 606,
            ticket_id: ticket.id,
            worktree_path: "/tmp/wt/active-worker",
            branch_name: "kanban/active-worker",
            pr_number: 42,
            pr_url: "https://example.com/pull/42",
            pr_state: "open",
            status: "working",
            activity: "working",
            harness: "claude",
          },
        ];
        return route.fulfill({ json: data });
      });

      const studio = new StudioPage(page);
      await studio.goto(board.id);

      await studio.boardTicket("Active worker ticket").click();
      await studio.ticketSidebar.maximize();
      const row = studio.overview.getByRole("button", { name: /Active worker ticket/ });
      await expect(row).toContainText("working");
      await row.click();

      const ticketPane = studio.ticketPane.root;
      const tabs = studio.ticketPane.tabs;
      await expect(tabs.nth(0)).toHaveAttribute("aria-current", "true");
      await expect(
        ticketPane.getByText(
          "claude · Requested: claude-sonnet-5-5 · Observed: claude-sonnet-5-5 · /tmp/wt/active-worker",
        ),
      ).toBeVisible();
      await studio.ticketPane.expectHeaderControls(false);

      await expect
        .poll(() => ptySockets.some((u) => u.includes("/ws/sessions/606/pty?attach=existing")))
        .toBe(true);
    },
  );

  studioTest(
    "Diff matches native: per-file path + counts over a colored unified diff, no review layer",
    async ({ page, studioBoard: { board } }) => {
      await standInDirector(page, board.id);
      const state = await api.boardState(board.id);
      const doing = state.columns.find((c) => c.name === "Doing") ?? state.columns[0];
      const ticket = await api.createTicket(board.id, {
        column_id: doing.id,
        title: "Diff parity ticket",
      });

      await page.route(`**/api/boards/${board.id}/state`, async (route) => {
        const res = await route.fetch();
        const data = (await res.json()) as { sessions: unknown[] };
        data.sessions = [
          {
            id: 808,
            ticket_id: ticket.id,
            worktree_path: "/tmp/wt/diff-parity",
            branch_name: "kanban/diff-parity",
            status: "idle",
            activity: "exited",
            harness: "claude",
          },
        ];
        return route.fulfill({ json: data });
      });
      let patch = [
        "diff --git a/scripts/oc_climb.py b/scripts/oc_climb.py",
        "--- a/scripts/oc_climb.py",
        "+++ b/scripts/oc_climb.py",
        "@@ -88,2 +88,3 @@ def rail_material(look):",
        "-    rough = 0.35",
        "+    rough = 0.35 + 0.3 * rust",
        "+    base = darken(base)",
        "     return Material(base, rough)",
        "diff --git a/old.txt b/new.txt",
        "similarity index 100%",
        "rename from old.txt",
        "rename to new.txt",
        "",
      ].join("\n");
      const fileFetches: string[] = [];
      await page.route("**/api/sessions/808/diff", (route) =>
        route.fulfill({ json: { base: "master", patch } }),
      );
      await page.route(/\/api\/sessions\/808\/file(-diff)?\?/, (route) => {
        fileFetches.push(route.request().url());
        return route.fulfill({ status: 404, json: { error: "unexpected" } });
      });

      const studio = new StudioPage(page);
      await studio.goto(board.id);
      await studio.boardTicket("Diff parity ticket").click();
      const ticketPane = page.locator("[data-session-view]");
      const tabs = ticketPane.getByRole("navigation", { name: "Ticket views" }).getByRole("button");
      await tabs.nth(2).click();

      const py = ticketPane.getByRole("region", { name: "scripts/oc_climb.py" });
      await expect(py.locator("header")).toHaveText(/scripts\/oc_climb\.py\s*\+2\s*-1/);
      await expect(py.locator("[data-diff-line]")).toHaveText([
        "@@ -88,2 +88,3 @@ def rail_material(look):",
        "-    rough = 0.35",
        "+    rough = 0.35 + 0.3 * rust",
        "+    base = darken(base)",
        "     return Material(base, rough)",
      ]);
      await expect(py.locator('[data-diff-line="add"]')).toHaveCount(2);
      await expect(py.locator('[data-diff-line="del"]')).toHaveCount(1);
      const renamed = ticketPane.getByRole("region", { name: "old.txt → new.txt" });
      await expect(renamed.locator("header")).toHaveText(/\+0\s*-0/);

      // None of the old review layer.
      for (const gone of ["Changed files", "Viewed", "View file", "Copy review"]) {
        await expect(ticketPane.getByText(gone, { exact: true })).toHaveCount(0);
      }
      expect(fileFetches).toEqual([]);

      // An emptied branch falls back to native's empty card on the next poll.
      patch = "";
      await expect(ticketPane.getByText("No changes against master.")).toBeVisible({
        timeout: 10_000,
      });
      await expect(ticketPane.getByText("No diff yet")).toBeVisible();
    },
  );

  studioTest(
    "tab shortcuts cycle in both directions and A archives the open ticket",
    async ({ page, studioBoard: { board } }) => {
      await standInDirector(page, board.id);
      const state = await api.boardState(board.id);
      const title = "Archive this ticket";
      const ticket = await api.createTicket(board.id, { column_id: state.columns[0].id, title });

      const studio = new StudioPage(page);
      await studio.goto(board.id);
      await studio.boardTicket(title).click();
      const pane = studio.ticketPane;

      await pane.expectActiveTab("Info");
      await pane.cycleTab("next");
      await pane.expectActiveTab("Agent");
      await pane.cycleTab("next");
      await pane.expectActiveTab("Terminal");
      await pane.cycleTab("prev");
      await pane.expectActiveTab("Agent");
      await pane.cycleTab("prev");
      await pane.expectActiveTab("Info");

      await pane.archiveByKey();
      await expect(pane.root).toBeHidden();
      await expect(studio.boardTicket(title)).toBeHidden();
      await expect
        .poll(async () => (await api.boardState(board.id)).tickets.map(({ id }) => id))
        .not.toContain(ticket.id);
    },
  );
});
