import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, attachmentUrl, type ProgressStill } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { TrashIcon } from "@/icons";
import { readProgressZoom, writeProgressZoom } from "@/storage";
import { useToast } from "@/toast";
import { ConfirmModal } from "@/components/Modal";
import {
  clampIndex,
  COMPARE_MODES,
  pairDiff,
  type CompareMode,
  type DiffStyle,
  type PairDiff,
} from "@/components/progressCompare";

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
  return [...map.values()];
}

export function stillKey(item: BoardProgressStill): string {
  return `${item.boardId}-${item.still.slug}-${item.still.index}-${item.still.added}`;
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

function isTypingTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  if (target.isContentEditable) return true;
  const tag = target.tagName;
  return tag === "INPUT" || tag === "SELECT" || tag === "TEXTAREA";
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

// Thumbnail zoom, like a file browser's: a handful of steps from compact
// to large, shared by the camera sidebar, the grid and the filmstrip.
export const THUMB_ZOOM_STEPS = 5;
export const DEFAULT_THUMB_ZOOM = 1;
const SIDEBAR_THUMB_W = [48, 64, 96, 144, 208];
const FILM_THUMB_W = [128, 176, 224, 288, 352];
const GRID_CARD_MIN = [300, 420, 520, 640, 780];
// From this step the sidebar puts each thumbnail above its text.
const SIDEBAR_STACK_ZOOM = 3;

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

// LastCamera is where a camera was left: its shown version and A.
type LastCamera = { key: string; version: number | null; a: number | null };

// PendingDelete is the still a delete was asked for, with its place in the
// shot's versions at that moment.
type PendingDelete = { item: BoardProgressStill; idx: number; name: string; count: number };

const BTN =
  "h-8 border border-border-strong bg-surface px-3 font-mono text-[12px] text-fg hover:border-fg disabled:cursor-default disabled:opacity-50";

export function ProgressView({
  stills,
  currentSlug,
}: {
  stills: BoardProgressStill[];
  currentSlug?: string;
}) {
  const [broken, setBroken] = useState<ReadonlySet<string>>(() => new Set());
  const markBroken = (item: BoardProgressStill) => {
    const key = stillKey(item);
    setBroken((prev) => (prev.has(key) ? prev : new Set(prev).add(key)));
  };
  const shown = useMemo(() => visibleStills(stills, broken), [stills, broken]);
  const groups = useMemo(() => groupByCaption(shown), [shown]);
  // The open camera; null shows every camera. A ticket's own Progress
  // opens on the camera its stills belong to.
  const [chosenKey, setChosenKey] = useState<string | null>(() =>
    currentSlug
      ? (groups.find((g) => g.items.some((i) => i.still.slug === currentSlug))?.key ?? null)
      : null,
  );
  // The camera last left with "← All cameras", so reopening it shows the
  // same image and the overview can point at it.
  const [lastCamera, setLastCamera] = useState<LastCamera | null>(null);
  const [selectedVersionIdx, setSelectedVersionIdx] = useState<number | null>(null);
  const [compareAIdx, setCompareAIdx] = useState<number | null>(null);
  const [mode, setMode] = useState<CompareMode>("single");
  const [wipe, setWipe] = useState(50);
  const [diffStyle, setDiffStyle] = useState<DiffStyle>("abs");
  const [gain, setGain] = useState(4);
  const [pendingDelete, setPendingDelete] = useState<PendingDelete | null>(null);
  const [zoom, setZoomState] = useState(() => clampZoom(readProgressZoom() ?? DEFAULT_THUMB_ZOOM));
  const zoomBy = (delta: number) =>
    setZoomState((z) => {
      const next = clampZoom(z + delta);
      if (next !== z) writeProgressZoom(next);
      return next;
    });
  const setZoom = (step: number) => zoomBy(step - zoom);

  // Ctrl+scroll anywhere in the view, and + / - from the keyboard, zoom
  // the thumbnails. The wheel listener isn't passive, so Ctrl+scroll
  // doesn't zoom the page as well.
  const rootRef = useRef<HTMLDivElement>(null);
  const hasGroups = groups.length > 0;
  useEffect(() => {
    const el = rootRef.current;
    if (!el) return;
    let acc = 0;
    const onWheel = (e: WheelEvent) => {
      if (!e.ctrlKey) return;
      e.preventDefault();
      acc += e.deltaY;
      if (Math.abs(acc) < 40) return;
      zoomBy(acc < 0 ? 1 : -1);
      acc = 0;
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || isTypingTarget(e.target)) return;
      if (e.target instanceof Element && e.target.closest('[role="dialog"]')) return;
      const d = zoomKeyStep(e);
      if (!d) return;
      e.preventDefault();
      zoomBy(d);
    };
    el.addEventListener("wheel", onWheel, { passive: false });
    window.addEventListener("keydown", onKey);
    return () => {
      el.removeEventListener("wheel", onWheel);
      window.removeEventListener("keydown", onKey);
    };
  }, [hasGroups]);
  const qc = useQueryClient();
  const { push } = useToast();
  const deleteMut = useMutation({
    mutationFn: ({ item }: PendingDelete) =>
      api.deleteFileAttachment(item.boardId, item.still.slug, item.still.index),
    onSuccess: async (_t, { item, idx, name, count }) => {
      // Other stills of the ticket shift index, so wait for the fresh list
      // before another delete can be asked for.
      await Promise.all([
        qc.invalidateQueries({ queryKey: queryKeys.progress(item.boardId) }),
        qc.invalidateQueries({ queryKey: queryKeys.fileTicket(item.boardId, item.still.slug) }),
      ]);
      const left = count - 1;
      setSelectedVersionIdx((v) => indexAfterDelete(v, idx, left));
      setCompareAIdx((a) => indexAfterDelete(a, idx, left));
      setPendingDelete(null);
      push("success", `Deleted ${name} of ${item.still.caption}.`);
    },
  });
  const askDelete = (idx: number) => {
    const item = items[idx];
    if (item) {
      setPendingDelete({ item, idx, name: versionLabel(item.still, idx), count: items.length });
    }
  };

  const activeGroup = (chosenKey != null && groups.find((g) => g.key === chosenKey)) || null;
  const items = activeGroup?.items ?? [];
  // The shown version, which is B in compare mode: the latest by default.
  const versionIdx =
    selectedVersionIdx != null && selectedVersionIdx >= 0 && selectedVersionIdx < items.length
      ? selectedVersionIdx
      : items.length - 1;
  // A defaults to the first version.
  const aIdx =
    compareAIdx != null && compareAIdx >= 0 && compareAIdx < items.length ? compareAIdx : 0;
  const comparing = mode !== "single" && items.length > 1;

  const selectVersion = (idx: number) => setSelectedVersionIdx(clampIndex(idx, items.length));
  const selectA = (idx: number) => setCompareAIdx(clampIndex(idx, items.length));

  const openCamera = (key: string | null) => {
    const restore = key != null && lastCamera?.key === key ? lastCamera : null;
    setChosenKey(key);
    setSelectedVersionIdx(restore?.version ?? null);
    setCompareAIdx(restore?.a ?? null);
  };
  const backToAll = () => {
    if (!activeGroup) return;
    setLastCamera({ key: activeGroup.key, version: versionIdx, a: compareAIdx });
    setChosenKey(null);
  };

  // Arrow keys step through versions from anywhere on the page except text
  // fields and the sliders, which handle arrows themselves.
  // Escape and Backspace go back to every camera.
  const itemCount = items.length;
  const activeKey = activeGroup?.key ?? null;
  const modalOpen = pendingDelete != null;
  useEffect(() => {
    if (activeKey == null) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || modalOpen || isTypingTarget(e.target)) return;
      if (isBackKey(e)) {
        e.preventDefault();
        setLastCamera({ key: activeKey, version: versionIdx, a: compareAIdx });
        setChosenKey(null);
        return;
      }
      const step = progressKeyStep(e, comparing);
      if (!step) return;
      e.preventDefault();
      if (step.target === "a") setCompareAIdx(clampIndex(aIdx + step.delta, itemCount));
      else setSelectedVersionIdx(clampIndex(versionIdx + step.delta, itemCount));
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [activeKey, modalOpen, comparing, aIdx, compareAIdx, versionIdx, itemCount]);

  if (groups.length === 0) {
    return (
      <div className="flex h-full items-center justify-center bg-bg px-7 py-6">
        <div className="w-full max-w-xl space-y-3 font-mono text-[13px] leading-relaxed text-fg-dim">
          <p>
            No progress yet. When a ticket attaches stills of the same view (for example the coast
            descent) across versions, they line up here as a timeline.
          </p>
          <p>
            Attach images to a ticket with the same <code className="text-fg-muted">caption</code>{" "}
            (and a <code className="text-fg-muted">group</code> per version, e.g.{" "}
            <code className="text-fg-muted">
              kanban files attach SLUG PATH --caption &quot;coast descent&quot; --group v12
            </code>
            ).
          </p>
        </div>
      </div>
    );
  }

  // Only read in the detail view, where items is never empty.
  const chosen = items[versionIdx] as BoardProgressStill;
  const chosenName = chosen ? versionLabel(chosen.still, versionIdx) : "";
  const formattedDate = chosen ? formatShortDate(chosen.still.added) : "";
  const aItem = items[aIdx] as BoardProgressStill;
  const aName = aItem ? versionLabel(aItem.still, aIdx) : "";

  return (
    <div ref={rootRef} className="flex h-full min-h-0 bg-bg">
      <CameraSidebar
        groups={groups}
        activeKey={activeGroup?.key ?? null}
        onOpen={openCamera}
        onBroken={markBroken}
        zoom={zoom}
        onZoom={setZoom}
      />
      {activeGroup ? (
        <div className="flex min-w-0 flex-1 flex-col gap-4 overflow-y-auto px-7 py-6">
          <div className="flex flex-wrap items-baseline gap-3.5">
            <button
              type="button"
              onClick={backToAll}
              title="Back to every camera (Esc or Backspace)"
              className={`${BTN} self-center`}
            >
              ← All cameras
            </button>
            <h1 className="m-0 text-[20px] font-medium text-fg">{activeGroup.label}</h1>
            <span className="text-[13px] text-fg-muted">the same camera, every version</span>
          </div>

          {items.length > 1 && (
            <div className="flex flex-wrap items-center gap-3">
              <fieldset aria-label="Compare mode" className="m-0 flex border-0 p-0">
                {COMPARE_MODES.map(({ mode: m, label }) => (
                  <button
                    key={m}
                    type="button"
                    aria-pressed={mode === m}
                    onClick={() => setMode(m)}
                    className={`-ml-px h-8 border px-3 font-mono text-[12px] first:ml-0 ${
                      mode === m
                        ? "relative z-10 border-fg bg-fg text-bg"
                        : "border-border-strong bg-surface text-fg-muted hover:text-fg"
                    }`}
                  >
                    {label}
                  </button>
                ))}
              </fieldset>
              {comparing && (
                <>
                  <VersionPicker label="A" items={items} value={aIdx} onChange={selectA} />
                  <button
                    type="button"
                    aria-label="Swap A and B"
                    title="Swap A and B"
                    onClick={() => {
                      setCompareAIdx(versionIdx);
                      setSelectedVersionIdx(aIdx);
                    }}
                    className={BTN}
                  >
                    ⇄
                  </button>
                  <VersionPicker
                    label="B"
                    items={items}
                    value={versionIdx}
                    onChange={selectVersion}
                  />
                </>
              )}
              {comparing && mode === "diff" && (
                <>
                  <fieldset aria-label="Difference style" className="m-0 flex border-0 p-0">
                    {(
                      [
                        ["abs", "Delta"],
                        ["tint", "Tint over B"],
                      ] as const
                    ).map(([s, label]) => (
                      <button
                        key={s}
                        type="button"
                        aria-pressed={diffStyle === s}
                        onClick={() => setDiffStyle(s)}
                        className={`-ml-px h-8 border px-3 font-mono text-[12px] first:ml-0 ${
                          diffStyle === s
                            ? "relative z-10 border-fg text-fg"
                            : "border-border-strong bg-surface text-fg-muted hover:text-fg"
                        }`}
                      >
                        {label}
                      </button>
                    ))}
                  </fieldset>
                  <label className="flex items-center gap-2 font-mono text-[12px] text-fg-muted">
                    Amplify
                    <input
                      type="range"
                      aria-label="Amplify difference"
                      min={1}
                      max={16}
                      step={1}
                      value={gain}
                      onChange={(e) => setGain(Number(e.target.value))}
                      className="h-1 w-28 cursor-pointer [accent-color:var(--color-fg)]"
                    />
                    <span className="w-7 text-fg-dim">×{gain}</span>
                  </label>
                </>
              )}
              {comparing && mode === "wipe" && (
                <label className="flex items-center gap-2 font-mono text-[12px] text-fg-muted">
                  Wipe
                  <input
                    type="range"
                    aria-label="Wipe position"
                    min={0}
                    max={100}
                    step={1}
                    value={wipe}
                    onChange={(e) => setWipe(Number(e.target.value))}
                    className="h-1 w-32 cursor-pointer [accent-color:var(--color-fg)]"
                  />
                </label>
              )}
            </div>
          )}

          <div className="flex flex-wrap items-start gap-5">
            {comparing ? (
              <CompareStage
                mode={mode}
                a={aItem}
                aName={aName}
                b={chosen}
                bName={chosenName}
                wipe={wipe}
                onWipe={setWipe}
                diffStyle={diffStyle}
                gain={gain}
                onBroken={markBroken}
              />
            ) : (
              <div className="group relative aspect-video min-w-0 max-w-[900px] flex-1 shrink-0 overflow-hidden border border-border bg-bg">
                <img
                  src={stillUrl(chosen)}
                  alt={`${chosen.still.caption} (${chosenName})`}
                  onError={() => markBroken(chosen)}
                  className="h-full w-full object-contain"
                />
                <div className="pointer-events-none absolute inset-x-0 bottom-0 bg-gradient-to-t from-black/75 via-black/30 to-transparent px-3 pb-2.5 pt-6 font-mono text-sm text-fg-soft">
                  {chosenName}
                </div>
                {items.length > 1 && (
                  <>
                    <StageNav
                      side="prev"
                      disabled={versionIdx <= 0}
                      onClick={() => selectVersion(versionIdx - 1)}
                    />
                    <StageNav
                      side="next"
                      disabled={versionIdx + 1 >= items.length}
                      onClick={() => selectVersion(versionIdx + 1)}
                    />
                  </>
                )}
              </div>
            )}

            <div className="ml-auto w-[280px] shrink-0 pt-1">
              <div className="font-mono text-[13px] text-fg-muted">
                {comparing ? `${aName} → ${chosenName}` : chosenName}
              </div>
              <div className="mt-1 text-[18px] leading-snug text-fg">{chosen.still.title}</div>
              {formattedDate && (
                <div className="mt-2 font-mono text-[12px] text-fg-dim">{formattedDate}</div>
              )}
              {chosen.still.slug && (
                <div className="mt-1 break-all font-mono text-[12px] text-fg-dim">
                  {chosen.still.slug}
                </div>
              )}
              {items.length > 1 && (
                <div className="mt-3 flex gap-2">
                  <button
                    type="button"
                    onClick={() => selectVersion(versionIdx - 1)}
                    disabled={versionIdx <= 0}
                    className={BTN}
                  >
                    ← {comparing ? "B" : "Prev"}
                  </button>
                  <button
                    type="button"
                    onClick={() => selectVersion(versionIdx + 1)}
                    disabled={versionIdx + 1 >= items.length}
                    className={BTN}
                  >
                    {comparing ? "B" : "Next"} →
                  </button>
                </div>
              )}
              <button
                type="button"
                onClick={() => askDelete(versionIdx)}
                className={`${BTN} mt-3 inline-flex items-center gap-1.5 text-fg-muted hover:border-danger hover:text-danger`}
              >
                <TrashIcon size={12} /> Delete {comparing ? `B (${chosenName})` : "still"}
              </button>
              {items.length > 1 && (
                <p className="mt-3 font-mono text-[11px] leading-relaxed text-fg-dim">
                  {comparing
                    ? "← → change B · Shift+← → change A · click a frame for B, Shift+click for A"
                    : "← → step through versions"}
                </p>
              )}
            </div>
          </div>

          {items.length > 1 && (
            <div className="flex items-center gap-3">
              <span className="shrink-0 pt-0.5 font-mono text-[11px] uppercase tracking-[0.08em] text-fg-muted">
                Timeline
              </span>
              <input
                type="range"
                aria-label="Timeline"
                min={0}
                max={items.length - 1}
                step={1}
                value={versionIdx}
                onChange={(e) => selectVersion(Number(e.target.value))}
                className="h-1 min-w-0 flex-1 cursor-pointer [accent-color:var(--color-fg)]"
              />
              <span className="shrink-0 font-mono text-[12px] text-fg-dim">
                {versionIdx + 1} / {items.length}
              </span>
            </div>
          )}

          <Filmstrip
            items={items}
            current={versionIdx}
            compareA={comparing ? aIdx : null}
            onSelect={(idx, shift) => (comparing && shift ? selectA(idx) : selectVersion(idx))}
            onDelete={askDelete}
            onBroken={markBroken}
            zoom={zoom}
          />
        </div>
      ) : (
        <CameraGrid
          groups={groups}
          lastKey={lastCamera?.key ?? null}
          onOpen={openCamera}
          onBroken={markBroken}
          zoom={zoom}
        />
      )}

      <ConfirmModal
        open={pendingDelete != null}
        onClose={() => {
          setPendingDelete(null);
          deleteMut.reset();
        }}
        title="Delete screenshot"
        description={
          pendingDelete && (
            <>
              Delete <span className="font-medium">{pendingDelete.name}</span> of{" "}
              <span className="font-medium">{pendingDelete.item.still.caption}</span> from{" "}
              <span className="font-mono">{pendingDelete.item.still.slug}</span>?
            </>
          )
        }
        consequence={
          <>
            {pendingDelete && (
              <img
                src={stillUrl(pendingDelete.item)}
                alt=""
                className="mb-2 block aspect-video w-full border border-border bg-black object-contain"
              />
            )}
            It is removed from the ticket and from Progress, and the server's stored copy is
            deleted. The original file in a repo or worktree is left alone.
          </>
        }
        onConfirm={() => pendingDelete && deleteMut.mutate(pendingDelete)}
        confirmLabel="delete screenshot"
        confirmPendingLabel="deleting…"
        pending={deleteMut.isPending}
      />
    </div>
  );
}

