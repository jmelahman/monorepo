import { describe, expect, test } from "bun:test";
import type { QueueSummary } from "@/api/client";
import { queuedCount } from "@/api/director";
import { limitText, parseLimit } from "@/components/settings/workerLimits";
import {
  clampDirectorHeight,
  clampTicketSidebarWidth,
  DIRECTOR_MIN_HEIGHT,
  TICKET_SIDEBAR_MIN_WIDTH,
  directorAgentLabel,
  directorStateText,
  formatDriverChip,
  formatQueueUsageStatus,
  harnessShortLabel,
  queueChipLabel,
  queueChipTitle,
  queueTarget,
  queueTone,
} from "@/components/studio/shell";

function summary(over: Partial<QueueSummary>): QueueSummary {
  return {
    board_id: 7,
    state: "idle",
    running_workers: 0,
    waiting_workers: 0,
    active_workers: 0,
    slots: 2,
    ready_count: 0,
    doing_count: 0,
    director_running: false,
    paused: false,
    director_waiting: false,
    workers: [],
    ...over,
  };
}

const worker = { session_id: 3, ticket_id: 11, slug: "a", title: "A", activity: "waiting" };

describe("queue chip", () => {
  const now = Date.parse("2026-12-20T00:00:00Z");

  test("shows the queued count and the effective limit without absolute timestamps", () => {
    const q = summary({
      queued_count: 3,
      queue_column: "Ready",
      harness_slots: {
        agy: {
          used: 0,
          limit: 0,
          limited_until: "2026-12-21T05:03:00Z",
          usage_status: "limited until 2026-12-21 05:03:00Z (manual)",
        },
        opencode: { used: 0, usage_status: "usage stale" },
        codex: {
          used: 0,
          limited_until: "2026-12-19T23:59:00Z",
          usage_status: "limited until 2026-12-19 23:59:00Z (weekly)",
        },
      },
    });
    expect(queueChipTitle(q, now)).toBe(
      "Queue: idle (0/2 running, 0 reviewing, 0 waiting, 3 queued)\n" +
        "agy: limited · resets in 29h 3m (manual)\nopencode: usage stale",
    );
  });

  test("formats minute, hour, and day resets and omits expired limits", () => {
    for (const [minutes, duration] of [
      [12, "12m"],
      [120, "2h"],
      [29 * 60 + 3, "29h 3m"],
      [4 * 1440 + 6 * 60, "4d 6h"],
      [0.5, "<1m"],
      [0, ""],
      [-1, ""],
    ] as const) {
      const limited_until = new Date(now + minutes * 60_000).toISOString();
      expect(formatQueueUsageStatus({ used: 0, limited_until }, now)).toBe(
        duration ? `limited · resets in ${duration}` : "",
      );
    }
  });

  test("supports the legacy status when there is no structured reset", () => {
    const usage_status = "limited until 2026-12-20 00:12:00Z (weekly)";
    expect(formatQueueUsageStatus({ used: 0, usage_status }, now)).toBe(
      "limited · resets in 12m (weekly)",
    );
    const unlabeled = "limited until 2026-12-20 00:14:00Z (resets in 14m)";
    expect(formatQueueUsageStatus({ used: 0, usage_status: unlabeled }, now)).toBe(
      "limited · resets in 14m",
    );
  });

  test("labels each state the way native does", () => {
    expect(queueChipLabel(null)).toBe("○ IDLE · QUEUED 0");
    expect(queueChipLabel(summary({ ready_count: 4 }))).toBe("○ IDLE · QUEUED 4");
    expect(queueChipLabel(summary({ state: "running", running_workers: 1, ready_count: 2 }))).toBe(
      "● RUNNING 1/2 · QUEUED 2",
    );
    expect(
      queueChipLabel(summary({ state: "running", running_workers: 2, waiting_workers: 1 })),
    ).toBe("● RUNNING 2/2 · 1 WAITING · QUEUED 0");
    expect(
      queueChipLabel(summary({ state: "stalled", reason: "director not running", ready_count: 3 })),
    ).toBe("● STALLED · director not running · QUEUED 3");
    expect(queueChipLabel(summary({ state: "stalled", slots: 0 }))).toBe(
      "● STALLED 0/0 · QUEUED 0",
    );
    expect(
      queueChipLabel(summary({ state: "running", running_workers: 0, reviewing_workers: 1 })),
    ).toBe("● REVIEWING 1/2 · QUEUED 0");
    expect(
      queueChipLabel(
        summary({ state: "running", running_workers: 1, reviewing_workers: 1, ready_count: 3 }),
      ),
    ).toBe("● RUNNING 1/2 · 1 REVIEWING · QUEUED 3");
  });

  test("tone follows the state", () => {
    expect(queueTone(undefined)).toBe("idle");
    expect(queueTone(summary({ state: "stalled" }))).toBe("stalled");
    expect(queueTone(summary({ state: "running" }))).toBe("running");
  });

  test("targets the stalled worker, else the first worker with a ticket", () => {
    expect(queueTarget(summary({}))).toBeNull();
    expect(
      queueTarget(
        summary({
          workers: [
            { ...worker, ticket_id: 0 },
            { ...worker, ticket_id: 9 },
          ],
        }),
      ),
    ).toEqual({ boardId: 7, ticketId: 9 });
    expect(
      queueTarget(summary({ stalled_session: { ...worker, ticket_id: 5 }, workers: [worker] })),
    ).toEqual({ boardId: 7, ticketId: 5 });
  });
});

