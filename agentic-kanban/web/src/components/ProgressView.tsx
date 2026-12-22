import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { videoFirstFrameUrl } from "@/media";
import { readProgressZoom, writeProgressZoom } from "@/storage";
import { useToast } from "@/toast";
import { ConfirmModal } from "@/components/Modal";
import {
  clampIndex,
  COMPARE_MODES,
  fitWithin,
  previewColumns,
  type CompareMode,
  type DiffStyle,
} from "@/components/progressCompare";
import { CameraGrid, CameraSidebar } from "@/components/progress/Cameras";
import {
  ProgressSelection,
  StillCheckbox,
  stillSelectedClass,
} from "@/components/progress/Selection";
import { CompareStage } from "@/components/progress/CompareStage";
import { Filmstrip, StageNav, VersionPicker } from "@/components/progress/Filmstrip";
import {
  clampZoom,
  DEFAULT_THUMB_ZOOM,
  formatShortDate,
  groupByCaption,
  indexAfterDeletes,
  isBackKey,
  isVideoStill,
  progressDeleteOrder,
  progressKeyStep,
  stillKey,
  stillUrl,
  THUMB_ZOOM_STEPS,
  versionLabel,
  visibleStills,
  zoomKeyStep,
  type BoardProgressStill,
} from "@/components/progress/helpers";

export {
  formatShortDate,
  groupByCaption,
  stillKey,
  versionLabel,
  visibleStills,
} from "@/components/progress/helpers";
export type { BoardProgressStill } from "@/components/progress/helpers";

function isTypingTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  if (target.isContentEditable) return true;
  const tag = target.tagName;
  return tag === "INPUT" || tag === "SELECT" || tag === "TEXTAREA";
}

// LastCamera is where a camera was left: its shown version and A.
type LastCamera = { key: string; version: number | null; a: number | null };

const BTN =
  "h-8 border border-border-strong bg-surface px-3 font-mono text-[12px] text-fg hover:border-fg disabled:cursor-default disabled:opacity-50";