// stillUrl carries the still's added time because attachment URLs are by
// index: deleting a still shifts later ones down, and the browser must not
// serve the deleted image (cached for a minute) under its old index.
function stillUrl(item: BoardProgressStill): string {
  const url = attachmentUrl(item.boardId, item.still.slug, item.still.index);
  return `${url}?v=${encodeURIComponent(item.still.added)}`;
}

// CameraSidebar lists "All cameras" then every camera with its latest still.
// It stays mounted across the overview and a camera's timeline, and its
// rows are keyed by camera, so choosing one keeps the list's scroll.
function CameraSidebar({
  groups,
  activeKey,
  onOpen,
  onBroken,
  zoom,
  onZoom,
}: {
  groups: CaptionGroup[];
  activeKey: string | null;
  onOpen: (key: string | null) => void;
  onBroken: (item: BoardProgressStill) => void;
  zoom: number;
  onZoom: (step: number) => void;
}) {
  // Zooming changes every row's height: keep the list at the same point
  // of its length, so the rows in view stay in view.
  const listRef = useRef<HTMLUListElement>(null);
  const scrollRatio = useRef(0);
  const onScroll = () => {
    const el = listRef.current;
    if (!el) return;
    const max = el.scrollHeight - el.clientHeight;
    scrollRatio.current = max > 0 ? el.scrollTop / max : 0;
  };
  useLayoutEffect(() => {
    const el = listRef.current;
    if (el) el.scrollTop = scrollRatio.current * (el.scrollHeight - el.clientHeight);
  }, [zoom]);
  const thumbW = SIDEBAR_THUMB_W[zoom] ?? 64;
  const stacked = zoom >= SIDEBAR_STACK_ZOOM;
  return (
    <nav
      aria-label="Cameras"
      className="hidden w-60 shrink-0 flex-col border-r border-border bg-bg md:flex"
    >
      <div className="flex h-11 shrink-0 items-center border-b border-border px-4 font-mono text-[11px] uppercase tracking-[0.08em] text-fg-muted">
        Cameras
      </div>
      <ul
        ref={listRef}
        onScroll={onScroll}
        aria-label="Camera list"
        className="m-0 min-h-0 flex-1 list-none overflow-y-auto p-0 py-2 [scrollbar-width:thin]"
      >
        <li>
          <SidebarRow
            selected={activeKey == null}
            onClick={() => onOpen(null)}
            title="All cameras"
            count={plural(groups.length, "camera", "cameras")}
            tile={<span className="text-[18px] text-fg-muted">▦</span>}
            thumbW={thumbW}
            stacked={stacked}
          />
        </li>
        {groups.map((g) => {
          const latest = g.items[g.items.length - 1];
          return (
            <li key={g.key}>
              <SidebarRow
                selected={activeKey === g.key}
                onClick={() => onOpen(g.key)}
                title={g.label}
                count={plural(g.items.length, "version", "versions")}
                thumbW={thumbW}
                stacked={stacked}
                tile={
                  latest && (
                    <img
                      src={stillUrl(latest)}
                      alt=""
                      loading="lazy"
                      onError={() => onBroken(latest)}
                      className="h-full w-full object-contain"
                    />
                  )
                }
              />
            </li>
          );
        })}
      </ul>
      <div className="flex shrink-0 items-center gap-2 border-t border-border px-3 py-2.5">
        <button
          type="button"
          aria-label="Smaller thumbnails"
          title="Smaller thumbnails (−)"
          disabled={zoom <= 0}
          onClick={() => onZoom(zoom - 1)}
          className="h-6 w-6 shrink-0 border border-border-strong bg-surface font-mono text-[13px] leading-none text-fg-muted hover:text-fg disabled:opacity-40"
        >
          −
        </button>
        <input
          type="range"
          aria-label="Thumbnail size"
          title="Thumbnail size (Ctrl+scroll, + / −)"
          min={0}
          max={THUMB_ZOOM_STEPS - 1}
          step={1}
          value={zoom}
          onChange={(e) => onZoom(Number(e.target.value))}
          className="h-1 min-w-0 flex-1 cursor-pointer [accent-color:var(--color-fg)]"
        />
        <button
          type="button"
          aria-label="Larger thumbnails"
          title="Larger thumbnails (+)"
          disabled={zoom >= THUMB_ZOOM_STEPS - 1}
          onClick={() => onZoom(zoom + 1)}
          className="h-6 w-6 shrink-0 border border-border-strong bg-surface font-mono text-[13px] leading-none text-fg-muted hover:text-fg disabled:opacity-40"
        >
          +
        </button>
      </div>
    </nav>
  );
}

