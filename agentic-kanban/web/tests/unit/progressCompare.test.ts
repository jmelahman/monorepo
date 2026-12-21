import { describe, expect, test } from "bun:test";
import {
  clampZoom,
  indexAfterDelete,
  indexAfterDeletes,
  progressDeleteOrder,
  stillKey,
  isBackKey,
  progressKeyStep,
  THUMB_ZOOM_STEPS,
  zoomKeyStep,
} from "@/components/progress/helpers";
import {
  absDiff,
  clampIndex,
  DIFF_MAX_PIXELS,
  diffSize,
  fitWithin,
  GRID_CARD_MIN_WIDTH,
  overviewGridTemplate,
  pairPreviewLayout,
  previewWidthPercent,
} from "@/components/progressCompare";

function key(
  k: string,
  mods: Partial<Record<"shiftKey" | "altKey" | "ctrlKey" | "metaKey", boolean>> = {},
) {
  return { key: k, shiftKey: false, altKey: false, ctrlKey: false, metaKey: false, ...mods };
}

describe("Progress compare", () => {
  test("diffSize keeps small stills and downscales 4K to the pixel budget", () => {
    expect(diffSize(1280, 720)).toEqual({ width: 1280, height: 720 });
    const k4 = diffSize(3840, 2160);
    expect(k4.width * k4.height).toBeLessThanOrEqual(DIFF_MAX_PIXELS);
    expect(k4.width / k4.height).toBeCloseTo(16 / 9, 2);
    expect(diffSize(0, 0)).toEqual({ width: 1, height: 1 });
  });

  test("absDiff writes per-channel deltas and counts changed pixels", () => {
    const a = new Uint8ClampedArray([10, 20, 30, 255, 100, 100, 100, 255]);
    const b = new Uint8ClampedArray([12, 18, 30, 0, 200, 50, 100, 255]);
    const out = new Uint8ClampedArray(8);
    const changed = absDiff(a, b, out, 16);
    expect([...out]).toEqual([2, 2, 0, 255, 100, 50, 0, 255]);
    expect(changed).toBe(0.5);
    expect(absDiff(a, a, out)).toBe(0);
  });

  test("clampIndex keeps an index inside the list", () => {
    expect(clampIndex(-1, 3)).toBe(0);
    expect(clampIndex(5, 3)).toBe(2);
    expect(clampIndex(1, 0)).toBe(0);
  });

  test("arrow keys move B, Shift+arrows move A only while comparing", () => {
    expect(progressKeyStep(key("ArrowLeft"), false)).toEqual({ target: "b", delta: -1 });
    expect(progressKeyStep(key("ArrowRight"), true)).toEqual({ target: "b", delta: 1 });
    expect(progressKeyStep(key("ArrowRight", { shiftKey: true }), true)).toEqual({
      target: "a",
      delta: 1,
    });
    expect(progressKeyStep(key("ArrowRight", { shiftKey: true }), false)).toBeNull();
    expect(progressKeyStep(key("ArrowLeft", { ctrlKey: true }), true)).toBeNull();
    expect(progressKeyStep(key("a"), true)).toBeNull();
  });

  test("Escape and Backspace go back to every camera, without modifiers", () => {
    expect(isBackKey(key("Escape"))).toBe(true);
    expect(isBackKey(key("Backspace"))).toBe(true);
    expect(isBackKey(key("Backspace", { metaKey: true }))).toBe(false);
    expect(isBackKey(key("Escape", { shiftKey: true }))).toBe(false);
    expect(isBackKey(key("ArrowLeft"))).toBe(false);
  });

  test("indexAfterDelete keeps a choice on the same still after a delete", () => {
    // Five versions, delete index 2 (four left).
    expect(indexAfterDelete(null, 2, 4)).toBeNull();
    expect(indexAfterDelete(1, 2, 4)).toBe(1);
    expect(indexAfterDelete(3, 2, 4)).toBe(2);
    // The deleted one itself falls to its next neighbour...
    expect(indexAfterDelete(2, 2, 4)).toBe(2);
    // ...or to the new last when it was last.
    expect(indexAfterDelete(4, 4, 4)).toBe(3);
    expect(indexAfterDelete(0, 0, 0)).toBeNull();
  });
});

