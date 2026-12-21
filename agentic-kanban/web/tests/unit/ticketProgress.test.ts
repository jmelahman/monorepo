import { describe, expect, test } from "bun:test";
import { ticketProgressChip } from "@/components/Ticket";
import {
  formatClockDateTime,
  formatClockTime,
  formatDurationSecs,
} from "@/components/studio/ticketPane";

describe("ticketProgressChip", () => {
  test("formats the waiting phrase and keeps doing, review and worker details in the tooltip", () => {
    const chip = ticketProgressChip(
      {
        doing_since: 1_000,
        review_round: 2,
        wait: { kind: "worker-running", since: 1_300 },
        worker: {
          session_id: 7,
          status: "working",
          activity: "working",
          harness: "codex",
          model: "gpt-5.2-codex",
          started_at: 1_300,
          last_output_at: 2_500,
          limited_until: 4_000,
        },
      },
      2_560,
    );
    expect(chip?.text).toBe("worker running 21 min");
    expect(chip?.tone).toBe("working");
    expect(chip?.tooltip).toContain("Waiting: worker running 21 min");
    expect(chip?.tooltip).toContain("In Doing for 26 min");
    expect(chip?.tooltip).toContain("Auto-review: round 2");
    expect(chip?.tooltip).toContain("Worker: working");
    expect(chip?.tooltip).toContain("Harness: codex · gpt-5.2-codex");
    expect(chip?.tooltip).toContain(
      `Started: ${formatClockDateTime(1_300)} (${formatDurationSecs(2_560 - 1_300)} ago)`,
    );
    expect(chip?.tooltip).toContain("Last activity: 1 min ago");
    expect(chip?.tooltip).toContain(
      `Rate limited: resets at ${formatClockDateTime(4_000)} (${formatDurationSecs(4_000 - 2_560)})`,
    );
  });

  test("uses live session state and drops a stopped worker", () => {
    const stopped = ticketProgressChip(
      {
        review_round: 1,
        worker: { session_id: 7, status: "working", activity: "working" },
      },
      2_000,
      { id: 7, status: "stopped", activity: "exited", harness: "claude" },
    );
    expect(stopped?.text).toBe("review r1");
    expect(stopped?.tone).toBe("neutral");

    const live = ticketProgressChip(null, 2_000, {
      id: 8,
      status: "working",
      activity: "working",
      harness: "agy",
      model: "gemini",
      started_at: 1_000,
    });
    expect(live?.text).toBe("working");
    expect(live?.tooltip).toContain("Harness: agy · gemini");
    expect(live?.tooltip).toContain(
      `Started: ${formatClockDateTime(1_000)} (${formatDurationSecs(1_000)} ago)`,
    );
  });

  test("shows idle duration and local clock times", () => {
    const idle = ticketProgressChip(
      {
        worker: {
          session_id: 9,
          status: "idle",
          activity: "idle",
          idle_seconds: 300,
        },
      },
      2_000,
    );
    expect(idle?.text).toBe("idle 5 min");
    expect(idle?.tone).toBe("idle");

    const secs = Date.UTC(2026, 11, 20, 22, 5, 0) / 1000;
    expect(formatClockTime(secs)).toMatch(/^\d{2}:\d{2}$/);
    expect(formatClockDateTime(secs)).toMatch(/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}$/);
  });

  test("maps waiting and reviewing activity", () => {
    expect(
      ticketProgressChip(
        {
          worker: {
            session_id: 1,
            status: "awaiting_perm",
            activity: "prompt-blocked",
          },
        },
        100,
      ),
    ).toEqual({
      text: "blocked",
      tone: "waiting",
      tooltip: "Worker: blocked",
    });
    expect(
      ticketProgressChip(
        {
          worker: {
            session_id: 1,
            status: "idle",
            activity: "waiting-for-input",
          },
        },
        100,
      )?.text,
    ).toBe("waiting");
    expect(
      ticketProgressChip(
        {
          worker: { session_id: 1, status: "reviewing", activity: "reviewing" },
        },
        100,
      )?.tone,
    ).toBe("reviewing");
  });

  test("formats every server waiting phrase", () => {
    const cases = [
      [{ kind: "auto-review", round: 2 }, "auto-review round 2 running", "reviewing"],
      [{ kind: "worker-fixing" }, "worker fixing review findings", "working"],
      [{ kind: "worker-idle" }, "worker idle", "idle"],
      [{ kind: "limited", until: 4_000 }, `limited until ${formatClockTime(4_000)}`, "waiting"],
      [{ kind: "waiting-input" }, "waiting for input", "waiting"],
      [{ kind: "waiting-permission" }, "waiting for permission", "waiting"],
      [
        { kind: "landing-blocked", reason: "needs director review" },
        "landing blocked: needs director review",
        "waiting",
      ],
      [{ kind: "waiting-director" }, "waiting for director review", "neutral"],
      [{ kind: "stale" }, "no session \u2014 stale", "idle"],
    ] as const;
    for (const [wait, text, tone] of cases) {
      const chip = ticketProgressChip({ wait }, 2_000);
      expect(chip?.text).toBe(text);
      expect(chip?.tone).toBe(tone);
      expect(chip?.tooltip).toBe(`Waiting: ${text}`);
    }
    const noSince = ticketProgressChip({ wait: { kind: "worker-running" } }, 2_000);
    expect(noSince?.text).toBe("worker running");
    expect(
      ticketProgressChip(
        { wait: { kind: "limited", until: 4_000 }, worker: { session_id: 1, status: "working" } },
        2_000,
      )?.text,
    ).toBe(`limited until ${formatClockTime(4_000)}`);
    expect(ticketProgressChip({ wait: { kind: "limited" } }, 2_000)?.text).toBe("limited");
  });

  test("formats legacy progress without a waiting phrase", () => {
    const chip = ticketProgressChip(
      {
        doing_since: 1_000,
        review_round: 2,
        worker: {
          session_id: 7,
          status: "working",
          activity: "working",
          started_at: 1_300,
        },
      },
      2_560,
    );
    expect(chip?.text).toBe("Doing 26 min \u00b7 review r2 \u00b7 working");
  });

  test("returns null without progress or session", () => {
    expect(ticketProgressChip(null, 100)).toBeNull();
    expect(ticketProgressChip({}, 100)).toBeNull();
  });
});