describe("ticket sidebar", () => {
  test("clamps its width so the board stays usable", () => {
    expect(clampTicketSidebarWidth(560, 1600)).toBe(560);
    expect(clampTicketSidebarWidth(100, 1600)).toBe(TICKET_SIDEBAR_MIN_WIDTH);
    expect(clampTicketSidebarWidth(5000, 1600)).toBe(1600 - 280);
    expect(clampTicketSidebarWidth(5000, 400)).toBe(TICKET_SIDEBAR_MIN_WIDTH);
  });
});

describe("director dock", () => {
  test("clamps its height so both sections stay usable", () => {
    expect(clampDirectorHeight(320, 900)).toBe(320);
    expect(clampDirectorHeight(10, 900)).toBe(DIRECTOR_MIN_HEIGHT);
    expect(clampDirectorHeight(5000, 900)).toBe(900 - DIRECTOR_MIN_HEIGHT);
    expect(clampDirectorHeight(320, 100)).toBe(DIRECTOR_MIN_HEIGHT);
  });

  test("states the director and its workers", () => {
    expect(directorStateText(undefined)).toBe("…");
    expect(directorStateText({ running: false })).toBe("Stopped");
    expect(directorStateText({ running: false }, true)).toBe("Starting…");
    expect(directorStateText({ running: true }, true)).toBe("Stopping…");
    expect(directorStateText({ running: true, workers: [1] })).toBe("Running · 1 worker");
    expect(directorStateText({ running: true, workers: [1, 2, 3] })).toBe("Running · 3 workers");
  });

  test("formats the driver chip and agent labels the way native does", () => {
    expect(formatDriverChip("claude")).toBe("Claude Code ▾");
    expect(formatDriverChip("claude-code")).toBe("Claude Code ▾");
    expect(formatDriverChip("agy")).toBe("Antigravity ▾");
    expect(formatDriverChip("antigravity")).toBe("Antigravity ▾");
    expect(formatDriverChip("")).toBe("Antigravity ▾");
    expect(formatDriverChip(undefined)).toBe("Antigravity ▾");
    expect(formatDriverChip("opencode")).toBe("OpenCode ▾");
    expect(formatDriverChip("codex")).toBe("Codex ▾");
    expect(harnessShortLabel("codex", "Codex")).toBe("Codex");

    expect(directorAgentLabel("claude")).toBe("claude");
    expect(directorAgentLabel("claude-code")).toBe("claude");
    expect(directorAgentLabel("agy")).toBe("agy");
    expect(directorAgentLabel("antigravity")).toBe("agy");
    expect(directorAgentLabel("")).toBe("agy");
    expect(directorAgentLabel(undefined)).toBe("agy");
    expect(directorAgentLabel("opencode")).toBe("opencode");
    expect(directorAgentLabel("codex")).toBe("codex");
  });
});

