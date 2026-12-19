import { useEffect, useRef } from "react";
import { TrashIcon } from "@/icons";
import { type BoardProgressStill, FILM_THUMB_W, stillKey, stillUrl, versionLabel } from "./helpers";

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

export function Filmstrip({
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
