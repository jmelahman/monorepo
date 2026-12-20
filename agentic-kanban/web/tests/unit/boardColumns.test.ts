import { describe, expect, test } from "bun:test";
import {
  columnRank,
  defaultTicketColumn,
  mergeColumns,
  type MergeableBoardState,
  type MergeableTicket,
  type MergedColumn,
} from "@/components/studio/boardColumns";
import { sessionHarnessLabel, ticketCardBadge } from "@/components/Ticket";

type TestTicket = MergeableTicket & { title: string };

function boardState(
  boardId: number,
  cols: [number, string, number][],
  tickets: [number, number, string, number, number?][],
): MergeableBoardState<TestTicket> {
  return {
    boardId,
    columns: cols.map(([id, name, position]) => ({ id, name, position })),
    tickets: tickets.map(([id, column_id, title, position, archived_at]) => ({
      id,
      column_id,
      title,
      position,
      archived_at,
    })),
  };
}

function shape(cols: MergedColumn<TestTicket>[]): [string, string[]][] {
  return cols.map((c) => [c.name, c.tickets.map(({ ticket }) => ticket.title)]);
}

describe("columnRank", () => {
  test("orders Untriaged, Backlog, Ready, Doing/In Progress, Review, other, Done", () => {
    expect(columnRank("Untriaged")).toBe(0);
    expect(columnRank("  untriaged  ")).toBe(0);
    expect(columnRank("Backlog")).toBe(1);
    expect(columnRank("  backlog  ")).toBe(1);
    expect(columnRank("Ready")).toBe(2);
    expect(columnRank("Todo")).toBe(2);
    expect(columnRank("To Do")).toBe(2);
    expect(columnRank("Doing")).toBe(3);
    expect(columnRank("In Progress")).toBe(3);
    expect(columnRank("Review")).toBe(4);
    expect(columnRank("In Review")).toBe(4);
    expect(columnRank("Blocked")).toBe(5);
    expect(columnRank("Waiting")).toBe(5);
    expect(columnRank("Done")).toBe(6);
  });
});

describe("defaultTicketColumn", () => {
  test("skips Untriaged and picks the earliest position, not the first array entry", () => {
    const columns = [
      { id: 1, name: "Review", position: 3 },
      { id: 2, name: " uNTRIAGED ", position: 1 },
      { id: 3, name: "Backlog", position: 2 },
    ];
    expect(defaultTicketColumn(columns)).toBe(columns[2]);
  });

  test("falls back to the first column when only Untriaged is available", () => {
    const only = { id: 42, name: "Untriaged", position: 0 };
    expect(defaultTicketColumn([only])).toBe(only);
    expect(defaultTicketColumn([])).toBeUndefined();
  });
});

describe("mergeColumns", () => {
  test("merges projects into native board column order", () => {
    const a = boardState(
      1,
      [
        [10, "Done", 4],
        [11, "Backlog", 0],
        [12, "Doing", 2],
      ],
      [
        [1, 11, "a-backlog-2", 2],
        [2, 11, "a-backlog-1", 1],
        [3, 10, "a-done", 0],
      ],
    );
    const b = boardState(
      2,
      [
        [20, "doing", 2],
        [21, "Blocked", 9],
        [22, "Ready", 1],
      ],
      [
        [4, 20, "b-doing", 0],
        [5, 21, "b-blocked", 0],
      ],
    );

    const merged = mergeColumns([a, b]);
    expect(shape(merged)).toEqual([
      ["Backlog", ["a-backlog-1", "a-backlog-2"]],
      ["Ready", []],
      ["Doing", ["b-doing"]],
      ["Blocked", ["b-blocked"]],
      ["Done", ["a-done"]],
    ]);
    expect(merged[2].tickets[0].boardId).toBe(2);
  });

  test("default columns keep their order", () => {
    const a = boardState(
      1,
      [
        [1, "Backlog", 0],
        [2, "In Progress", 1],
        [3, "Review", 2],
        [4, "Done", 3],
      ],
      [],
    );
    expect(mergeColumns([a]).map((c) => c.name)).toEqual([
      "Backlog",
      "In Progress",
      "Review",
      "Done",
    ]);
  });

  test("leaves out archived tickets", () => {
    const a = boardState(
      1,
      [[10, "Ready", 1]],
      [
        [1, 10, "live", 0],
        [2, 10, "gone", 1, 1700000000],
      ],
    );
    expect(shape(mergeColumns([a]))).toEqual([["Ready", ["live"]]]);
  });

  test("keeps project order when merging tickets into the same column", () => {
    const a = boardState(
      1,
      [[10, "Doing", 0]],
      [
        [1, 10, "a-2", 2],
        [2, 10, "a-1", 1],
      ],
    );
    const b = boardState(2, [[20, "DOING", 0]], [[3, 20, "b-1", 0]]);
    const merged = mergeColumns([a, b]);
    expect(shape(merged)).toEqual([["Doing", ["a-1", "a-2", "b-1"]]]);
    expect(merged[0].tickets.map((t) => t.boardId)).toEqual([1, 1, 2]);
  });
});

describe("ticketCardBadge", () => {
  test("prefers waiting on you over an active session", () => {
    expect(
      ticketCardBadge({
        session: { status: "working", harness: "claude" },
        defaultHarness: "agy",
        waiting: true,
      }),
    ).toEqual({
      text: "waiting on you",
      tone: "waiting",
      tooltip: "Needs your answer",
    });
  });

  test("shows harness or status for active sessions and hides stopped ones", () => {
    expect(sessionHarnessLabel({ harness: "claude" }, "agy")).toBe("claude");
    expect(sessionHarnessLabel({ harness: "" }, "agy")).toBe("agy");
    expect(sessionHarnessLabel(null, undefined)).toBeNull();

    expect(
      ticketCardBadge({
        session: { status: "working", harness: "claude" },
        waiting: false,
      }),
    ).toEqual({ text: "claude", tone: "session", harness: "claude" });

    expect(
      ticketCardBadge({
        session: { status: "idle" },
        defaultHarness: "agy",
        waiting: false,
      }),
    ).toEqual({ text: "agy", tone: "session", harness: "agy" });

    expect(
      ticketCardBadge({
        session: { status: "awaiting_perm" },
        waiting: false,
      }),
    ).toEqual({ text: "● awaiting", tone: "session" });

    expect(
      ticketCardBadge({
        session: { status: "stopped", harness: "claude" },
        waiting: false,
      }),
    ).toBeNull();
  });
});
