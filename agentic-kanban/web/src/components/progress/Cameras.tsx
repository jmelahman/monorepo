import { useEffect, useRef, useState } from "react";
import { videoFirstFrameUrl } from "@/media";
import {
  GRID_CARD_GAP,
  overviewCardBasis,
  pairPreviewLayout,
  previewColumns,
} from "../progressCompare";
import { StillCheckbox, stillSelectedClass, useStillSelect } from "./Selection";
import {
  type BoardProgressStill,
  type CaptionGroup,
  GRID_BATCH_SIZE,
  gridCardImageCssWidth,
  initialVisibleGroups,
  isAnimatedStill,
  isClipStill,
  isVideoStill,
  SIDEBAR_THUMB_CSS_WIDTH,
  stillKey,
  stillThumbUrl,
  versionLabel,
} from "./helpers";

// CameraSidebar lists "All cameras" then every camera with its latest still.
// It stays mounted across the overview and a camera's timeline, and its
// rows are keyed by camera, so choosing one keeps the list's scroll.
export function CameraSidebar({
  groups,
  activeKey,
  onOpen,
  onBroken,
}: {
  groups: CaptionGroup[];
  activeKey: string | null;
  onOpen: (key: string | null) => void;
  onBroken: (item: BoardProgressStill) => void;
}) {
  return (
    <nav
      aria-label="Cameras"
      className="col-start-1 row-span-2 row-start-1 hidden w-60 shrink-0 flex-col border-r border-border bg-bg md:flex"
    >
      <div className="flex h-11 shrink-0 items-center border-b border-border px-4 font-mono text-[11px] uppercase tracking-[0.08em] text-fg-muted">
        Cameras
      </div>
      <ul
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
                tile={
                  latest && (
                    <SidebarTile
                      key={stillKey(latest)}
                      item={latest}
                      onBroken={() => onBroken(latest)}
                    />
                  )
                }
              />
            </li>
          );
        })}
      </ul>
    </nav>
  );
}

function SidebarTile({ item, onBroken }: { item: BoardProgressStill; onBroken: () => void }) {
  const [thumbFailed, setThumbFailed] = useState(false);
  const isVideo = isVideoStill(item.still);
  const isClip = isClipStill(item.still);
  if (isVideo) {
    return (
      <span className="relative h-full w-full">
        <video
          src={videoFirstFrameUrl(stillThumbUrl(item, SIDEBAR_THUMB_CSS_WIDTH))}
          preload="metadata"
          muted
          playsInline
          onError={onBroken}
          className="h-full w-full object-contain"
        />
        <span
          aria-hidden
          className="pointer-events-none absolute right-0.5 bottom-0.5 bg-black/75 px-1 font-mono text-[9px] leading-tight text-fg-soft"
        >
          ▶
        </span>
      </span>
    );
  }
  if (item.still.no_thumb || thumbFailed) {
    return (
      <span className="flex h-full w-full items-center justify-center font-mono text-[10px] text-fg-dim">
        {isClip ? "▶" : "—"}
      </span>
    );
  }
  return (
    <span className="relative h-full w-full">
      <img
        src={stillThumbUrl(item, SIDEBAR_THUMB_CSS_WIDTH)}
        alt=""
        loading="lazy"
        decoding="async"
        onError={() => setThumbFailed(true)}
        className="h-full w-full object-contain"
      />
      {isAnimatedStill(item.still) && (
        <span
          aria-hidden
          className="pointer-events-none absolute right-0.5 bottom-0.5 bg-black/75 px-1 font-mono text-[9px] leading-tight text-fg-soft"
        >
          ▶
        </span>
      )}
    </span>
  );
}

function SidebarRow({
  selected,
  onClick,
  title,
  count,
  tile,
}: {
  selected: boolean;
  onClick: () => void;
  title: string;
  count: string;
  tile: React.ReactNode;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-current={selected ? "true" : undefined}
      className={`flex w-full items-center gap-2.5 border-l-2 px-3 py-2 text-left ${
        selected
          ? "border-fg bg-surface text-fg"
          : "border-transparent text-fg-muted hover:bg-surface hover:text-fg"
      }`}
    >
      <span className="flex aspect-video w-16 shrink-0 items-center justify-center overflow-hidden border border-border bg-[#0a0a0a]">
        {tile}
      </span>
      <span className="w-full min-w-0 flex-1">
        <span className="block truncate text-[14px]">{title}</span>
        <span className="block font-mono text-[11px] text-fg-dim">{count}</span>
      </span>
    </button>
  );
}

