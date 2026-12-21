import { clampZoom } from "./progress/helpers";

// Compare-mode helpers for the Progress view: picking the A/B pair and
// computing a per-pixel difference between two stills. The pixel work runs in
// progressDiff.worker.ts so a pair of 4K stills never blocks the UI; the pure
// parts live here so unit tests can cover them.

export type CompareMode = "single" | "stacked" | "wipe" | "diff";

export const COMPARE_MODES: { mode: CompareMode; label: string }[] = [
  { mode: "single", label: "Single" },
  { mode: "stacked", label: "Stacked" },
  { mode: "wipe", label: "Wipe" },
  { mode: "diff", label: "Difference" },
];

// Preview scale is a column count: each step adds or removes one column, from
// five at the smallest scale to one at the largest. Each card takes
// (row width - gaps) / columns, so the cards fill a row. A minimum width keeps
// cards usable in a very narrow window, which then fits fewer columns than the
// step asks for.
// See REGRESSIONS.md: "Progress scale changes only the preview images".
const GRID_COLUMNS = [5, 4, 3, 2, 1] as const;
export const GRID_CARD_MIN_WIDTH = 120;
export const GRID_CARD_GAP = 16;

export function previewColumns(step: number): number {
  return GRID_COLUMNS[clampZoom(step)];
}

// Flex basis for one overview card: the scale's share of the row, never below
// a usable minimum. Cards do not grow, so a partial last row keeps the same
// card width as a full one.
export function overviewCardBasis(zoom: number): string {
  const columns = previewColumns(zoom);
  const gaps = (columns - 1) * GRID_CARD_GAP;
  const share = columns === 1 ? "100%" : `calc((100% - ${gaps}px) / ${columns})`;
  return `max(${GRID_CARD_MIN_WIDTH}px, ${share})`;
}

// A pair uses two equal layout slots at the minimum scale.
export function pairPreviewLayout(zoom: number, paired = true) {
  const columns = zoom === 0 && paired;
  return {
    className: columns ? "grid grid-cols-2" : "grid grid-cols-1",
    width: "100%",
  };
}

// Fits an image of `ratio` (width / height) into a box without cropping or
// growing either dimension: the width is capped by both the container width
// and the height the viewport leaves, and the height follows the ratio.
export function fitWithin(
  containerWidth: number,
  containerHeight: number,
  ratio: number,
): { width: number; height: number } {
  const cw = Math.max(0, containerWidth);
  const ch = Math.max(0, containerHeight);
  const r = Number.isFinite(ratio) && ratio > 0 ? ratio : 16 / 9;
  if (cw <= 0 || ch <= 0) return { width: 0, height: 0 };
  const width = Math.min(cw, ch * r);
  return { width, height: width / r };
}

export type DiffStyle = "abs" | "tint";

// The diff is computed at most at this many pixels: a 4K still (8.3 MP) is
// downscaled about 3× per side, which still shows every visible change at the
// size the stage draws it.
export const DIFF_MAX_PIXELS = 1_000_000;

// A channel has to move more than this (0–255) for a pixel to count as
// changed in the summary, so JPEG noise doesn't read as a change.
const CHANGE_THRESHOLD = 16;

export function clampIndex(idx: number, len: number): number {
  if (len <= 0) return 0;
  return Math.max(0, Math.min(len - 1, Math.trunc(idx)));
}

// diffSize scales A's size down to at most maxPixels, keeping its aspect
// ratio. B is always drawn at this same size, which is how B is "scaled to A".
export function diffSize(
  width: number,
  height: number,
  maxPixels: number = DIFF_MAX_PIXELS,
): { width: number; height: number } {
  const w = Math.max(1, Math.round(width));
  const h = Math.max(1, Math.round(height));
  if (w * h <= maxPixels) return { width: w, height: h };
  const scale = Math.sqrt(maxPixels / (w * h));
  return {
    width: Math.max(1, Math.floor(w * scale)),
    height: Math.max(1, Math.floor(h * scale)),
  };
}

