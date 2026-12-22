import type { Page, WebSocketRoute } from "@playwright/test";
import { mkdir, mkdtemp, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { git } from "./repo";

// A board's director is a Claude Code process; the suite can't run one. The
// stand-in answers the browser's director status poll with "running", plays
// the director's terminal over the browser-side WebSocket, and serves a
// director log the spec controls. Everything else (boards, inbox, the
// .board files) goes to the real backend.
export type DirectorStandIn = {
  // connected reports whether the browser's terminal has attached.
  connected: () => boolean;
  // connections counts director PTY WebSocket attachments so far.
  connections: () => number;
  // say prints a line in the director's terminal, as an update would, and
  // returns how many updates it has sent.
  say: (line: string) => number;
  // typed is everything the user typed into the terminal so far.
  typed: () => string;
  // reply sets the director's latest message in its log.
  reply: (text: string) => void;
  // sent is what the phone composer posted to the director.
  sent: () => string[];
  // setRunning flips the status the poll reports, as starting or stopping the
  // director elsewhere would.
  setRunning: (running: boolean) => void;
};

export type StandInOptions = {
  running?: boolean;
  agent?: "agy" | "claude" | "opencode";
};

export async function standInDirector(
  page: Page,
  boardId: number,
  opts: StandInOptions = {},
): Promise<DirectorStandIn> {
  let socket: WebSocketRoute | null = null;
  let connections = 0;
  let typed = "";
  let said = 0;
  let lastReply = "Watching the board.";
  const sent: string[] = [];
  let running = opts.running ?? true;
  let agent: "agy" | "claude" | "opencode" = opts.agent ?? "agy";

  const statusPayload = () => ({
    board_id: boardId,
    enabled: true,
    running,
    agent,
    brief: true,
    limits: {},
    workers: [],
    jobs: [],
  });

  await page.route(`**/api/boards/${boardId}/director`, (route) =>
    route.request().method() === "GET"
      ? route.fulfill({ json: statusPayload() })
      : route.fallback(),
  );
  await page.route(`**/api/boards/${boardId}/director/start`, (route) => {
    running = true;
    return route.fulfill({ json: statusPayload() });
  });
  await page.route(`**/api/boards/${boardId}/director/stop**`, (route) => {
    running = false;
    return route.fulfill({ json: statusPayload() });
  });
  await page.route(`**/api/boards/${boardId}/director/agent`, (route) => {
    const body = route.request().postDataJSON() as { agent?: "agy" | "claude" | "opencode" } | null;
    if (body?.agent === "claude" || body?.agent === "agy" || body?.agent === "opencode") {
      agent = body.agent;
    }
    return route.fulfill({ json: statusPayload() });
  });
  await page.route(`**/api/boards/${boardId}/director/log**`, (route) =>
    route.fulfill({ json: [{ role: "assistant", text: lastReply }] }),
  );
  await page.route(`**/api/boards/${boardId}/director/send`, async (route) => {
    const body = route.request().postDataJSON() as { text?: string } | null;
    sent.push(body?.text ?? "");
    await route.fulfill({ status: 204 });
  });
  await page.routeWebSocket(new RegExp(`/ws/boards/${boardId}/director$`), (ws) => {
    socket = ws;
    connections += 1;
    ws.onMessage((m) => {
      const s = typeof m === "string" ? m : m.toString();
      // Resize messages and the redraw request aren't typing.
      if (s.startsWith("{") || s === "\x0c") return;
      typed += s;
    });
    ws.send("> ");
  });

  return {
    connected: () => socket !== null,
    connections: () => connections,
    say: (line) => {
      if (!socket) throw new Error("the director terminal isn't attached yet");
      socket.send(`\r\n● ${line}\r\n> `);
      return ++said;
    },
    typed: () => typed,
    reply: (text) => {
      lastReply = text;
    },
    sent: () => [...sent],
    setRunning: (next) => {
      running = next;
    },
  };
}

export type DirectorShellStandIn = {
  connected: () => boolean;
  typed: () => string;
};

// standInDirectorShell answers the browser's director-shell WebSocket with a
// stand-in PTY, so the suite can verify the Terminal tab attaches and focuses
// a terminal without spawning a real login shell.
export async function standInDirectorShell(
  page: Page,
  boardId: number,
): Promise<DirectorShellStandIn> {
  let connections = 0;
  let typed = "";
  await page.routeWebSocket(new RegExp(`/ws/boards/${boardId}/shell$`), (ws) => {
    connections += 1;
    ws.onMessage((m) => {
      const s = typeof m === "string" ? m : m.toString();
      if (s.startsWith("{") || s === "\x0c") return;
      typed += s;
    });
    ws.send("$ ");
  });
  return {
    connected: () => connections > 0,
    typed: () => typed,
  };
}

// createDirectorRepo makes a git repo with a .board/ for a director board to
// read its inbox from. It needs no commit: nothing here starts a session.
export async function createDirectorRepo(parent: string): Promise<string> {
  const repo = await mkdtemp(join(parent, "kanban-e2e-director-"));
  git(repo, "init", "--initial-branch=main");
  await mkdir(join(repo, ".board", "tickets"), { recursive: true });
  await writeFile(
    join(repo, ".board", "board.json"),
    JSON.stringify({ version: 1, name: "director e2e", columns: ["Backlog", "Doing", "Done"] }),
  );
  return repo;
}

// askUser writes a ticket with an open question into the repo's .board/, the
// way `kanban files ask` does, so it lands in the director's inbox.
export async function askUser(repo: string, slug: string, question: string, options: string[]) {
  const now = new Date().toISOString();
  await writeFile(
    join(repo, ".board", "tickets", `${slug}.json`),
    JSON.stringify({
      title: slug,
      column: "Backlog",
      rank: 1,
      needs_user: { question, options, asked: now },
      created: now,
      updated: now,
    }),
  );
}

// stalledQueue answers the board's queue poll with a stalled queue, the way
// the server reports a director that isn't running while tickets are Ready.
// Naming a ticket makes it the stalled worker's, so the reason links to it.
export async function stalledQueue(
  page: Page,
  boardId: number,
  readyCount: number,
  stalledTicketId?: number,
) {
  await page.route(`**/api/boards/${boardId}/queue`, (route) =>
    route.fulfill({
      json: {
        board_id: boardId,
        state: "stalled",
        reason: "director not running",
        running_workers: 0,
        waiting_workers: 0,
        active_workers: 0,
        slots: 2,
        ready_count: readyCount,
        doing_count: 0,
        director_running: false,
        paused: false,
        director_waiting: false,
        workers: [],
        ...(stalledTicketId && { stalled_session: { ticket_id: stalledTicketId } }),
      },
    }),
  );
}
