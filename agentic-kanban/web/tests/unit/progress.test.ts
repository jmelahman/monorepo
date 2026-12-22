import { describe, expect, test } from "bun:test";
import type { ProgressStill } from "@/api/client";
import {
  formatShortDate,
  gridCardImageCssWidth,
  groupByCaption,
  initialVisibleGroups,
  isAnimatedStill,
  isClipStill,
  isVideoStill,
  stillKey,
  stillThumbUrl,
  stillUrl,
  thumbBucket,
  versionLabel,
  visibleStills,
  type BoardProgressStill,
} from "@/components/progress/helpers";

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

  test("thumbBucket picks the smallest bucket that covers cssWidth * dpr", () => {
    expect(thumbBucket(64, 1)).toBe(160);
    expect(thumbBucket(64, 2)).toBe(160);
    expect(thumbBucket(64, 3)).toBe(320);
    expect(thumbBucket(176, 1)).toBe(320);
    expect(thumbBucket(176, 2)).toBe(640);
    expect(thumbBucket(244, 1)).toBe(320);
    expect(thumbBucket(244, 2)).toBe(640);
    expect(thumbBucket(700, 2)).toBe(1280);
  });

  test("stillUrl and stillThumbUrl prefer content hash and request width bucket", () => {
    const hashed = boardStill(1, { slug: "coast", index: 2, hash: "abc123def456" });
    expect(stillUrl(hashed)).toBe("/api/boards/1/files/coast/attachments/2?v=abc123def456");
    expect(stillThumbUrl(hashed, 64, 1)).toBe(
      "/api/boards/1/files/coast/attachments/2?w=160&v=abc123def456&thumb=1",
    );
    expect(stillThumbUrl(hashed, 240, 2)).toBe(
      "/api/boards/1/files/coast/attachments/2?w=640&v=abc123def456&thumb=1",
    );
    const unhashed = boardStill(1, { slug: "coast", index: 2 });
    expect(stillThumbUrl(unhashed, 176, 1)).toContain("?w=320&v=");
    expect(stillThumbUrl(unhashed, 176, 1)).toContain("&thumb=1");
  });

  test("stillThumbUrl skips width bucket for video clips and keeps it for animated clips", () => {
    const clip = boardStill(1, { slug: "coast", index: 3, hash: "abc123def456", media: "video" });
    expect(isVideoStill(clip.still)).toBe(true);
    expect(isClipStill(clip.still)).toBe(true);
    expect(isAnimatedStill(clip.still)).toBe(false);
    expect(stillThumbUrl(clip, 176, 2)).toBe(
      "/api/boards/1/files/coast/attachments/3?v=abc123def456",
    );

    const anim = boardStill(1, {
      slug: "coast",
      index: 4,
      hash: "def456abc123",
      media: "animated",
    });
    expect(isVideoStill(anim.still)).toBe(false);
    expect(isAnimatedStill(anim.still)).toBe(true);
    expect(isClipStill(anim.still)).toBe(true);
    expect(stillThumbUrl(anim, 176, 2)).toBe(
      "/api/boards/1/files/coast/attachments/4?w=640&v=def456abc123&thumb=1",
    );
    expect(isClipStill(still())).toBe(false);
  });

  test("initialVisibleGroups and gridCardImageCssWidth size batches and tiles", () => {
    expect(initialVisibleGroups(50, -1, 16)).toBe(16);
    expect(initialVisibleGroups(50, 24, 16)).toBe(25);
    expect(initialVisibleGroups(8, -1, 16)).toBe(8);
    expect(gridCardImageCssWidth(1100, 4, false, 16)).toBeGreaterThan(200);
    expect(gridCardImageCssWidth(1100, 5, true, 16)).toBeLessThan(120);
  });
});