function SidebarRow({
  selected,
  onClick,
  title,
  count,
  tile,
  thumbW,
  stacked,
}: {
  selected: boolean;
  onClick: () => void;
  title: string;
  count: string;
  tile: React.ReactNode;
  thumbW: number;
  stacked: boolean;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-current={selected ? "true" : undefined}
      className={`flex w-full gap-2.5 border-l-2 px-3 py-2 text-left ${
        stacked ? "flex-col items-start" : "items-center"
      } ${
        selected
          ? "border-fg bg-surface text-fg"
          : "border-transparent text-fg-muted hover:bg-surface hover:text-fg"
      }`}
    >
      <span
        style={{ width: thumbW }}
        className="flex aspect-video max-w-full shrink-0 items-center justify-center overflow-hidden border border-border bg-[#0a0a0a]"
      >
        {tile}
      </span>
      <span className="w-full min-w-0 flex-1">
        <span className="block truncate text-[14px]">{title}</span>
        <span className="block font-mono text-[11px] text-fg-dim">{count}</span>
      </span>
    </button>
  );
}

// CameraGrid shows every camera's first version beside its latest. The
// camera last left is outlined and scrolled into view.
function CameraGrid({
  groups,
  lastKey,
  onOpen,
  onBroken,
  zoom,
}: {
  groups: CaptionGroup[];
  lastKey: string | null;
  onOpen: (key: string) => void;
  onBroken: (item: BoardProgressStill) => void;
  zoom: number;
}) {
  const lastRef = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    lastRef.current?.scrollIntoView?.({ block: "nearest" });
    lastRef.current?.focus({ preventScroll: true });
  }, []);
  return (
    <div className="flex min-w-0 flex-1 flex-col gap-4 overflow-y-auto px-7 py-6">
      <div className="flex flex-wrap items-baseline gap-3.5">
        <h1 className="m-0 text-[20px] font-medium text-fg">Progress</h1>
        <span className="text-[13px] text-fg-muted">first version | latest, every camera</span>
        <span className="ml-auto font-mono text-[12px] text-fg-dim">
          {plural(groups.length, "camera", "cameras")}
        </span>
      </div>
      <ul
        className="m-0 grid list-none gap-4 p-0"
        style={{
          gridTemplateColumns: `repeat(auto-fill, minmax(min(100%, ${GRID_CARD_MIN[zoom] ?? 420}px), 1fr))`,
        }}
      >
        {groups.map((g) => {
          const first = g.items[0];
          const latest = g.items[g.items.length - 1];
          const isLast = g.key === lastKey;
          return (
            <li key={g.key}>
              <button
                ref={isLast ? lastRef : undefined}
                type="button"
                onClick={() => onOpen(g.key)}
                className={`flex w-full flex-col gap-2.5 border bg-transparent p-3 text-left ${
                  isLast
                    ? "border-fg-muted text-fg"
                    : "border-border text-fg-muted hover:border-border-strong hover:text-fg"
                }`}
              >
                <span className="flex items-baseline gap-2">
                  <span className="min-w-0 flex-1 truncate text-[15px] text-fg">{g.label}</span>
                  <span className="font-mono text-[11px] text-fg-dim">
                    {plural(g.items.length, "version", "versions")}
                  </span>
                </span>
                <span className="grid grid-cols-2 gap-2">
                  {[g.items.length > 1 ? first : null, latest].map((item, i) => (
                    <span
                      // oxlint-disable-next-line no-array-index-key -- fixed before|after slots
                      key={i}
                      className="relative flex aspect-video items-center justify-center overflow-hidden border border-border bg-[#0a0a0a]"
                    >
                      {item ? (
                        <img
                          src={stillUrl(item)}
                          alt={`${g.label} (${versionLabel(item.still, i === 0 ? 0 : g.items.length - 1)})`}
                          loading="lazy"
                          onError={() => onBroken(item)}
                          className="h-full w-full object-contain"
                        />
                      ) : (
                        <span className="font-mono text-[11px] text-fg-dim">one version</span>
                      )}
                      <span className="absolute bottom-1 left-1 bg-black/70 px-1.5 font-mono text-[11px] text-fg-soft">
                        {i === 0 ? "first" : "latest"}
                      </span>
                    </span>
                  ))}
                </span>
              </button>
            </li>
          );
        })}
      </ul>
    </div>
  );
}