export function ProgressView({
  stills,
  currentSlug,
}: {
  stills: BoardProgressStill[];
  currentSlug?: string;
}) {
  const scaleId = useId();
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
  const activeGroup = (chosenKey != null && groups.find((g) => g.key === chosenKey)) || null;
  // The camera last left with "← All cameras", so reopening it shows the
  // same image and the overview can point at it.
  const [lastCamera, setLastCamera] = useState<LastCamera | null>(null);
  const [selectedVersionIdx, setSelectedVersionIdx] = useState<number | null>(null);
  const [compareAIdx, setCompareAIdx] = useState<number | null>(null);
  const [mode, setMode] = useState<CompareMode>("single");
  const [wipe, setWipe] = useState(50);
  const [diffStyle, setDiffStyle] = useState<DiffStyle>("abs");
  const [gain, setGain] = useState(4);
  const [selected, setSelected] = useState<ReadonlySet<string> | null>(null);
  const [pendingDelete, setPendingDelete] = useState<BoardProgressStill[] | null>(null);
  const closeSelection = () => {
    setPendingDelete(null);
    setSelected(null);
  };
  const [zoom, setZoomState] = useState(() => clampZoom(readProgressZoom() ?? DEFAULT_THUMB_ZOOM));
  const zoomBy = (delta: number) =>
    setZoomState((z) => {
      const next = clampZoom(z + delta);
      if (next !== z) writeProgressZoom(next);
      return next;
    });
  const setZoom = (step: number) => zoomBy(step - zoom);

  // Ctrl+scroll anywhere in the view, and + / - from the keyboard, zoom
  // the previews. The wheel listener isn't passive, so Ctrl+scroll
  // doesn't zoom the page as well.
  const rootRef = useRef<HTMLDivElement>(null);
  const detailColRef = useRef<HTMLDivElement>(null);
  const stageHostRef = useRef<HTMLDivElement>(null);
  const stageImgRef = useRef<HTMLImageElement>(null);
  const stageVideoRef = useRef<HTMLVideoElement>(null);
  const [stageFit, setStageFit] = useState<{ width: number; height: number } | null>(null);
  const [stageAspect, setStageAspect] = useState<{ url: string; ratio: number } | null>(null);
  const hasGroups = groups.length > 0;
  useEffect(() => {
    const el = rootRef.current;
    if (!el) return;
    let acc = 0;
    const onWheel = (e: WheelEvent) => {
      if (activeGroup || !e.ctrlKey) return;
      e.preventDefault();
      acc += e.deltaY;
      if (Math.abs(acc) < 40) return;
      zoomBy(acc < 0 ? 1 : -1);
      acc = 0;
    };
    const onKey = (e: KeyboardEvent) => {
      if (activeGroup) return;
      const isSlider = e.target instanceof HTMLInputElement && e.target.type === "range";
      if (e.defaultPrevented || (!isSlider && isTypingTarget(e.target))) return;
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
  }, [hasGroups, activeGroup]);
  const qc = useQueryClient();
  const { push } = useToast();
  const deleteMut = useMutation({
    mutationFn: async (targets: BoardProgressStill[]) => {
      const deleted = new Set<string>();
      let error: string | null = null;
      try {
        const boardIds = [...new Set(targets.map((item) => item.boardId))];
        const latest = await Promise.all(
          boardIds.map(async (boardId) =>
            (await api.boardProgress(boardId)).map((still) => stillKey({ boardId, still })),
          ),
        );
        const current = new Set(latest.flat());
        if (targets.some((item) => !current.has(stillKey(item)))) {
          throw new Error("The screenshots changed. Select them again before deleting.");
        }
        for (const item of progressDeleteOrder(targets)) {
          await api.deleteFileAttachment(item.boardId, item.still.slug, item.still.index);
          deleted.add(stillKey(item));
        }
      } catch (err) {
        error = err instanceof Error ? err.message : String(err);
      }
      return { deleted, error };
    },
    onSuccess: async ({ deleted, error }, targets) => {
      if (deleted.size) {
        setSelectedVersionIdx((v) => indexAfterDeletes(v, items, deleted));
        setCompareAIdx((v) => indexAfterDeletes(v, items, deleted));
        setLastCamera((last) => {
          const versions = groups.find((group) => group.key === last?.key)?.items;
          return last && versions
            ? {
                key: last.key,
                version: indexAfterDeletes(last.version, versions, deleted),
                a: indexAfterDeletes(last.a, versions, deleted),
              }
            : last;
        });
      }
      await Promise.all(
        targets.flatMap(({ boardId, still }) => [
          qc.invalidateQueries({ queryKey: queryKeys.progress(boardId) }),
          qc.invalidateQueries({ queryKey: queryKeys.fileTicket(boardId, still.slug) }),
        ]),
      );
      closeSelection();
      if (deleted.size)
        push("success", `Deleted ${deleted.size} screenshot${deleted.size === 1 ? "" : "s"}.`);
      if (error) push("error", error);
    },
  });
  const targets = selected ? shown.filter((item) => selected.has(stillKey(item))) : [];
  const selection = selected
    ? {
        selected,
        toggle: (key: string) =>
          setSelected((previous) => {
            if (!previous) return previous;
            const next = new Set(previous);
            if (!next.delete(key)) next.add(key);
            return next;
          }),
      }
    : null;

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
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || modalOpen) return;
      if (e.key === "Escape" && selected) {
        e.preventDefault();
        setSelected(null);
        return;
      }
      if (activeKey == null || isTypingTarget(e.target)) return;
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
  }, [activeKey, modalOpen, comparing, aIdx, compareAIdx, versionIdx, itemCount, selected]);

  const stageUrl = items[versionIdx] ? stillUrl(items[versionIdx]) : "";
  const stageRatio = stageAspect?.url === stageUrl ? stageAspect.ratio : 16 / 9;

  // The single detail still fits inside the height left by the header and
  // ticket text, capped at the stage's width; it is never stretched to fill
  // the column when that would make the page scroll.
  useLayoutEffect(() => {
    const col = detailColRef.current;
    const host = stageHostRef.current;
    if (!col || !host || activeKey == null || comparing) {
      setStageFit((prev) => (prev === null ? prev : null));
      return;
    }
    const measure = () => {
      const img = stageImgRef.current;
      const vid = stageVideoRef.current;
      if (img?.complete && img.naturalWidth > 0 && img.naturalHeight > 0) {
        const ratio = img.naturalWidth / img.naturalHeight;
        setStageAspect((prev) =>
          prev?.url === stageUrl && Math.abs(prev.ratio - ratio) < 1e-6
            ? prev
            : { url: stageUrl, ratio },
        );
      } else if (vid && vid.videoWidth > 0 && vid.videoHeight > 0) {
        const ratio = vid.videoWidth / vid.videoHeight;
        setStageAspect((prev) =>
          prev?.url === stageUrl && Math.abs(prev.ratio - ratio) < 1e-6
            ? prev
            : { url: stageUrl, ratio },
        );
      }
      const cs = getComputedStyle(col);
      const padY = (parseFloat(cs.paddingTop) || 0) + (parseFloat(cs.paddingBottom) || 0);
      const gap = parseFloat(cs.rowGap) || 0;
      const children = Array.from(col.children).filter(
        (child): child is HTMLElement =>
          child instanceof HTMLElement && getComputedStyle(child).display !== "none",
      );
      let used = 0;
      for (const child of children) {
        if (child === host) continue;
        const style = getComputedStyle(child);
        used +=
          child.getBoundingClientRect().height +
          (parseFloat(style.marginTop) || 0) +
          (parseFloat(style.marginBottom) || 0);
      }
      const availableHeight =
        col.clientHeight - padY - used - gap * Math.max(0, children.length - 1);
      const size = fitWithin(host.clientWidth, Math.max(0, availableHeight), stageRatio);
      setStageFit((prev) =>
        prev && Math.abs(prev.width - size.width) < 0.5 && Math.abs(prev.height - size.height) < 0.5
          ? prev
          : size,
      );
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(col);
    ro.observe(host);
    for (const child of Array.from(col.children)) {
      if (child !== host) ro.observe(child);
    }
    window.addEventListener("resize", measure);
    return () => {
      ro.disconnect();
      window.removeEventListener("resize", measure);
    };
  }, [activeKey, comparing, stageRatio, stageUrl, versionIdx, itemCount, mode]);

  if (groups.length === 0 && !pendingDelete) {
    return (
      <div className="flex h-full items-center justify-center bg-bg px-7 py-6">
        <div className="w-full max-w-xl space-y-3 font-mono text-[13px] leading-relaxed text-fg-dim">
          <p>No progress yet.</p>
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
  // The single-version stage is itself a select-mode click target; its
  // prev/next overlays stand down so the whole image toggles the still.
  const choosing = selection != null;
  const chosenStillKey = chosen ? stillKey(chosen) : "";
  const chosenIsVideo = Boolean(chosen && isVideoStill(chosen.still));

  return (
    <ProgressSelection value={selection}>
      <div
        ref={rootRef}
        className="grid h-full min-h-0 grid-cols-[auto_minmax(0,1fr)] grid-rows-[auto_minmax(0,1fr)] bg-bg"
      >
        <CameraSidebar
          groups={groups}
          activeKey={activeGroup?.key ?? null}
          onOpen={openCamera}
          onBroken={markBroken}
        />
        {(!activeGroup || selected) && (
          <div className="col-start-2 row-start-1 flex flex-wrap items-center gap-2 border-b border-border px-7 py-2.5">
            {!activeGroup && (
              <>
                <label htmlFor={scaleId} className="font-mono text-[12px] text-fg-muted">
                  Preview scale
                </label>
                <button
                  type="button"
                  aria-label="Smaller previews"
                  title="Smaller previews (−)"
                  disabled={zoom <= 0}
                  onClick={() => zoomBy(-1)}
                  className={BTN}
                >
                  −
                </button>
                <input
                  id={scaleId}
                  type="range"
                  title="Preview scale (Ctrl+scroll, + / −)"
                  min={0}
                  max={THUMB_ZOOM_STEPS - 1}
                  step={1}
                  value={zoom}
                  aria-valuetext={`${previewColumns(zoom)} ${previewColumns(zoom) === 1 ? "column" : "columns"}`}
                  onChange={(e) => setZoom(Number(e.target.value))}
                  className="h-1 w-28 min-w-0 cursor-pointer [accent-color:var(--color-fg)]"
                />
                <button
                  type="button"
                  aria-label="Larger previews"
                  title="Larger previews (+)"
                  disabled={zoom >= THUMB_ZOOM_STEPS - 1}
                  onClick={() => zoomBy(1)}
                  className={BTN}
                >
                  +
                </button>
              </>
            )}
            {selected ? (
              <>
                <button type="button" className={`${BTN} ml-auto`} onClick={closeSelection}>
                  Cancel
                </button>
                <button
                  type="button"
                  className={`${BTN} text-danger`}
                  disabled={targets.length === 0}
                  onClick={() => setPendingDelete(targets)}
                >
                  Delete {targets.length}
                </button>
              </>
            ) : (
              !activeGroup && (
                <button
                  type="button"
                  onClick={() => setSelected(new Set())}
                  className={`${BTN} ml-auto`}
                >
                  Select
                </button>
              )
            )}
          </div>
        )}
        {activeGroup ? (
          <div
            ref={detailColRef}
            className="col-start-2 row-start-2 flex min-w-0 flex-col gap-4 overflow-y-auto px-7 py-6 [scrollbar-gutter:stable]"
          >
            <div className="flex flex-wrap items-baseline gap-3.5">
              <button
                type="button"
                onClick={backToAll}
                title="All cameras (Esc or Backspace)"
                className={`${BTN} self-center`}
              >
                ← All cameras
              </button>
              <h1 className="m-0 text-[20px] font-medium text-fg">{activeGroup.label}</h1>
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

            <div ref={stageHostRef} className="w-full min-w-0">
              {comparing ? (
                <CompareStage
                  zoom={THUMB_ZOOM_STEPS - 1}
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
                // The stage is a click target for the pointer in select
                // mode; its checkbox is the keyboard path.
                // eslint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-static-element-interactions
                <div
                  onClick={chosen ? () => selection?.toggle(chosenStillKey) : undefined}
                  style={{
                    width: stageFit ? `${stageFit.width}px` : "100%",
                    aspectRatio: stageRatio,
                  }}
                  className={`group relative max-w-full overflow-hidden bg-bg ${choosing ? "cursor-pointer" : ""} ${
                    choosing && selection?.selected.has(chosenStillKey) ? stillSelectedClass : ""
                  }`}
                >
                  {chosenIsVideo ? (
                    <video
                      ref={stageVideoRef}
                      key={stageUrl}
                      src={videoFirstFrameUrl(stageUrl)}
                      controls
                      preload="metadata"
                      playsInline
                      aria-label={`${chosen.still.caption} (${chosenName})`}
                      onLoadedMetadata={(e) => {
                        const vid = e.currentTarget;
                        if (vid.videoWidth > 0 && vid.videoHeight > 0) {
                          setStageAspect({
                            url: stageUrl,
                            ratio: vid.videoWidth / vid.videoHeight,
                          });
                        }
                      }}
                      onError={() => markBroken(chosen)}
                      className="block h-full w-full bg-black object-contain"
                    >
                      <track kind="captions" />
                    </video>
                  ) : (
                    <img
                      ref={stageImgRef}
                      src={stageUrl}
                      alt={`${chosen.still.caption} (${chosenName})`}
                      onLoad={(e) => {
                        const img = e.currentTarget;
                        if (img.naturalWidth > 0 && img.naturalHeight > 0) {
                          setStageAspect({
                            url: stageUrl,
                            ratio: img.naturalWidth / img.naturalHeight,
                          });
                        }
                      }}
                      onError={() => markBroken(chosen)}
                      className="block h-full w-full object-contain"
                    />
                  )}
                  {!chosenIsVideo && (
                    <div className="pointer-events-none absolute inset-x-0 bottom-0 bg-gradient-to-t from-black/75 via-black/30 to-transparent px-3 pb-2.5 pt-6 font-mono text-sm text-fg-soft">
                      {chosenName}
                    </div>
                  )}
                  <StillCheckbox item={chosen} version={chosenName} />
                  {items.length > 1 && !choosing && !chosenIsVideo && (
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
            </div>

            <div className="w-full pt-1">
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
              {items.length > 1 && (
                <p className="mt-3 font-mono text-[11px] leading-relaxed text-fg-dim">
                  {comparing
                    ? "← → change B · Shift+← → change A · click a frame for B, Shift+click for A"
                    : "← → step through versions"}
                </p>
              )}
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

            {items.length > 1 && (
              <Filmstrip
                items={items}
                current={versionIdx}
                compareA={comparing ? aIdx : null}
                onSelect={(idx, shift) => (comparing && shift ? selectA(idx) : selectVersion(idx))}
                onBroken={markBroken}
              />
            )}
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
          onClose={closeSelection}
          title={`Delete ${pendingDelete?.length ?? 0} screenshots?`}
          description="The selected screenshots will be removed from Progress and their tickets."
          consequence="The server’s stored copies will be deleted. This can’t be undone."
          confirmLabel={`Delete ${pendingDelete?.length ?? 0}`}
          confirmPendingLabel="Deleting…"
          onConfirm={() => pendingDelete && deleteMut.mutate(pendingDelete)}
          pending={deleteMut.isPending}
        />
      </div>
    </ProgressSelection>
  );
}
