import { attachmentUrl, type ProgressStill } from "@/api/client";

export type BoardProgressStill = {
  boardId: number;
  still: ProgressStill;
};

export function formatShortDate(iso: string): string {
  const datePart = iso.split("T")[0]?.trim() ?? "";
  const [year, month, day] = datePart.split("-");
  const monthIdx = Number(month) - 1;
  const dayNum = Number(day);
  if (
    !year ||
    !month ||
    !day ||
    !Number.isInteger(monthIdx) ||
    monthIdx < 0 ||
    monthIdx > 11 ||
    !Number.isFinite(dayNum)
  ) {
    return "";
  }
  const months = [
    "Jan",
    "Feb",
    "Mar",
    "Apr",
    "May",
    "Jun",
    "Jul",
    "Aug",
    "Sep",
    "Oct",
    "Nov",
    "Dec",
  ];
  return `${months[monthIdx]} ${dayNum}, ${year}`;
}

export function versionLabel(still: ProgressStill, idx: number): string {
  const trimmed = still.group?.trim();
  return trimmed ? trimmed : `v${idx + 1}`;
}

export type CaptionGroup = {
  key: string;
  label: string;
  items: BoardProgressStill[];
};

export function groupByCaption(stills: BoardProgressStill[]): CaptionGroup[] {
  const map = new Map<string, CaptionGroup>();
  for (const item of stills) {
    const label = item.still.caption.trim();
    const key = label.toLowerCase();
    if (!key) continue;
    const existing = map.get(key);
    if (existing) {
      existing.items.push(item);
    } else {
      map.set(key, { key, label, items: [item] });
    }
  }
  // Cameras are listed newest first by their latest still; items stay in
  // timeline order so a camera's first and last versions keep their meaning.
  const latest = (group: CaptionGroup): number => {
    let max = -Infinity;
    for (const item of group.items) {
      const ms = Date.parse(item.still.added);
      if (!Number.isNaN(ms) && ms > max) max = ms;
    }
    return Number.isFinite(max) ? max : 0;
  };
  return [...map.values()].sort((a, b) => latest(b) - latest(a));
}

export function stillKey(item: BoardProgressStill): string {
  return JSON.stringify([
    item.boardId,
    item.still.slug,
    item.still.index,
    item.still.added,
    item.still.caption,
    item.still.group,
  ]);
}

// visibleStills drops stills whose image failed to load. The server already
// leaves out stills whose file is gone; this covers one removed after the list
// was fetched, so the timeline never shows a broken tile.
export function visibleStills(
  stills: BoardProgressStill[],
  broken: ReadonlySet<string>,
): BoardProgressStill[] {
  if (broken.size === 0) return stills;
  return stills.filter((item) => !broken.has(stillKey(item)));
}

// progressKeyStep maps a keydown to the step it makes in the Progress detail
// view: Left/Right move the shown version (B in compare mode), and with Shift
// in compare mode they move A instead. null means the key is not ours.
export function progressKeyStep(
  e: { key: string; shiftKey: boolean; altKey: boolean; ctrlKey: boolean; metaKey: boolean },
  comparing: boolean,
): { target: "a" | "b"; delta: number } | null {
  if (e.altKey || e.ctrlKey || e.metaKey) return null;
  const delta = e.key === "ArrowLeft" ? -1 : e.key === "ArrowRight" ? 1 : 0;
  if (delta === 0) return null;
  if (e.shiftKey && !comparing) return null;
  return { target: e.shiftKey ? "a" : "b", delta };
}

// indexAfterDelete keeps a chosen version pointing at the same still after
// the still at `deleted` leaves a list that now has `length` items: later ones
// shift down one, and the deleted one falls to its next neighbour (or the new
// last). null (the default) stays null.
export function indexAfterDelete(
  selected: number | null,
  deleted: number,
  length: number,
): number | null {
  if (selected == null || length <= 0) return null;
  const idx = selected > deleted ? selected - 1 : selected;
  return Math.max(0, Math.min(idx, length - 1));
}

// Five preview column counts, persisted as a zero-based slider step.
export const THUMB_ZOOM_STEPS = 5;
export const DEFAULT_THUMB_ZOOM = 1;

export function clampZoom(step: number): number {
  if (!Number.isFinite(step)) return DEFAULT_THUMB_ZOOM;
  return Math.max(0, Math.min(THUMB_ZOOM_STEPS - 1, Math.round(step)));
}

// zoomKeyStep maps + (or =) and - to a zoom step; anything else, or any
// modifier but the Shift that types +, is 0.
export function zoomKeyStep(
  e: Pick<KeyboardEvent, "key" | "altKey" | "ctrlKey" | "metaKey">,
): number {
  if (e.altKey || e.ctrlKey || e.metaKey) return 0;
  if (e.key === "+" || e.key === "=") return 1;
  if (e.key === "-" || e.key === "_") return -1;
  return 0;
}