function plural(n: number, one: string, many: string): string {
  return `${n} ${n === 1 ? one : many}`;
}

function VersionPicker({
  label,
  items,
  value,
  onChange,
}: {
  label: string;
  items: BoardProgressStill[];
  value: number;
  onChange: (idx: number) => void;
}) {
  return (
    <label className="flex items-center gap-1.5 font-mono text-[12px] text-fg-muted">
      {label}
      <select
        aria-label={`Compare ${label}`}
        value={value}
        onChange={(e) => onChange(Number(e.target.value))}
        className="h-8 cursor-pointer border border-border-strong bg-surface px-2 font-mono text-[12px] text-fg"
      >
        {items.map((item, idx) => (
          <option key={stillKey(item)} value={idx}>
            {versionLabel(item.still, idx)}
          </option>
        ))}
      </select>
    </label>
  );
}

// StageNav is a large click target over one side of the stage.
function StageNav({
  side,
  disabled,
  onClick,
}: {
  side: "prev" | "next";
  disabled: boolean;
  onClick: () => void;
}) {
  if (disabled) return null;
  return (
    <button
      type="button"
      aria-label={side === "prev" ? "Previous version" : "Next version"}
      onClick={onClick}
      className={`absolute inset-y-0 flex w-1/4 items-center bg-transparent font-mono text-3xl text-fg opacity-0 transition-opacity hover:opacity-100 focus-visible:opacity-100 ${
        side === "prev"
          ? "left-0 justify-start bg-gradient-to-r from-black/50 to-transparent pl-4"
          : "right-0 justify-end bg-gradient-to-l from-black/50 to-transparent pr-4"
      }`}
    >
      {side === "prev" ? "‹" : "›"}
    </button>
  );
}

