import { describe, expect, test } from "bun:test";
import { BOARD_EVENT_TYPES } from "@/api/client";
import { applyBoardEvent } from "@/hooks/useBoardSubscription";
import { ticketStore } from "@/store";

describe("board SSE events", () => {
  test("client listens for board_updated", () => {
    expect(BOARD_EVENT_TYPES).toContain("board_updated");
  });

  test("applyBoardEvent refetches board structure on board_updated", () => {
    let invalidated = 0;
    applyBoardEvent("board_updated", { id: 1 }, () => {
      invalidated++;
    });
    expect(invalidated).toBe(1);
  });

  test("applyBoardEvent leaves ready/unknown events alone", () => {
    let invalidated = 0;
    applyBoardEvent("ready", {}, () => {
      invalidated++;
    });
    applyBoardEvent("unknown", {}, () => {
      invalidated++;
    });
    expect(invalidated).toBe(0);
  });
});

test("ticket_updated without progress keeps the last derived progress", () => {
  ticketStore.set(50, {
    id: 50,
    board_id: 1,
    column_id: 3,
    title: "Old",
    slug: "old",
    body: "",
    position: 0,
    created_at: 0,
    progress: { doing_since: 1_000, review_round: 2 },
  });
  try {
    applyBoardEvent(
      1,
      "ticket_updated",
      {
        id: 50,
        board_id: 1,
        column_id: 3,
        title: "New",
        slug: "old",
        body: "",
        position: 0,
        created_at: 0,
      },
      () => {},
    );
    expect(ticketStore.get(50)?.title).toBe("New");
    expect(ticketStore.get(50)?.progress).toEqual({ doing_since: 1_000, review_round: 2 });

    applyBoardEvent(
      1,
      "ticket_updated",
      {
        id: 50,
        board_id: 1,
        column_id: 4,
        title: "Moved",
        slug: "old",
        body: "",
        position: 0,
        created_at: 0,
      },
      () => {},
    );
    expect(ticketStore.get(50)?.progress).toEqual({ review_round: 2 });
  } finally {
    ticketStore.delete(50);
  }
});