// isBackKey reports whether a key leaves one camera for every camera:
// Escape or Backspace with no modifier.
export function isBackKey(
  e: Pick<KeyboardEvent, "key" | "altKey" | "ctrlKey" | "metaKey" | "shiftKey">,
): boolean {
  if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return false;
  return e.key === "Escape" || e.key === "Backspace";
}

// Fixed server-side thumbnail width buckets (matches internal/api/thumbs.go).
export const THUMB_WIDTHS = [160, 320, 640, 960, 1280] as const;

// Number of camera groups rendered per batch in the overview grid.
export const GRID_BATCH_SIZE = 16;

// Fixed CSS widths for the sidebar thumbnail (w-16) and filmstrip frame (w-44).
export const SIDEBAR_THUMB_CSS_WIDTH = 64;
export const FILMSTRIP_THUMB_CSS_WIDTH = 176;

function devicePixelRatioOrOne(dpr?: number): number {
  if (typeof dpr === "number" && Number.isFinite(dpr) && dpr > 0) return dpr;
  if (typeof window !== "undefined" && Number.isFinite(window.devicePixelRatio)) {
    return Math.max(1, window.devicePixelRatio);
  }
  return 1;
}

// thumbBucket picks the smallest fixed server width bucket that stays sharp
// for an image rendered at cssWidth on the given device pixel ratio.
export function thumbBucket(cssWidth: number, dpr?: number): number {
  const needed = Math.ceil(Math.max(1, cssWidth) * devicePixelRatioOrOne(dpr));
  for (const w of THUMB_WIDTHS) {
    if (needed <= w) return w;
  }
  return THUMB_WIDTHS[THUMB_WIDTHS.length - 1];
}

// initialVisibleGroups ensures the first batch is shown while also revealing
// lastIdx when returning from a camera opened via the sidebar.
export function initialVisibleGroups(
  total: number,
  lastIdx: number,
  batchSize: number = GRID_BATCH_SIZE,
): number {
  const target = Math.max(batchSize, lastIdx >= 0 ? lastIdx + 1 : batchSize);
  return Math.min(total, target);
}

// gridCardImageCssWidth estimates the rendered CSS width of one still inside a
// camera grid card, matching the Tailwind layout in Cameras.tsx (p-3 + border,
// gap-2 for side-by-side pairs at zoom 0).
export function gridCardImageCssWidth(
  containerWidth: number,
  columns: number,
  paired: boolean,
  gap: number = 16,
): number {
  const cols = Math.max(1, columns);
  const avail = Math.max(120, containerWidth);
  const cardWidth = Math.max(120, (avail - (cols - 1) * gap) / cols);
  // Card has p-3 (12px each side) + 1px border each side = 26px.
  const inner = Math.max(64, cardWidth - 26);
  return paired ? Math.max(32, (inner - 8) / 2) : inner;
}

function versionToken(item: BoardProgressStill): string {
  return item.still.hash || stillKey(item);
}

// Attachment URLs are indexed, so a deletion can move a different still to
// the same URL. Prefer the server's content hash so unchanged originals and
// thumbnails can be cached immutably while replaced/shifted stills never reuse
// a stale entry.
export function stillUrl(item: BoardProgressStill): string {
  const url = attachmentUrl(item.boardId, item.still.slug, item.still.index);
  return `${url}?v=${encodeURIComponent(versionToken(item))}`;
}

export function isVideoStill(still: ProgressStill): boolean {
  return still.media === "video";
}

export function isAnimatedStill(still: ProgressStill): boolean {
  return still.media === "animated";
}

export function isClipStill(still: ProgressStill): boolean {
  return isVideoStill(still) || isAnimatedStill(still);
}

// stillThumbUrl returns the downscaled thumbnail URL for a still or animated
// GIF/WebP rendered at cssWidth logical pixels (sharp for the current
// devicePixelRatio). Video clips are never thumbnailed server-side, so return
// their versioned clip URL as-is. Adding thumb=1 tells the server to refuse
// falling back to a large original when no thumbnail can be made.
export function stillThumbUrl(item: BoardProgressStill, cssWidth: number, dpr?: number): string {
  if (isVideoStill(item.still)) {
    return stillUrl(item);
  }
  const url = attachmentUrl(item.boardId, item.still.slug, item.still.index);
  const w = thumbBucket(cssWidth, dpr);
  return `${url}?w=${w}&v=${encodeURIComponent(versionToken(item))}&thumb=1`;
}

// Attachment indices are ticket-wide and shift on delete. Delete highest
// indices first, regardless of camera grouping or the order boxes were ticked.
export function progressDeleteOrder(items: readonly BoardProgressStill[]): BoardProgressStill[] {
  const unique = new Map(items.map((item) => [stillKey(item), item]));
  return [...unique.values()].sort((a, b) => b.still.index - a.still.index);
}

export function indexAfterDeletes(
  selected: number | null,
  items: readonly BoardProgressStill[],
  deleted: ReadonlySet<string>,
): number | null {
  let length = items.length;
  for (let idx = length - 1; idx >= 0; idx--) {
    if (deleted.has(stillKey(items[idx]))) {
      selected = indexAfterDelete(selected, idx, --length);
    }
  }
  return selected;
}