function Tag({ children, className = "" }: { children: React.ReactNode; className?: string }) {
  return (
    <span
      className={`pointer-events-none absolute top-2 bg-black/70 px-2 py-0.5 font-mono text-[12px] text-fg-soft ${className}`}
    >
      {children}
    </span>
  );
}

function CompareStage({
  mode,
  a,
  aName,
  b,
  bName,
  wipe,
  onWipe,
  diffStyle,
  gain,
  onBroken,
}: {
  mode: CompareMode;
  a: BoardProgressStill;
  aName: string;
  b: BoardProgressStill;
  bName: string;
  wipe: number;
  onWipe: (pct: number) => void;
  diffStyle: DiffStyle;
  gain: number;
  onBroken: (item: BoardProgressStill) => void;
}) {
  const urlA = stillUrl(a);
  const urlB = stillUrl(b);
  // A's own aspect ratio sizes the overlay box; B is stretched to it.
  const [aspect, setAspect] = useState<{ url: string; ratio: number } | null>(null);
  const ratio = aspect?.url === urlA ? aspect.ratio : 16 / 9;
  const onALoad = (e: React.SyntheticEvent<HTMLImageElement>) => {
    const img = e.currentTarget;
    if (img.naturalWidth > 0 && img.naturalHeight > 0) {
      setAspect({ url: urlA, ratio: img.naturalWidth / img.naturalHeight });
    }
  };
  const dragging = useRef(false);
  const wipeFrom = (e: React.PointerEvent<HTMLDivElement>) => {
    const rect = e.currentTarget.getBoundingClientRect();
    if (rect.width <= 0) return;
    onWipe(Math.round(Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width)) * 1000) / 10);
  };

  if (mode === "side") {
    return (
      <div className="grid min-w-0 max-w-[1200px] flex-1 grid-cols-2 gap-2.5">
        {(
          [
            [a, aName, "A"],
            [b, bName, "B"],
          ] as const
        ).map(([item, name, tag]) => (
          <div
            key={tag}
            className="relative aspect-video min-w-0 overflow-hidden border border-border bg-bg"
          >
            <img
              src={stillUrl(item)}
              alt={`${item.still.caption} (${tag}: ${name})`}
              onError={() => onBroken(item)}
              className="h-full w-full object-contain"
            />
            <Tag className="left-2">
              {tag} · {name}
            </Tag>
          </div>
        ))}
      </div>
    );
  }

  const box =
    "relative min-w-0 max-w-[900px] flex-1 shrink-0 overflow-hidden border border-border bg-black";
  if (mode === "wipe") {
    return (
      <div
        data-testid="compare-wipe"
        className={`${box} cursor-ew-resize touch-none select-none`}
        style={{ aspectRatio: ratio }}
        onPointerDown={(e) => {
          dragging.current = true;
          e.currentTarget.setPointerCapture(e.pointerId);
          wipeFrom(e);
        }}
        onPointerMove={(e) => dragging.current && wipeFrom(e)}
        onPointerUp={() => (dragging.current = false)}
        onPointerCancel={() => (dragging.current = false)}
      >
        <img
          src={urlA}
          alt={`${a.still.caption} (A: ${aName})`}
          draggable={false}
          onLoad={onALoad}
          onError={() => onBroken(a)}
          className="absolute inset-0 h-full w-full object-fill"
        />
        <img
          src={urlB}
          alt={`${b.still.caption} (B: ${bName})`}
          draggable={false}
          onError={() => onBroken(b)}
          className="absolute inset-0 h-full w-full object-fill"
          style={{ clipPath: `inset(0 0 0 ${wipe}%)` }}
        />
        <div
          className="pointer-events-none absolute inset-y-0 w-0.5 -translate-x-1/2 bg-white shadow-[0_0_6px_rgba(0,0,0,0.8)]"
          style={{ left: `${wipe}%` }}
        >
          <div className="absolute top-1/2 left-1/2 flex h-8 w-8 -translate-x-1/2 -translate-y-1/2 items-center justify-center rounded-full border-2 border-white bg-black/60 font-mono text-[12px] text-white">
            ⇔
          </div>
        </div>
        <Tag className="left-2">A · {aName}</Tag>
        <Tag className="right-2">B · {bName}</Tag>
      </div>
    );
  }

  return (
    <div data-testid="compare-diff" className={box} style={{ aspectRatio: ratio }}>
      {/* Hidden A image just to learn A's aspect ratio for the box. */}
      <img
        src={urlA}
        alt=""
        aria-hidden
        onLoad={onALoad}
        onError={() => onBroken(a)}
        className="hidden"
      />
      {diffStyle === "tint" && (
        <img
          src={urlB}
          alt={`${b.still.caption} (B: ${bName})`}
          onError={() => onBroken(b)}
          className="absolute inset-0 h-full w-full object-fill [filter:grayscale(1)_brightness(0.35)]"
        />
      )}
      <DiffCanvas urlA={urlA} urlB={urlB} style={diffStyle} gain={gain} />
      <Tag className="left-2">
        |{aName} − {bName}|{diffStyle === "tint" ? " over B" : ""}
      </Tag>
    </div>
  );
}

