import { describe, expect, test } from "bun:test";
import { BOARD_EVENT_TYPES } from "@/api/client";
import { applyBoardEvent } from "@/hooks/useBoardSubscription";

describe("board SSE events", () => {
  test("client listens for board_updated", () => {
    expect(BOARD_EVENT_TYPES).toContain("board_updated");
  });

  test("applyBoardEvent refetches board structure on board_updated", () => {
    let invalidated = 0;
    applyBoardEvent(1, "board_updated", { id: 1 }, () => {
      invalidated++;
    });
    expect(invalidated).toBe(1);
  });

  test("applyBoardEvent leaves ready/unknown events alone", () => {
    let invalidated = 0;
    applyBoardEvent(1, "ready", {}, () => {
      invalidated++;
    });
    applyBoardEvent(1, "unknown", {}, () => {
      invalidated++;
    });
    expect(invalidated).toBe(0);
  });
});
