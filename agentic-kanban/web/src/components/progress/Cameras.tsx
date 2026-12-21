import { useEffect, useRef } from "react";
import { overviewCardBasis, pairPreviewLayout } from "../progressCompare";
import { StillCheckbox, stillSelectedClass, useStillSelect } from "./Selection";
import {
  type BoardProgressStill,
  type CaptionGroup,
  stillKey,
  stillUrl,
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
    </nav>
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

// CameraGrid pairs every camera's first and latest versions. The
// camera last left is outlined and scrolled into view.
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
  useEffect(() => {
    lastRef.current?.scrollIntoView?.({ block: "nearest" });
    lastRef.current?.focus({ preventScroll: true });
  }, []);
  return (
    <div className="col-start-2 row-start-2 flex min-w-0 flex-col gap-4 overflow-y-auto px-7 py-6 [scrollbar-gutter:stable]">
      <div className="flex flex-wrap items-baseline gap-3.5">
        <h1 className="m-0 text-[20px] font-medium text-fg">Progress</h1>
        <span className="ml-auto font-mono text-[12px] text-fg-dim">
          {plural(groups.length, "camera", "cameras")}
        </span>
      </div>
      <ul aria-label="Camera cards" className="m-0 flex list-none flex-wrap items-start gap-4 p-0">
        {groups.map((g) => {
          const indices = g.items.length > 1 ? [0, g.items.length - 1] : [0];
          const layout = pairPreviewLayout(zoom, indices.length === 2);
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
    </div>
  );
}

// One still box in the overview: in select mode a click anywhere on it
// toggles the still; otherwise the box's overlay button opens the camera.
function GridStill({
  item,
  version,
  label,
  camera,
  onOpen,
  onBroken,
}: {
  item: BoardProgressStill;
  version: string;
  label: string;
  camera: string;
  onOpen: () => void;
  onBroken: (item: BoardProgressStill) => void;
}) {
  const { selecting, selected, onClick } = useStillSelect(item);
  return (
    // The whole card is a click target for the pointer; the checkbox on it
    // is the keyboard path, so the card is deliberately not focusable.
    // eslint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-static-element-interactions
    <span
      onClick={onClick}
      className={`relative flex min-w-0 overflow-hidden bg-[#0a0a0a] ${
        selecting ? "cursor-pointer" : ""
      } ${selected ? stillSelectedClass : ""}`}
    >
      <img
        src={stillUrl(item)}
        alt={`${camera} (${version})`}
        loading="lazy"
        onError={() => onBroken(item)}
        className="block h-auto w-full object-contain"
      />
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
