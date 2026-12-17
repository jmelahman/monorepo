import { describe, expect, test } from "bun:test";
import type { QueueSummary } from "@/api/client";
import {
  clampDirectorHeight,
  clampTicketSidebarWidth,
  DIRECTOR_MIN_HEIGHT,
  TICKET_SIDEBAR_MIN_WIDTH,
  directorAgentLabel,
  directorStateText,
  formatDriverChip,
  queueChipLabel,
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
    director_paused: false,
    director_waiting: false,
    workers: [],
    ...over,
  };
}

const worker = { session_id: 3, ticket_id: 11, slug: "a", title: "A", activity: "waiting" };

describe("queue chip", () => {
  test("labels each state the way native does", () => {
    expect(queueChipLabel(null)).toBe("○ IDLE · READY 0");
    expect(queueChipLabel(summary({ ready_count: 4 }))).toBe("○ IDLE · READY 4");
    expect(queueChipLabel(summary({ state: "running", running_workers: 1, ready_count: 2 }))).toBe(
      "● RUNNING 1/2 · READY 2",
    );
    expect(
      queueChipLabel(summary({ state: "running", running_workers: 2, waiting_workers: 1 })),
    ).toBe("● RUNNING 2/2 · 1 WAITING · READY 0");
    expect(
      queueChipLabel(summary({ state: "stalled", reason: "director not running", ready_count: 3 })),
    ).toBe("● STALLED · director not running · READY 3");
    expect(queueChipLabel(summary({ state: "stalled", slots: 0 }))).toBe("● STALLED 0/1 · READY 0");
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
    expect(directorStateText({ running: false, paused: false })).toBe("Stopped");
    expect(directorStateText({ running: false, paused: true })).toBe("Paused");
    expect(directorStateText({ running: false, paused: false }, true)).toBe("Starting…");
    expect(directorStateText({ running: true, paused: false }, true)).toBe("Pausing…");
    expect(directorStateText({ running: true, paused: false, workers: [1] })).toBe(
      "Running · 1 worker",
    );
    expect(directorStateText({ running: true, paused: false, workers: [1, 2, 3] })).toBe(
      "Running · 3 workers",
    );
  });

  test("formats the driver chip and agent labels the way native does", () => {
    expect(formatDriverChip("claude")).toBe("Claude Code ▾");
    expect(formatDriverChip("claude-code")).toBe("Claude Code ▾");
    expect(formatDriverChip("agy")).toBe("Antigravity ▾");
    expect(formatDriverChip("antigravity")).toBe("Antigravity ▾");
    expect(formatDriverChip("")).toBe("Antigravity ▾");
    expect(formatDriverChip(undefined)).toBe("Antigravity ▾");
    expect(formatDriverChip("codex")).toBe("codex ▾");

    expect(directorAgentLabel("claude")).toBe("claude");
    expect(directorAgentLabel("claude-code")).toBe("claude");
    expect(directorAgentLabel("agy")).toBe("agy");
    expect(directorAgentLabel("antigravity")).toBe("agy");
    expect(directorAgentLabel("")).toBe("agy");
    expect(directorAgentLabel(undefined)).toBe("agy");
    expect(directorAgentLabel("codex")).toBe("codex");
  });
});