import type { UsageResponse } from "@/api/client";
import {
  activityLabel,
  fallbackUsageWorkers,
  formatDuration,
  formatObservationAge,
  formatTokens,
  harnessUsageChip,
  harnessUsageWarning,
  usageCompactSummary,
  usageHarnessFreshness,
  usageHarnessTooltip,
  usageHarnessWindows,
  usageWorkerGroups,
  workerDurationSeconds,
} from "@/components/studio/shell";

function usage(over: Partial<UsageResponse> = {}): UsageResponse {
  return {
    generated_at: "2026-12-16T18:00:00Z",
    harnesses: [
      {
        id: "claude",
        label: "Claude Code",
        used: 0,
        limit: 0,
        plan: {
          source: "claude-cache",
          weekly_percent: 92.5,
          weekly_resets_at: "2026-12-18T18:00:00Z",
          session_percent: 99,
          last_seen_at: "2026-12-16T18:00:00Z",
        },
      },
      {
        id: "agy",
        label: "Antigravity CLI",
        used: 2,
        limit: 2,
        plan: {
          source: "agy-db",
          session_percent: 79.1,
          window_days: 7,
          tokens: {
            input: 50000,
            output: 9000,
            reasoning: 3000,
            cache_read: 120000,
            cache_write: 0,
            total: 182000,
          },
          last_seen_at: "2026-12-16T16:30:00Z",
        },
      },
      {
        id: "opencode",
        label: "OpenCode",
        used: 1,
        limit: 4,
        plan: {
          source: "opencode-db",
          window_days: 7,
          cost_usd: 0.42,
          tokens: {
            input: 100,
            output: 20,
            reasoning: 5,
            cache_read: 1000,
            cache_write: 0,
            total: 1125,
          },
          last_seen_at: "2026-12-16T17:00:00Z",
        },
      },
    ],
    workers: [
      {
        session_id: 11,
        board_id: 7,
        project: "agentic-kanban",
        ticket_id: 101,
        slug: "fix-usage",
        title: "Show usage",
        harness: "claude",
        activity: "working",
        idle_seconds: 30,
        running_seconds: 125,
      },
      {
        session_id: 12,
        board_id: 7,
        project: "agentic-kanban",
        ticket_id: 102,
        slug: "waiting",
        title: "Waiting task",
        harness: "opencode",
        activity: "waiting-for-input",
        idle_seconds: 185,
      },
    ],
    ...over,
  };
}

