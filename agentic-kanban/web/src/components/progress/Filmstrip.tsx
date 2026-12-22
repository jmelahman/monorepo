import { useEffect, useRef, useState } from "react";
import { videoFirstFrameUrl } from "@/media";
import { StillCheckbox, stillSelectedClass, useStillSelect } from "./Selection";
import {
  type BoardProgressStill,
  FILMSTRIP_THUMB_CSS_WIDTH,
  isClipStill,
  isVideoStill,
  stillKey,
  stillThumbUrl,
  versionLabel,
} from "./helpers";

export function VersionPicker({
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
export function StageNav({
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

// One filmstrip frame: in select mode a click anywhere on it toggles the
// still instead of picking it as A or B.
function FilmstripFrame({
  item,
  idx,
  isCur,
  isA,
  compareA,
  currentRef,
  onSelect,
  onBroken,
}: {
  item: BoardProgressStill;
  idx: number;
  isCur: boolean;
  isA: boolean;
  compareA: number | null;
  currentRef?: React.Ref<HTMLButtonElement>;
  onSelect: (idx: number, shift: boolean) => void;
  onBroken: (item: BoardProgressStill) => void;
}) {
  const { selecting, selected, onClick } = useStillSelect(item);
  const [thumbFailed, setThumbFailed] = useState(false);
  const vName = versionLabel(item.still, idx);
  const isVideo = isVideoStill(item.still);
  const isClip = isClipStill(item.still);
  const showPlaceholder = !isVideo && (item.still.no_thumb || thumbFailed);
  return (
    <li className="group relative shrink-0">
      <button
        ref={currentRef}
        type="button"
        onClick={(e) => {
          if (selecting) {
            onClick?.();
            return;
          }
          onSelect(idx, e.shiftKey);
        }}
        title={`${vName} — ${item.still.title}`}
        aria-current={isCur ? "true" : undefined}
        className={`relative w-44 border bg-transparent p-0 text-left ${
          isCur
            ? "border-fg text-fg"
            : isA
              ? "border-fg-muted text-fg"
              : "border-border text-fg-muted hover:border-border-strong hover:text-fg"
        } ${selecting ? "cursor-pointer" : ""} ${selected ? stillSelectedClass : ""}`}
      >
        <div className="relative aspect-video w-full overflow-hidden bg-[#0a0a0a]">
          {isVideo ? (
            <>
              <video
                src={videoFirstFrameUrl(stillThumbUrl(item, FILMSTRIP_THUMB_CSS_WIDTH))}
                preload="metadata"
                muted
                playsInline
                aria-label={`${item.still.caption} (${vName}) clip`}
                onError={() => onBroken(item)}
                className="h-full w-full object-contain"
              />
              <span
                aria-hidden
                className="pointer-events-none absolute right-1 bottom-1 bg-black/75 px-1 font-mono text-[10px] text-fg-soft"
              >
                ▶
              </span>
            </>
          ) : showPlaceholder ? (
            <span className="flex h-full w-full items-center justify-center px-2 text-center font-mono text-[10px] text-fg-dim">
              {isClip ? "▶ Clip" : "No preview"}
            </span>
          ) : (
            <>
              <img
                src={stillThumbUrl(item, FILMSTRIP_THUMB_CSS_WIDTH)}
                alt={`${item.still.caption} (${vName})`}
                loading="lazy"
                decoding="async"
                onError={() => setThumbFailed(true)}
                className="h-full w-full object-contain"
              />
              {isClip && (
                <span
                  aria-hidden
                  className="pointer-events-none absolute right-1 bottom-1 bg-black/75 px-1 font-mono text-[10px] text-fg-soft"
                >
                  ▶
                </span>
              )}
            </>
          )}
        </div>
        <div className="flex items-center gap-1.5 px-2 py-1.5 font-mono text-[12px]">
          <span className="min-w-0 flex-1 truncate">{vName}</span>
          <span className="text-fg-dim">{idx + 1}</span>
        </div>
        {(isA || (compareA != null && isCur)) && (
          <span className="absolute top-1 left-1 flex gap-1">
            {isA && <span className="bg-fg-muted px-1.5 font-mono text-[11px] text-bg">A</span>}
            {compareA != null && isCur && (
              <span className="bg-fg px-1.5 font-mono text-[11px] text-bg">B</span>
            )}
          </span>
        )}
      </button>
      <StillCheckbox item={item} version={vName} />
    </li>
  );
}

export function Filmstrip({
  items,
  current,
  compareA,
  onSelect,
  onBroken,
}: {
  items: BoardProgressStill[];
  current: number;
  compareA: number | null;
  onSelect: (idx: number, shift: boolean) => void;
  onBroken: (item: BoardProgressStill) => void;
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
      {items.map((item, idx) => (
        <FilmstripFrame
          key={stillKey(item)}
          item={item}
          idx={idx}
          isCur={idx === current}
          isA={compareA === idx}
          compareA={compareA}
          currentRef={idx === current ? currentRef : undefined}
          onSelect={onSelect}
          onBroken={onBroken}
        />
      ))}
    </ul>
  );
}
