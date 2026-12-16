import { useQuery } from "@tanstack/react-query";
import { useEffect, useRef, useState, type PointerEvent } from "react";
import { api, type Board } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { formatBinding } from "@/keys/serialize";
import { getBinding } from "@/keys/storage";
import { DirectorPanel, useInbox } from "../DirectorDrawer";
import { readJSON, writeJSON } from "../studioHelpers";
import {
  clampDirectorHeight,
  DIRECTOR_DEFAULT_HEIGHT,
  DIRECTOR_MIN_HEIGHT,
  directorStateText,
} from "./shell";

export const DIRECTOR_HEIGHT_KEY = "studio.director.height";

type FocusTicket = (slug: string, opts?: { tab?: "info" | "agent"; openLab?: boolean }) => void;

function shortcutHint(actionId: string): string {
  const b = getBinding(actionId);
  return b ? ` (${formatBinding(b)})` : "";
}

// DirectorDock is the full-width director along the bottom of the Studio:
// a drag divider on top, a header with Fullscreen and Hide, and the
// director's terminal. Hidden, it folds to a thin bar with the state and
// waiting count; fullscreen, it takes the whole main area.
export function DirectorDock({
  director,
  withDirector,
  onChoose,
  hidden,
  onHiddenChange,
  fullscreen,
  onFullscreenChange,
  onFocusTicket,
  hasLabs,
}: {
  director: Board;
  withDirector: Board[];
  onChoose: (id: number) => void;
  hidden: boolean;
  onHiddenChange: (hidden: boolean) => void;
  fullscreen: boolean;
  onFullscreenChange: (fullscreen: boolean) => void;
  onFocusTicket: FocusTicket;
  hasLabs: boolean;
}) {
  const waiting = useInbox(director.id, true).data?.length ?? 0;
  const statusQ = useQuery({
    queryKey: queryKeys.director(director.id),
    queryFn: () => api.director(director.id),
    refetchInterval: 4000,
  });
  const state = directorStateText(statusQ.data);
  const [height, setHeight] = useState(() =>
    readJSON<number>(DIRECTOR_HEIGHT_KEY, DIRECTOR_DEFAULT_HEIGHT),
  );

  useEffect(() => {
    const base = document.title.replace(/^\(\d+\) /, "");
    document.title = waiting > 0 ? `(${waiting}) ${base}` : base;
    return () => {
      document.title = base;
    };
  }, [waiting]);

  if (hidden) {
    return (
      <button
        type="button"
        aria-label="Show the director"
        title={`Show the director${shortcutHint("director.hide")}`}
        onClick={() => onHiddenChange(false)}
        className="flex h-9 w-full shrink-0 items-center gap-3.5 border-t border-border bg-bg px-5 font-mono text-[12px] text-fg-muted hover:bg-surface-2 hover:text-fg"
      >
        <span className="uppercase tracking-[0.08em] text-accent-500">Director</span>
        <span data-director-state>{state}</span>
        {waiting > 0 && (
          <span className="border border-accent-500/40 bg-accent-500/15 px-1.5 text-accent-500">
            {waiting} waiting
          </span>
        )}
        <span className="ml-auto">Show</span>
      </button>
    );
  }

  return (
    <aside
      aria-label="Director"
      data-fullscreen={fullscreen || undefined}
      style={
        fullscreen
          ? undefined
          : {
              height: `min(${height}px, calc(100% - ${DIRECTOR_MIN_HEIGHT}px))`,
              minHeight: DIRECTOR_MIN_HEIGHT,
            }
      }
      className={`flex min-w-0 flex-col bg-bg ${fullscreen ? "min-h-0 flex-1" : "shrink-0"}`}
    >
      {!fullscreen && <DockDivider height={height} onHeight={setHeight} />}
      <div className="flex h-10 shrink-0 items-center gap-3 border-b border-border px-5 font-mono text-[13px]">
        <span className="shrink-0 uppercase tracking-[0.08em] text-accent-500">Director</span>
        {withDirector.length > 1 && (
          <select
            aria-label="Whose director"
            className="h-7 min-w-0 cursor-pointer border border-border-strong bg-bg px-2 font-mono text-[12px] text-fg"
            value={director.id}
            onChange={(e) => onChoose(Number(e.target.value))}
          >
            {withDirector.map((b) => (
              <option key={b.id} value={b.id}>
                {b.name}
              </option>
            ))}
          </select>
        )}
        <span data-director-state className="truncate text-[12px] text-fg-muted">
          {state}
        </span>
        <div className="ml-auto flex shrink-0 items-center gap-4 text-[12px]">
          <button
            type="button"
            aria-pressed={fullscreen}
            title={`${fullscreen ? "Restore the split view" : "Fullscreen the director"}${shortcutHint("director.fullscreen")}`}
            className="text-fg-muted hover:text-accent-500"
            onClick={() => onFullscreenChange(!fullscreen)}
          >
            {fullscreen ? "Restore" : "Fullscreen"}
          </button>
          <button
            type="button"
            title={`Hide the director${shortcutHint("director.hide")}`}
            className="text-fg-muted hover:text-accent-500"
            onClick={() => onHiddenChange(true)}
          >
            Hide
          </button>
        </div>
      </div>
      <DirectorPanel boardId={director.id} onFocusTicket={onFocusTicket} hasLabs={hasLabs} />
    </aside>
  );
}

// DockDivider is the drag handle on the dock's top edge. Dragging sets the
// dock's height, remembered in localStorage when the drag ends.
function DockDivider({ height, onHeight }: { height: number; onHeight: (h: number) => void }) {
  const drag = useRef<{ bottom: number; available: number } | null>(null);

  const onPointerDown = (e: PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    e.preventDefault();
    e.currentTarget.setPointerCapture(e.pointerId);
    // The dock's parent is the studio column: the space the divider splits.
    const rect = e.currentTarget.closest("aside")?.parentElement?.getBoundingClientRect();
    drag.current = {
      bottom: rect?.bottom ?? window.innerHeight,
      available: rect?.height ?? window.innerHeight,
    };
  };
  const onPointerMove = (e: PointerEvent<HTMLDivElement>) => {
    const d = drag.current;
    if (d) onHeight(clampDirectorHeight(d.bottom - e.clientY, d.available));
  };
  // Handlers are rebuilt every render, so height here is the dragged one.
  const onPointerUp = (e: PointerEvent<HTMLDivElement>) => {
    if (!drag.current) return;
    drag.current = null;
    e.currentTarget.releasePointerCapture(e.pointerId);
    writeJSON(DIRECTOR_HEIGHT_KEY, height);
  };

  return (
    <div
      data-dock-divider
      title="Drag to resize the director"
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={onPointerUp}
      onPointerCancel={onPointerUp}
      className="group relative z-10 h-px shrink-0 cursor-row-resize touch-none bg-border"
    >
      {/* A taller invisible hit area around the 1px line. */}
      <span className="absolute inset-x-0 -top-1 -bottom-1 group-hover:bg-accent-500/60" />
    </div>
  );
}