describe("header usage helpers", () => {
  test("marks only the stale window and follows the headline", () => {
    const u = usage();
    const h = u.harnesses[0];
    h.plan!.session_stale = true;
    h.plan!.session_as_of = "2026-12-16T18:00:00Z";
    expect(harnessUsageChip(h)).toContain("stale 99% 5h");
    expect(usageCompactSummary(u)).toContain("Claude stale 99% 5h");
    expect(usageHarnessTooltip(h)).toContain("99% · stale");
    expect(usageHarnessTooltip(h)).not.toContain("as of");
    expect(harnessUsageWarning(h)).toBe(false);
    h.plan!.session_percent = 20;
    expect(harnessUsageChip(h)).toBe("Claude 0/0 · 92.5% wk");
    expect(usageHarnessTooltip(h)).toContain("20% · stale");
  });

  test("shows stale readings once in freshness and Last seen, not on limit lines", () => {
    const now = Date.parse("2026-12-21T16:00:00Z");
    const u = usage();
    const h = u.harnesses[2];
    h.plan!.stale = true;
    h.plan!.weekly_stale = true;
    h.plan!.last_seen_at = "2026-12-19T16:00:00Z";
    h.plan!.weekly_as_of = "2026-12-19T16:00:00Z";
    h.plan!.weekly_percent = 34;
    expect(formatObservationAge("2026-12-19T16:00:00Z", now)).toBe("2d ago");
    expect(formatObservationAge("2026-12-21T15:40:00Z", now)).toBe("20m ago");
    expect(usageHarnessFreshness(h, now)).toBe("stale · as of 2d ago");
    const tip = usageHarnessTooltip(h, now);
    expect(tip).toContain("Weekly limit: 34% · stale");
    expect(tip).toContain("Last seen 2d ago (opencode-db)");
    expect(tip).not.toContain("as of");
    expect(tip).not.toContain("2026-12-19T16:00:00Z");
    h.plan!.stale = false;
    h.plan!.weekly_stale = false;
    expect(usageHarnessFreshness(h, now)).toBe("as of 2d ago");
  });

  test("formats per-harness chips and warnings", () => {
    const u = usage();
    expect(harnessUsageChip(u.harnesses[0])).toBe("Claude 0/0 · 99% 5h");
    expect(harnessUsageChip(u.harnesses[1])).toBe("agy 2/2 · 79.1% ses");
    expect(harnessUsageChip(u.harnesses[2])).toBe("OpenCode 1/4 · $0.42 7d");
    expect(harnessUsageWarning(u.harnesses[0])).toBe(true);
    expect(harnessUsageWarning(u.harnesses[1])).toBe(false);
    expect(usageCompactSummary(u)).toBe("Claude 99% 5h · OpenCode $0.42");
    expect(queueChipLabel(summary({ state: "running", running_workers: 2 }), u)).toBe(
      "● RUNNING 2/2 · QUEUED 0 · Claude 99% 5h · OpenCode $0.42",
    );
    expect(usageCompactSummary(null)).toBe("");
  });

  test("shows the highest Claude limit in both the header and dropdown", () => {
    const base = usage().harnesses[0];
    for (const [session, weekly, headline] of [
      [92, 17, "92% 5h"],
      [12, 83, "83% wk"],
      [17, 17, "17% 5h"],
      [0, undefined, "0% 5h"],
    ] as const) {
      const claude = {
        ...base,
        plan: { source: "claude-cache", session_percent: session, weekly_percent: weekly },
      };
      const u = usage({ harnesses: [claude] });
      expect(harnessUsageChip(claude)).toBe(`Claude 0/0 · ${headline}`);
      expect(usageCompactSummary(u)).toBe(`Claude ${headline}`);
    }
  });

  test("shows a Codex percent from its rollout plan", () => {
    const codex = {
      id: "codex",
      label: "Codex",
      used: 1,
      plan: {
        source: "codex-rollout",
        session_percent: 42,
        session_resets_at: "2026-12-18T19:00:00Z",
        weekly_percent: 17,
      },
    };
    expect(harnessUsageChip(codex)).toBe("Codex 1 · 42% ses");
    const now = Date.parse("2026-12-18T15:48:00Z");
    const tip = usageHarnessTooltip(codex, now);
    expect(tip).toContain("Weekly limit: 17%");
    expect(tip).toContain("Session limit: 42% · resets in 3h 12m");
    expect(usageHarnessWindows(codex, now)).toEqual([
      { label: "Session limit", text: "42% · resets in 3h 12m" },
      { label: "Weekly limit", text: "17%" },
    ]);
  });

  test("lists both Claude windows with reset times and stale status without per-limit ages", () => {
    const now = Date.parse("2026-12-19T18:05:00Z");
    const claude = {
      id: "claude",
      label: "Claude Code",
      used: 1,
      plan: {
        source: "claude-mixed",
        session_percent: 35,
        session_resets_at: "2026-12-19T21:05:00Z",
        session_as_of: "2026-12-19T16:35:00Z",
        session_stale: true,
        weekly_percent: 91,
        weekly_resets_at: "2026-12-22T18:05:00Z",
        weekly_as_of: "2026-12-19T18:00:00Z",
      },
    };
    expect(usageHarnessWindows(claude, now)).toEqual([
      {
        label: "5-hour session limit",
        text: "35% · resets in 3h · stale",
      },
      {
        label: "Weekly limit",
        text: "91% · resets in 3d",
      },
    ]);
  });

  test("tooltips carry reset time, last seen and token details", () => {
    const u = usage();
    const now = Date.parse("2026-12-16T18:00:00Z");
    const claude = usageHarnessTooltip(u.harnesses[0], now);
    expect(claude).toContain("Claude Code: 0/0 workers");
    expect(claude).toContain("Weekly limit: 92.5% · resets in 2d");
    expect(claude).not.toContain("2026-12-18T18:00:00Z");
    expect(claude).toContain("Last seen just now (claude-cache)");
    const opencode = usageHarnessTooltip(u.harnesses[2], now);
    expect(opencode).toContain("Last 7 days: $0.42 · 1.1k tokens");
    expect(opencode).toContain("Last seen 1h ago (opencode-db)");
    const agy = usageHarnessTooltip(u.harnesses[1], now);
    expect(agy).toContain("Session limit: 79.1%");
    expect(agy).toContain("Last 7 days: 182.0k tokens (50000 in, 9000 out)");
    expect(agy).toContain("Last seen 1h ago (agy-db)");
  });

  test("usage resets show day/hour deltas, due resets, and keep free text", () => {
    const base = {
      id: "opencode",
      label: "OpenCode",
      used: 2,
      limit: 28,
      plan: {
        source: "opencode-screen",
        weekly_percent: 100,
        weekly_resets_at: "2026-12-25T02:00:00Z",
        weekly_as_of: "2026-12-21T00:00:00Z",
        session_percent: 50,
        session_resets_at: "2026-12-20T23:00:00Z",
        monthly_percent: 40,
        monthly_reset_text: "in 2h 30m",
      },
    };
    const now = Date.parse("2026-12-21T00:00:00Z");
    const tip = usageHarnessTooltip(base, now);
    expect(tip).toContain("Weekly limit: 100% · resets in 4d 2h");
    expect(tip).not.toContain("as of");
    expect(tip).toContain("Session limit: 50% · reset due");
    expect(tip).toContain("Monthly limit: 40% · resets in 2h 30m");
  });

  test("shows an unlabeled quota limit without calling it weekly or 5-hour", () => {
    const agy = {
      id: "agy",
      label: "Antigravity",
      used: 1,
      plan: {
        source: "agy-screen",
        quota_percent: 100,
        quota_resets_at: "2026-12-22T15:14:23Z",
        quota_reset_text: "14m23s",
        quota_as_of: "2026-12-22T15:00:00Z",
      },
    };
    const tip = usageHarnessTooltip(agy, Date.parse("2026-12-22T15:00:00Z"));
    expect(tip).toContain("Quota limit: 100% · resets in 14m");
    expect(tip).not.toContain("as of");
    expect(tip.toLowerCase()).not.toContain("weekly");
    expect(tip.toLowerCase()).not.toContain("5-hour");
  });

  test("a reached OpenCode limit reads full with its reset", () => {
    // The plan the server builds once OpenCode reports "usage limit reached
    // (weekly, resets in 23h 33m)" over a stale 70% footer.
    const opencode = {
      id: "opencode",
      label: "OpenCode",
      used: 2,
      limit: 28,
      plan: {
        source: "opencode-screen",
        weekly_percent: 100,
        weekly_resets_at: "2026-12-21T00:00:16Z",
        weekly_reset_text: "in 23h 33m",
        weekly_as_of: "2026-12-20T00:27:16Z",
        session_percent: 15,
        monthly_percent: 100,
        monthly_resets_at: "2026-12-30T00:00:00Z",
        cost_usd: 0,
        window_days: 7,
      },
    };
    expect(harnessUsageChip(opencode)).toBe("OpenCode 2/28 · 100% wk · $0.00 7d");
    expect(harnessUsageWarning(opencode)).toBe(true);
    const tip = usageHarnessTooltip(opencode, Date.parse("2026-12-20T00:27:16Z"));
    expect(tip).toContain("Weekly limit: 100% · resets in 23h 33m");
    expect(tip).not.toContain("as of");
    expect(tip).toContain("Monthly limit: 100% · resets in 9d 23h");
  });

  test("Claude tooltip shows the observation age once on Last seen, not on limit lines", () => {
    const tip = usageHarnessTooltip(
      {
        id: "claude",
        label: "Claude Code",
        used: 1,
        plan: {
          source: "claude-mixed",
          weekly_percent: 91,
          weekly_as_of: "2026-12-19T18:00:00Z",
          session_percent: 35,
          session_as_of: "2026-12-19T16:00:00Z",
          session_stale: true,
          last_seen_at: "2026-12-19T18:00:00Z",
        },
      },
      Date.parse("2026-12-19T18:05:00Z"),
    );
    expect(tip).toBe(
      "Claude Code: 1 workers\n" +
        "5-hour session limit: 35% · stale\n" +
        "Weekly limit: 91%\n" +
        "Last seen 5m ago (claude-mixed)",
    );
    expect(tip).not.toContain("as of");
    expect(tip).not.toContain("2026-12-19T18:00:00Z");
  });

  test("groups workers by harness in harness order", () => {
    const groups = usageWorkerGroups(usage());
    expect(groups.map((g) => [g.harness, g.workers.length])).toEqual([
      ["claude", 1],
      ["opencode", 1],
    ]);
    expect(groups[0].label).toBe("Claude Code");
    expect(activityLabel("waiting-for-input")).toBe("waiting for input");
    expect(activityLabel("waiting-for-input", "Review")).toBe("ready for review");
    expect(activityLabel("waiting-for-input", "Done")).toBe("done");
    expect(activityLabel("prompt-blocked")).toBe("waiting for permission");
    expect(activityLabel("reviewing")).toBe("reviewing");
    expect(workerDurationSeconds({ ...usage().workers[0], activity: "reviewing" })).toBe(125);
    expect(workerDurationSeconds(usage().workers[0])).toBe(125);
    expect(workerDurationSeconds(usage().workers[1])).toBe(185);
    expect(formatDuration(185)).toBe("3m");
    expect(formatDuration(3725)).toBe("1h 2m");
    expect(formatTokens(1500)).toBe("1.5k");
    expect(formatTokens(2_500_000)).toBe("2.5M");
  });

  test("falls back to a single board's queue workers when /api/usage is absent", () => {
    const workers = fallbackUsageWorkers(
      summary({ workers: [{ ...worker, harness: "agy" }] }),
      "agentic-kanban",
    );
    expect(workers).toHaveLength(1);
    expect(workers[0]).toMatchObject({
      board_id: 7,
      project: "agentic-kanban",
      harness: "agy",
      title: "A",
    });
  });
});