type DiffState =
  | { key: string; status: "loading" }
  | { key: string; status: "ready"; diff: PairDiff }
  | { key: string; status: "error"; message: string };

function DiffCanvas({
  urlA,
  urlB,
  style,
  gain,
}: {
  urlA: string;
  urlB: string;
  style: DiffStyle;
  gain: number;
}) {
  const key = `${urlA}\n${urlB}`;
  const [state, setState] = useState<DiffState>({ key, status: "loading" });
  const canvasRef = useRef<HTMLCanvasElement>(null);

  useEffect(() => {
    let live = true;
    pairDiff(urlA, urlB).then(
      (diff) => live && setState({ key, status: "ready", diff }),
      (err: unknown) => live && setState({ key, status: "error", message: String(err) }),
    );
    return () => {
      live = false;
    };
  }, [key, urlA, urlB]);

  const ready = state.key === key && state.status === "ready" ? state.diff : null;
  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas || !ready) return;
    canvas.width = ready.width;
    canvas.height = ready.height;
    canvas
      .getContext("2d")
      ?.putImageData(new ImageData(ready.data, ready.width, ready.height), 0, 0);
    // Switching style mounts a fresh canvas, which must be painted again.
  }, [ready, style]);

  const current = state.key === key ? state : { key, status: "loading" as const };
  // Amplifying and tinting are CSS filters on the cached diff, so dragging
  // the slider never recomputes it. Tint: the grey delta multiplied by a hot
  // pink, then screened over the dimmed B.
  return (
    <>
      {style === "abs" ? (
        <canvas
          ref={canvasRef}
          aria-label="Difference between A and B"
          className="absolute inset-0 h-full w-full"
          style={{ filter: `brightness(${gain})` }}
        />
      ) : (
        <div className="absolute inset-0 [isolation:isolate] mix-blend-screen">
          <canvas
            ref={canvasRef}
            aria-label="Changed pixels tinted over B"
            className="absolute inset-0 h-full w-full bg-black"
            style={{ filter: `grayscale(1) brightness(${gain * 1.5})` }}
          />
          <div className="absolute inset-0 bg-[#ff2bd6] mix-blend-multiply" />
        </div>
      )}
      {current.status !== "ready" && (
        <div className="absolute inset-0 flex items-center justify-center font-mono text-[13px] text-fg-dim">
          {current.status === "loading" ? "Computing difference…" : "Difference unavailable"}
        </div>
      )}
      {ready && (
        <span className="pointer-events-none absolute right-2 bottom-2 bg-black/70 px-2 py-0.5 font-mono text-[12px] text-fg-soft">
          {(ready.changed * 100).toFixed(1)}% changed · {ready.width}×{ready.height}
        </span>
      )}
    </>
  );
}