describe("preview zoom", () => {
  test("five equal steps end at the full preview width", () => {
    expect(
      Array.from({ length: THUMB_ZOOM_STEPS }, (_, step) => previewWidthPercent(step)),
    ).toEqual([40, 55, 70, 85, 100]);
    expect(previewWidthPercent(-1)).toBe(40);
    expect(previewWidthPercent(100)).toBe(100);
  });

  test("the overview grid widens cards with the scale and keeps the max at two columns when wide enough", () => {
    const templates = Array.from({ length: THUMB_ZOOM_STEPS }, (_, step) =>
      overviewGridTemplate(step),
    );
    templates.forEach((template, step) => {
      expect(template).toBe(
        `repeat(auto-fill, minmax(min(100%, ${GRID_CARD_MIN_WIDTH[step]}px), 1fr))`,
      );
    });
    // A 1129px preview column fits two max-width cards with the 16px gap.
    const maxMin = GRID_CARD_MIN_WIDTH[THUMB_ZOOM_STEPS - 1];
    expect(2 * maxMin + 16).toBeLessThanOrEqual(1129);
    expect(2 * GRID_CARD_MIN_WIDTH[THUMB_ZOOM_STEPS - 2] + 16).toBeLessThanOrEqual(1129);
  });

  test("pairs are side by side only at the smallest scale", () => {
    expect(pairPreviewLayout(0, true).className).toBe("grid grid-cols-2");
    expect(pairPreviewLayout(1, true).className).toBe("grid grid-cols-1");
    expect(pairPreviewLayout(THUMB_ZOOM_STEPS - 1, true).className).toBe("grid grid-cols-1");
    expect(pairPreviewLayout(0, false).className).toBe("grid grid-cols-1");
    expect(pairPreviewLayout(3, true).width).toBe("100%");
  });

  test("fitWithin caps width by both container width and available height", () => {
    // Wide image fits the width first.
    expect(fitWithin(1000, 500, 4)).toEqual({ width: 1000, height: 250 });
    // Tall image fits the available height first.
    const tall = fitWithin(1000, 500, 0.5);
    expect(tall.width).toBe(250);
    expect(tall.height).toBe(500);
    expect(fitWithin(1000, 500, 16 / 9).width).toBeCloseTo(888.888, 2);
    expect(fitWithin(0, 500, 2)).toEqual({ width: 0, height: 0 });
    expect(fitWithin(1000, 0, 2)).toEqual({ width: 0, height: 0 });
    expect(fitWithin(1000, 500, Number.NaN).width).toBeGreaterThan(0);
  });

  const key = (k: string, mods: Partial<KeyboardEvent> = {}) => ({
    key: k,
    altKey: false,
    ctrlKey: false,
    metaKey: false,
    ...mods,
  });

  test("clampZoom keeps a stored step inside the slider", () => {
    expect(clampZoom(-3)).toBe(0);
    expect(clampZoom(2)).toBe(2);
    expect(clampZoom(99)).toBe(THUMB_ZOOM_STEPS - 1);
    expect(clampZoom(Number.NaN)).toBe(1);
  });

  test("+ and - step the zoom, but not with Ctrl, Alt or Meta", () => {
    expect(zoomKeyStep(key("+"))).toBe(1);
    expect(zoomKeyStep(key("="))).toBe(1);
    expect(zoomKeyStep(key("-"))).toBe(-1);
    expect(zoomKeyStep(key("+", { ctrlKey: true }))).toBe(0);
    expect(zoomKeyStep(key("-", { metaKey: true }))).toBe(0);
    expect(zoomKeyStep(key("a"))).toBe(0);
  });
});

test("bulk deletion deduplicates by attachment and orders the highest indices first", () => {
  const stills = [0, 2, 4, 5].map((index) => ({
    boardId: 1,
    still: { slug: "a", title: "A", caption: "Shot", index, added: "", group: `v${index}` },
  }));
  const [first, second, third, last] = stills;
  expect(progressDeleteOrder([first, third, first])).toEqual([third, first]);
  const deleted = new Set([first, third].map(stillKey));
  expect(indexAfterDeletes(1, stills, deleted)).toBe(0);
  expect(indexAfterDeletes(3, stills, deleted)).toBe(1);
  expect(indexAfterDeletes(2, stills, deleted)).toBe(1);
  expect(indexAfterDeletes(1, [second, last], deleted)).toBe(1);
});
