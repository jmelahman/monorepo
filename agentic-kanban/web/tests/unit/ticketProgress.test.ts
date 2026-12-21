import { describe, expect, test } from "bun:test";
import { ticketProgressChip } from "@/components/Ticket";

describe("ticketProgressChip", () => {
  test("formats doing time, review round and live worker state", () => {
    const chip = ticketProgressChip(
      {
        doing_since: 1_000,
        review_round: 2,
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
    expect(chip?.text).toBe("Doing 26 min · review r2 · working · limited");
    expect(chip?.tone).toBe("working");
    expect(chip?.tooltip).toContain("In Doing for 26 min");
    expect(chip?.tooltip).toContain("Auto-review: round 2");
    expect(chip?.tooltip).toContain("Worker: working");
    expect(chip?.tooltip).toContain("Harness: codex · gpt-5.2-codex");
    expect(chip?.tooltip).toContain("Started: 21 min ago");
    expect(chip?.tooltip).toContain("Last activity: 1 min ago");
    expect(chip?.tooltip).toContain("Rate limited: resets in 24 min");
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
    expect(live?.tooltip).toContain("Started: 16 min ago");
  });

  test("maps waiting and reviewing activity", () => {
    expect(
      ticketProgressChip(
        { worker: { session_id: 1, status: "awaiting_perm", activity: "prompt-blocked" } },
        100,
      ),
    ).toEqual({
      text: "blocked",
      tone: "waiting",
      tooltip: "Worker: blocked",
    });
    expect(
      ticketProgressChip(
        { worker: { session_id: 1, status: "idle", activity: "waiting-for-input" } },
        100,
      )?.text,
    ).toBe("waiting");
    expect(
      ticketProgressChip(
        { worker: { session_id: 1, status: "reviewing", activity: "reviewing" } },
        100,
      )?.tone,
    ).toBe("reviewing");
  });

  test("returns null without progress or session", () => {
    expect(ticketProgressChip(null, 100)).toBeNull();
    expect(ticketProgressChip({}, 100)).toBeNull();
  });
});