function Filmstrip({
  items,
  current,
  compareA,
  onSelect,
  onDelete,
  onBroken,
  zoom,
}: {
  items: BoardProgressStill[];
  current: number;
  compareA: number | null;
  onSelect: (idx: number, shift: boolean) => void;
  onDelete: (idx: number) => void;
  onBroken: (item: BoardProgressStill) => void;
  zoom: number;
}) {
  const currentRef = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    currentRef.current?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
  }, [current]);
  return (
    <ul
      aria-label="Filmstrip"
      className="m-0 flex w-full list-none gap-2.5 overflow-x-auto p-0 pb-2 [scrollbar-width:thin]"
    >
      {items.map((item, idx) => {
        const isCur = idx === current;
        const isA = compareA === idx;
        const vName = versionLabel(item.still, idx);
        return (
          <li key={stillKey(item)} className="group relative shrink-0">
            <button
              ref={isCur ? currentRef : undefined}
              type="button"
              onClick={(e) => onSelect(idx, e.shiftKey)}
              title={`${vName} — ${item.still.title}`}
              aria-current={isCur ? "true" : undefined}
              style={{ width: FILM_THUMB_W[zoom] ?? 176 }}
              className={`relative border bg-transparent p-0 text-left ${
                isCur
                  ? "border-fg text-fg"
                  : isA
                    ? "border-fg-muted text-fg"
                    : "border-border text-fg-muted hover:border-border-strong hover:text-fg"
              }`}
            >
              <div className="aspect-video w-full overflow-hidden bg-[#0a0a0a]">
                <img
                  src={stillUrl(item)}
                  alt={`${item.still.caption} (${vName})`}
                  loading="lazy"
                  onError={() => onBroken(item)}
                  className="h-full w-full object-contain"
                />
              </div>
              <div className="flex items-center gap-1.5 px-2 py-1.5 font-mono text-[12px]">
                <span className="min-w-0 flex-1 truncate">{vName}</span>
                <span className="text-fg-dim">{idx + 1}</span>
              </div>
              {(isA || (compareA != null && isCur)) && (
                <span className="absolute top-1 left-1 flex gap-1">
                  {isA && (
                    <span className="bg-fg-muted px-1.5 font-mono text-[11px] text-bg">A</span>
                  )}
                  {compareA != null && isCur && (
                    <span className="bg-fg px-1.5 font-mono text-[11px] text-bg">B</span>
                  )}
                </span>
              )}
            </button>
            <button
              type="button"
              aria-label={`Delete ${vName}`}
              title={`Delete ${vName}`}
              onClick={() => onDelete(idx)}
              className="absolute top-1 right-1 flex h-6 w-6 items-center justify-center border border-border-strong bg-black/70 text-fg-soft opacity-0 transition-opacity group-hover:opacity-100 hover:border-danger hover:text-danger focus-visible:opacity-100 [@media(hover:none)]:opacity-100"
            >
              <TrashIcon size={12} />
            </button>
          </li>
        );
      })}
    </ul>
  );
}
