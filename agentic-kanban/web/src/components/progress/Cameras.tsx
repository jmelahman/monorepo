import { useEffect, useLayoutEffect, useRef } from "react";
import { TrashIcon } from "@/icons";
import {
  type BoardProgressStill,
  type CaptionGroup,
  GRID_CARD_WIDTH,
  DEFAULT_THUMB_ZOOM,
  SIDEBAR_STACK_ZOOM,
  SIDEBAR_THUMB_W,
  stillUrl,
  THUMB_ZOOM_STEPS,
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
export function CameraGrid({
  groups,
  lastKey,
  onOpen,
  onDelete,
  onBroken,
  zoom,
}: {
  groups: CaptionGroup[];
  lastKey: string | null;
  onOpen: (key: string) => void;
  onDelete: (group: CaptionGroup, idx: number) => void;
  onBroken: (item: BoardProgressStill) => void;
  zoom: number;
}) {
  const lastRef = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    lastRef.current?.scrollIntoView?.({ block: "nearest" });
    lastRef.current?.focus({ preventScroll: true });
  }, []);
  const cardWidth = GRID_CARD_WIDTH[zoom] ?? GRID_CARD_WIDTH[DEFAULT_THUMB_ZOOM];
  return (
    <div className="flex min-w-0 flex-1 flex-col gap-4 overflow-y-auto px-7 py-6">
      <div className="flex flex-wrap items-baseline gap-3.5">
        <h1 className="m-0 text-[20px] font-medium text-fg">Progress</h1>
        <span className="ml-auto font-mono text-[12px] text-fg-dim">
          {plural(groups.length, "camera", "cameras")}
        </span>
      </div>
      <ul
        className="m-0 grid list-none gap-4 p-0"
        style={{
          // Fractional tracks absorb zoom changes whenever the column count stays the same.
          // See REGRESSIONS.md: "Progress grid zoom must resize the tiles".
          gridTemplateColumns: `repeat(auto-fill, min(100%, ${cardWidth}px))`,
        }}
      >
        {groups.map((g) => {
          const first = g.items[0];
          const latest = g.items[g.items.length - 1];
          const isLast = g.key === lastKey;
          return (
            <li key={g.key} className="group relative">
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
                <span className="flex items-baseline gap-2 pr-7">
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
              <button
                type="button"
                aria-label={`Delete latest still for ${g.label}`}
                title={`Delete latest still for ${g.label}`}
                onClick={() => onDelete(g, g.items.length - 1)}
                className="absolute top-2 right-2 flex size-7 items-center justify-center border border-border bg-bg text-danger hover:border-danger focus-visible:opacity-100 [@media(hover:hover)]:opacity-0 group-hover:opacity-100"
              >
                <TrashIcon size={14} />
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