// absDiff writes |a − b| per RGB channel into out (opaque), and returns the
// fraction of pixels where any channel moved more than threshold. a, b and
// out are RGBA buffers of the same length.
export function absDiff(
  a: ArrayLike<number>,
  b: ArrayLike<number>,
  out: { [i: number]: number; length: number },
  threshold: number = CHANGE_THRESHOLD,
): number {
  const len = Math.min(a.length, b.length, out.length);
  let changed = 0;
  for (let i = 0; i + 3 < len; i += 4) {
    const dr = Math.abs(a[i] - b[i]);
    const dg = Math.abs(a[i + 1] - b[i + 1]);
    const db = Math.abs(a[i + 2] - b[i + 2]);
    out[i] = dr;
    out[i + 1] = dg;
    out[i + 2] = db;
    out[i + 3] = 255;
    if (dr > threshold || dg > threshold || db > threshold) changed++;
  }
  const pixels = Math.floor(len / 4);
  return pixels === 0 ? 0 : changed / pixels;
}

export type PairDiff = {
  width: number;
  height: number;
  // RGBA, |a − b| per channel.
  data: Uint8ClampedArray<ArrayBuffer>;
  // Fraction of pixels that changed by more than CHANGE_THRESHOLD.
  changed: number;
};

async function loadBitmap(url: string): Promise<ImageBitmap> {
  const res = await fetch(url);
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  return createImageBitmap(await res.blob());
}

function pixelsOf(bitmap: ImageBitmap, width: number, height: number): Uint8ClampedArray {
  const canvas = new OffscreenCanvas(width, height);
  const ctx = canvas.getContext("2d", { willReadFrequently: true });
  if (!ctx) throw new Error("no 2d context");
  ctx.imageSmoothingQuality = "medium";
  ctx.drawImage(bitmap, 0, 0, width, height);
  return ctx.getImageData(0, 0, width, height).data;
}

// computePairDiff fetches both stills, scales B to A's size (downscaled to
// DIFF_MAX_PIXELS) and returns their difference. It runs in the worker, or on
// the main thread where workers are unavailable.
export async function computePairDiff(urlA: string, urlB: string): Promise<PairDiff> {
  const [a, b] = await Promise.all([loadBitmap(urlA), loadBitmap(urlB)]);
  try {
    const { width, height } = diffSize(a.width, a.height);
    const pa = pixelsOf(a, width, height);
    const pb = pixelsOf(b, width, height);
    const data = new Uint8ClampedArray(width * height * 4);
    const changed = absDiff(pa, pb, data);
    return { width, height, data, changed };
  } finally {
    a.close();
    b.close();
  }
}

// A small LRU so stepping back and forth between pairs reuses earlier diffs.
const DIFF_CACHE_SIZE = 8;
const diffCache = new Map<string, Promise<PairDiff>>();

let worker: Worker | null | undefined;
let nextRequest = 1;
const pending = new Map<number, { resolve: (d: PairDiff) => void; reject: (e: Error) => void }>();

type WorkerReply = { id: number; diff?: PairDiff; error?: string };

function diffWorker(): Worker | null {
  if (worker !== undefined) return worker;
  try {
    if (typeof Worker === "undefined" || typeof OffscreenCanvas === "undefined") {
      worker = null;
      return worker;
    }
    worker = new Worker(new URL("./progressDiff.worker.ts", import.meta.url), { type: "module" });
    worker.onmessage = (e: MessageEvent<WorkerReply>) => {
      const p = pending.get(e.data.id);
      if (!p) return;
      pending.delete(e.data.id);
      if (e.data.diff) p.resolve(e.data.diff);
      else p.reject(new Error(e.data.error ?? "diff failed"));
    };
    worker.onerror = () => {
      for (const p of pending.values()) p.reject(new Error("diff worker failed"));
      pending.clear();
      worker?.terminate();
      worker = null;
    };
  } catch {
    worker = null;
  }
  return worker;
}

function runDiff(urlA: string, urlB: string): Promise<PairDiff> {
  const w = diffWorker();
  if (!w) return computePairDiff(urlA, urlB);
  const id = nextRequest++;
  return new Promise((resolve, reject) => {
    pending.set(id, { resolve, reject });
    w.postMessage({ id, urlA, urlB });
  });
}

// pairDiff returns the cached difference of A and B, computing it once.
export function pairDiff(urlA: string, urlB: string): Promise<PairDiff> {
  const key = `${urlA}\n${urlB}`;
  const hit = diffCache.get(key);
  if (hit) {
    diffCache.delete(key);
    diffCache.set(key, hit);
    return hit;
  }
  const p = runDiff(urlA, urlB);
  diffCache.set(key, p);
  p.catch(() => diffCache.delete(key));
  while (diffCache.size > DIFF_CACHE_SIZE) {
    const oldest = diffCache.keys().next().value;
    if (oldest === undefined) break;
    diffCache.delete(oldest);
  }
  return p;
}
