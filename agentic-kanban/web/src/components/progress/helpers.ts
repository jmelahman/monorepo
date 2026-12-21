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

// Attachment URLs are indexed, so a deletion can move a different still to
// the same URL. Include caption and version as well as the added time: two
// stills can be attached within the same second.
export function stillUrl(item: BoardProgressStill): string {
  const url = attachmentUrl(item.boardId, item.still.slug, item.still.index);
  return `${url}?v=${encodeURIComponent(stillKey(item))}`;
}

// Attachment indices are ticket-wide and shift on delete. Delete highest
// indices first, regardless of camera grouping or the order boxes were ticked.
// See REGRESSIONS.md: "Bulk progress deletion must work from the highest index down".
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