// CameraGrid pairs every camera's first and latest versions, rendered newest
// first in batches so large boards open quickly. The camera last left is
// always included, outlined, and scrolled into view.
export function CameraGrid({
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
  const scrollRef = useRef<HTMLDivElement>(null);
  const listRef = useRef<HTMLUListElement>(null);
  const sentinelRef = useRef<HTMLDivElement>(null);
  const lastIdx = lastKey != null ? groups.findIndex((g) => g.key === lastKey) : -1;
  const [visibleCount, setVisibleCount] = useState(() =>
    initialVisibleGroups(groups.length, lastIdx),
  );
  // Derive an expanded count when returning from a camera past the current batch.
  const effectiveVisible = Math.min(groups.length, Math.max(visibleCount, lastIdx + 1));
  const [gridWidth, setGridWidth] = useState(() =>
    typeof window !== "undefined" && window.innerWidth > 0
      ? Math.max(320, window.innerWidth - 296)
      : 1100,
  );

  useEffect(() => {
    lastRef.current?.scrollIntoView?.({ block: "nearest" });
    lastRef.current?.focus({ preventScroll: true });
  }, []);

  useEffect(() => {
    const el = listRef.current;
    if (!el) return;
    const measure = () => {
      const w = el.clientWidth;
      if (w > 0) setGridWidth(w);
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const remaining = Math.max(0, groups.length - effectiveVisible);
  useEffect(() => {
    if (remaining <= 0) return;
    const sentinel = sentinelRef.current;
    const root = scrollRef.current;
    if (!sentinel || !root || typeof IntersectionObserver === "undefined") return;
    const io = new IntersectionObserver(
      (entries) => {
        if (entries.some((e) => e.isIntersecting)) {
          setVisibleCount((c) =>
            Math.min(groups.length, Math.max(c, effectiveVisible) + GRID_BATCH_SIZE),
          );
        }
      },
      { root, rootMargin: "400px" },
    );
    io.observe(sentinel);
    return () => io.disconnect();
  }, [effectiveVisible, groups.length, remaining]);

  const shownGroups = groups.slice(0, effectiveVisible);
  const columns = previewColumns(zoom);

  return (
    <div
      ref={scrollRef}
      className="col-start-2 row-start-2 flex min-w-0 flex-col gap-4 overflow-y-auto px-7 py-6 [scrollbar-gutter:stable]"
    >
      <div className="flex flex-wrap items-baseline gap-3.5">
        <h1 className="m-0 text-[20px] font-medium text-fg">Progress</h1>
        <span className="ml-auto font-mono text-[12px] text-fg-dim">
          {plural(groups.length, "camera", "cameras")}
        </span>
      </div>
      <ul
        ref={listRef}
        aria-label="Camera cards"
        className="m-0 flex list-none flex-wrap items-start gap-4 p-0"
      >
        {shownGroups.map((g) => {
          const indices = g.items.length > 1 ? [0, g.items.length - 1] : [0];
          const paired = zoom === 0 && indices.length === 2;
          const layout = pairPreviewLayout(zoom, indices.length === 2);
          const thumbCssWidth = gridCardImageCssWidth(gridWidth, columns, paired, GRID_CARD_GAP);
          const isLast = g.key === lastKey;
          return (
            <li
              key={g.key}
              className="group relative min-w-0"
              style={{ flex: `0 1 ${overviewCardBasis(zoom)}`, maxWidth: "100%" }}
            >
              <div
                className={`flex w-full flex-col gap-2.5 border p-3 text-left ${isLast ? "border-fg-muted" : "border-border"}`}
              >
                <button
                  ref={isLast ? lastRef : undefined}
                  type="button"
                  aria-label={g.label}
                  onClick={() => onOpen(g.key)}
                  className="text-left"
                >
                  <span className="flex items-baseline gap-2 pr-7">
                    <span className="min-w-0 flex-1 truncate text-[15px] text-fg">{g.label}</span>
                    <span className="font-mono text-[11px] text-fg-dim">
                      {plural(g.items.length, "version", "versions")}
                    </span>
                  </span>
                </button>
                <span
                  className={`${layout.className} items-start gap-2`}
                  style={{ width: layout.width }}
                >
                  {indices.map((idx) => (
                    <GridStill
                      key={stillKey(g.items[idx])}
                      item={g.items[idx]}
                      version={versionLabel(g.items[idx].still, idx)}
                      label={idx === 0 && indices.length > 1 ? "first" : "latest"}
                      camera={g.label}
                      thumbCssWidth={thumbCssWidth}
                      onOpen={() => onOpen(g.key)}
                      onBroken={onBroken}
                    />
                  ))}
                </span>
              </div>
            </li>
          );
        })}
      </ul>
      {remaining > 0 && (
        <div ref={sentinelRef} className="flex justify-center py-2">
          <button
            type="button"
            onClick={() => setVisibleCount((c) => Math.min(groups.length, c + GRID_BATCH_SIZE))}
            className="h-8 border border-border-strong bg-surface px-4 font-mono text-[12px] text-fg hover:border-fg"
          >
            Show more ({remaining} remaining)
          </button>
        </div>
      )}
    </div>
  );
}

// One still box in the overview: reserves its aspect ratio before the image
// arrives so tiles never jump and lazy loading only fetches near-screen items.
// In select mode a click anywhere on it toggles the still; otherwise the box's
// overlay button opens the camera.
function GridStill({
  item,
  version,
  label,
  camera,
  thumbCssWidth,
  onOpen,
  onBroken,
}: {
  item: BoardProgressStill;
  version: string;
  label: string;
  camera: string;
  thumbCssWidth: number;
  onOpen: () => void;
  onBroken: (item: BoardProgressStill) => void;
}) {
  const { selecting, selected, onClick } = useStillSelect(item);
  const serverW = item.still.width && item.still.width > 0 ? item.still.width : undefined;
  const serverH = item.still.height && item.still.height > 0 ? item.still.height : undefined;
  const [loadedRatio, setLoadedRatio] = useState<string | null>(null);
  const [thumbFailed, setThumbFailed] = useState(false);
  const aspectRatio = serverW && serverH ? `${serverW} / ${serverH}` : (loadedRatio ?? "16 / 9");
  const isVideo = isVideoStill(item.still);
  const isClip = isClipStill(item.still);
  const showPlaceholder = !isVideo && (item.still.no_thumb || thumbFailed);
  return (
    // The whole card is a click target for the pointer; the checkbox on it
    // is the keyboard path, so the card is deliberately not focusable.
    // eslint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-static-element-interactions
    <span
      onClick={onClick}
      style={{ aspectRatio }}
      className={`relative flex w-full min-w-0 overflow-hidden bg-[#0a0a0a] ${
        selecting ? "cursor-pointer" : ""
      } ${selected ? stillSelectedClass : ""}`}
    >
      {isVideo ? (
        <video
          src={videoFirstFrameUrl(stillThumbUrl(item, thumbCssWidth))}
          preload="metadata"
          muted
          playsInline
          aria-label={`${camera} (${version}) clip`}
          onLoadedMetadata={(e) => {
            if (serverW && serverH) return;
            const v = e.currentTarget;
            if (v.videoWidth > 0 && v.videoHeight > 0) {
              setLoadedRatio(`${v.videoWidth} / ${v.videoHeight}`);
            }
          }}
          onError={() => onBroken(item)}
          className="block h-full w-full object-contain"
        />
      ) : showPlaceholder ? (
        <span className="flex h-full w-full items-center justify-center px-2 text-center font-mono text-[11px] text-fg-dim">
          {isClip ? "▶ Clip preview unavailable" : "Preview unavailable"}
        </span>
      ) : (
        <img
          src={stillThumbUrl(item, thumbCssWidth)}
          alt={`${camera} (${version})`}
          width={serverW}
          height={serverH}
          loading="lazy"
          decoding="async"
          onLoad={(e) => {
            if (serverW && serverH) return;
            const img = e.currentTarget;
            if (img.naturalWidth > 0 && img.naturalHeight > 0) {
              setLoadedRatio(`${img.naturalWidth} / ${img.naturalHeight}`);
            }
          }}
          onError={() => setThumbFailed(true)}
          className="block h-full w-full object-contain"
        />
      )}
      {isClip && !showPlaceholder && (
        <span
          aria-hidden
          className="pointer-events-none absolute right-1 bottom-1 bg-black/75 px-1.5 font-mono text-[11px] text-fg-soft"
        >
          ▶ clip
        </span>
      )}
      {selecting ? (
        <StillCheckbox item={item} version={version} />
      ) : (
        <button
          type="button"
          aria-label={`Open ${camera} (${version})`}
          onClick={onOpen}
          className="absolute inset-0"
        />
      )}
      <span className="pointer-events-none absolute bottom-1 left-1 bg-black/70 px-1.5 font-mono text-[11px] text-fg-soft">
        {label}
      </span>
    </span>
  );
}

function plural(n: number, one: string, many: string): string {
  return `${n} ${n === 1 ? one : many}`;
}
