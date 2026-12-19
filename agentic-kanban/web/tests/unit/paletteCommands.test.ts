import { describe, expect, test } from "bun:test";
import { paletteCommands, rankPalette } from "../../src/components/studio/paletteCommands";
import { ACTIONS, ACTIONS_BY_ID } from "../../src/keys/registry";
import { formatBinding } from "../../src/keys/serialize";

const commands = paletteCommands({
  onPage: () => {},
  onBoard: () => {},
  projects: [{ id: "1", label: "Engineering" }],
  actions: {},
});

const tickets = [
  { id: 12, board_id: 1, title: "Progress notes", slug: "weekly-update", body: "Draft #42" },
  { id: 42, board_id: 1, title: "Landing", slug: "land-the-build", body: "Keyboard shortcut" },
  { id: 85, board_id: 1, title: "See #42", slug: "see-ticket", body: "" },
];

function labels(query: string) {
  return rankPalette(commands, tickets, query).map((result) =>
    result.kind === "command" ? result.command.label : result.ticket.title,
  );
}

describe("command palette", () => {
  test("lists registry actions and uses Ctrl+K without binding browser Find", () => {
    expect(formatBinding(ACTIONS_BY_ID["board.search"].defaultBinding)).toBe("Ctrl+K");
    expect(ACTIONS.some((action) => formatBinding(action.defaultBinding) === "Ctrl+F")).toBe(false);
    expect(labels("")).toEqual(expect.arrayContaining(ACTIONS.map(({ label }) => label)));
    expect(labels("")).not.toContain("Landing");
  });

  test("ranks word prefixes ahead of fuzzy subsequences and supports aliases", () => {
    expect(labels("  PROG  ").slice(0, 2)).toEqual(["Go to Progress", "Progress notes"]);
    expect(labels("gtrsrch")[0]).toBe("Go to Research");
    expect(labels("switch eng")[0]).toBe("Switch to board: Engineering");
    expect(labels("preferences")[0]).toBe("Open Settings");
    expect(labels("xyzzy")).toEqual([]);
  });

  test("matches title, body, slug and ids, prioritizing the exact id over mentions", () => {
    for (const query of ["landing", "KEYBOARD SHORT", "land-the-build", "42"]) {
      expect(labels(query)[0]).toBe("Landing");
    }
    expect(labels(" #42 ")).toEqual(["Landing", "See #42", "Progress notes"]);
    expect(labels("weekly-update")).toEqual(["Progress notes"]);
  });
});
