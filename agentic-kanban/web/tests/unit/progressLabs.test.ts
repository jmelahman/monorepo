import { describe, expect, test } from "bun:test";
import type { ProgressStill } from "@/api/client";
import {
  formatShortDate,
  groupByCaption,
  stillKey,
  versionLabel,
  visibleStills,
  type BoardProgressStill,
} from "@/components/ProgressView";
import { defaultValues, findBaselineForLab, formatParamNumber } from "@/components/LabsView";
import type { Lab } from "@/api/client";

function still(overrides: Partial<ProgressStill> = {}): ProgressStill {
  return {
    slug: "coast",
    title: "Coast",
    index: 0,
    caption: "Coast descent",
    group: "v1",
    added: "2026-12-15T20:10:00Z",
    ...overrides,
  };
}

function boardStill(boardId: number, overrides: Partial<ProgressStill> = {}): BoardProgressStill {
  return { boardId, still: still(overrides) };
}

describe("Progress helpers", () => {
  test("hides stills whose image failed to load", () => {
    const a = boardStill(1, { slug: "a", index: 0 });
    const b = boardStill(1, { slug: "b", index: 1 });
    const none = new Set<string>();
    expect(visibleStills([a, b], none)).toEqual([a, b]);
    expect(visibleStills([a, b], new Set([stillKey(a)]))).toEqual([b]);
    expect(groupByCaption(visibleStills([a], new Set([stillKey(a)])))).toEqual([]);
  });

  test("groups stills across boards by caption, case-insensitively, skipping blanks", () => {
    const items = [
      boardStill(1, { slug: "a", caption: "Coast descent", group: "v1" }),
      boardStill(2, { slug: "b", caption: "   " }),
      boardStill(2, { slug: "c", caption: " coast descent ", group: "v2" }),
      boardStill(2, { slug: "d", caption: "Harbour overlook" }),
    ];
    const groups = groupByCaption(items);
    expect(groups).toHaveLength(2);
    expect(groups[0].key).toBe("coast descent");
    expect(groups[0].label).toBe("Coast descent");
    expect(groups[0].items.map((i) => [i.boardId, i.still.slug])).toEqual([
      [1, "a"],
      [2, "c"],
    ]);
    expect(groups[1].label).toBe("Harbour overlook");
  });

  test("lists cameras newest first by their latest still", () => {
    const items = [
      boardStill(1, { slug: "old", caption: "Harbour", added: "2026-12-10T10:00:00Z" }),
      boardStill(1, {
        slug: "old-latest",
        caption: "Harbour",
        added: "2026-12-11T10:00:00Z",
      }),
      boardStill(2, { slug: "new", caption: "Coast", added: "2026-12-12T10:00:00Z" }),
    ];
    const groups = groupByCaption(items);
    expect(groups.map((g) => [g.label, g.items.map((i) => i.still.slug)])).toEqual([
      ["Coast", ["new"]],
      ["Harbour", ["old", "old-latest"]],
    ]);
  });

  test("versionLabel uses group or falls back to the index", () => {
    expect(versionLabel(still({ group: "v12" }), 0)).toBe("v12");
    expect(versionLabel(still({ group: "  " }), 2)).toBe("v3");
    expect(versionLabel(still({ group: undefined }), 4)).toBe("v5");
  });

  test("formatShortDate formats ISO timestamps and rejects bad input", () => {
    expect(formatShortDate("2026-12-15T20:10:00Z")).toBe("Dec 15, 2026");
    expect(formatShortDate("2026-01-05")).toBe("Jan 5, 2026");
    expect(formatShortDate("not-a-date")).toBe("");
  });
});

function sampleLab(name: string): Lab {
  return {
    name,
    title: "Sun lighting",
    params: [
      {
        name: "colour_warmth",
        label: "Colour warmth",
        type: "number",
        min: -1,
        max: 1,
        step: 0.1,
        default: 0.2,
      },
      { name: "bloom_boost", type: "bool" },
      { name: "sky_preset", type: "enum", options: ["dawn", "dusk"] },
    ],
    command: "scripts/look.sh",
  };
}

describe("Labs helpers", () => {
  test("defaultValues uses defaults and type fallbacks", () => {
    const values = defaultValues(sampleLab("sun").params ?? []);
    expect(values).toEqual({ colour_warmth: 0.2, bloom_boost: false, sky_preset: "dawn" });
  });

  test("findBaselineForLab matches output stem, lab name, then falls back to the last still", () => {
    const stills = [
      still({ slug: "harbour-pass", caption: "Harbour view", group: "v1" }),
      still({ slug: "coast-pass", caption: "Coast descent", group: "v2" }),
    ];
    expect(findBaselineForLab(sampleLab("harbour"), "out/coast_descent.png", stills)?.slug).toBe(
      "coast-pass",
    );
    expect(findBaselineForLab(sampleLab("harbour"), undefined, stills)?.slug).toBe("harbour-pass");
    expect(findBaselineForLab(sampleLab("unrelated"), undefined, stills)?.slug).toBe("coast-pass");
  });

  test("formatParamNumber trims floating point noise", () => {
    expect(formatParamNumber(0.30000000000000004, 0.1)).toBe("0.3");
    expect(formatParamNumber(-0.000000000001, 0.1)).toBe("0");
    expect(formatParamNumber(42, 1)).toBe("42");
    expect(formatParamNumber(28, undefined)).toBe("28");
  });
});