describe("queuedCount", () => {
  test("prefers queued_count and falls back to ready_count from older servers", () => {
    expect(queuedCount({ queued_count: 2, ready_count: 5 })).toBe(2);
    expect(queuedCount({ ready_count: 5 })).toBe(5);
  });
});

describe("limits across all boards", () => {
  test("the tooltip names them and shows no slot they forbid", () => {
    const title = queueChipTitle(
      summary({
        slots: 0,
        global_used: 8,
        global_limit: 8,
        harness_slots: { claude: { used: 0, limit: 2, global_used: 4, global_limit: 4 } },
      }),
    );
    expect(title).toContain("(0/0 running");
    expect(title).toContain("All boards: 8/8 workers");
    expect(title).toContain("claude: 4/4 on all boards");
  });

  test("a field is empty for no limit and takes whole numbers only", () => {
    expect(parseLimit(" ")).toBeNull();
    expect(parseLimit("0")).toBe(0);
    expect(parseLimit(" 12 ")).toBe(12);
    for (const bad of ["-1", "1.5", "four"]) expect(parseLimit(bad)).toBeUndefined();
  });

  test("the count beside a field says when the limit is full", () => {
    expect(limitText({ used: 3, limit: null })).toBe("3 running");
    expect(limitText({ used: 1, limit: 4 })).toBe("1/4 running");
    expect(limitText({ used: 4, limit: 2 })).toBe("4/2 running · full");
  });
});
