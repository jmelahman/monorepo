import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState, type PointerEvent } from "react";
import { api, formatApiError, type Board, type DirectorAgent } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { formatBinding } from "@/keys/serialize";
import { getBinding } from "@/keys/storage";
import {
  WINDOW_ICON_BUTTON_CLASS,
  WindowMaximizeIcon,
  WindowMinimizeIcon,
  WindowRestoreIcon,
} from "@/icons";
import { useToast } from "@/toast";
import { useInbox } from "./useInbox";
import { readJSON, writeJSON } from "../studioHelpers";
import { DirectorBody, type DirectorTab } from "./DirectorBody";
import { DriverChip } from "./DriverChip";
import {
  clampDirectorHeight,
  DIRECTOR_DEFAULT_HEIGHT,
  DIRECTOR_MIN_HEIGHT,
  directorStateText,
} from "./shell";
import type { FocusTicket } from "./WaitingOnYou";

export const DIRECTOR_HEIGHT_KEY = "studio.director.height";

function shortcutHint(actionId: string): string {
  const b = getBinding(actionId);
  return b ? ` (${formatBinding(b)})` : "";
}

// DirectorDock is the full-width director along the bottom of the Studio:
// a drag divider on top, a header with the driver chip, state, Fullscreen and
// Hide, and the director's terminal beside the WAITING ON YOU column. Hidden,
// it folds to a thin bar with the state and waiting count; fullscreen, it
// takes the whole main area.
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
  tab,
  onTabChange,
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
  tab: DirectorTab;
  onTabChange: (tab: DirectorTab) => void;
}) {
  const qc = useQueryClient();
  const { push } = useToast();
  const waiting = useInbox(director.id, true).data?.length ?? 0;
  const statusQ = useQuery({
    queryKey: queryKeys.director(director.id),
    queryFn: () => api.director(director.id),
    refetchInterval: 4000,
  });

  const [popoverError, setPopoverError] = useState<string | null>(null);

  const powerMut = useMutation({
    mutationFn: (action: "start" | "stop") =>
      action === "start" ? api.startDirector(director.id) : api.stopDirector(director.id),
    onSuccess: (s) => {
      setPopoverError(null);
      qc.setQueryData(queryKeys.director(director.id), s);
    },
    onError: (e) => {
      const msg = formatApiError(e);
      setPopoverError(msg);
      push("error", msg);
    },
  });

  const agentMut = useMutation({
    mutationFn: (agent: DirectorAgent) => api.setDirectorAgent(director.id, agent),
    onSuccess: (s) => {
      setPopoverError(null);
      qc.setQueryData(queryKeys.director(director.id), s);
    },
    onError: (e) => {
      const msg = formatApiError(e);
      setPopoverError(msg);
      push("error", msg);
    },
  });

  const busy = powerMut.isPending || agentMut.isPending;
  const state = directorStateText(statusQ.data, busy);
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
        className="flex h-9 w-full shrink-0 items-center gap-3.5 border-t border-accent-500/35 bg-bg px-5 font-mono text-[12px] text-fg-muted hover:bg-surface-2 hover:text-fg"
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
      <div className="flex h-10 shrink-0 items-center gap-3 border-t border-accent-500/35 border-b border-b-border px-5 font-mono text-[13px]">
        <div
          role="tablist"
          aria-label="Director view"
          className="flex h-full shrink-0 items-center gap-4"
        >
          {(
            [
              ["director", "Director", "The director's terminal: type to talk to it"],
              ["terminal", "Terminal", "A shell at the board's checkout"],
            ] as const
          ).map(([id, label, title]) => {
            const active = tab === id;
            return (
              <button
                key={id}
                type="button"
                role="tab"
                aria-selected={active}
                title={title}
                onClick={() => onTabChange(id)}
                className={`flex h-full items-center border-b-2 text-[13px] uppercase tracking-[0.08em] ${
                  active
                    ? "border-accent-500 text-accent-500"
                    : "border-transparent text-fg-muted hover:text-fg"
                }`}
              >
                {label}
              </button>
            );
          })}
        </div>
        <DriverChip
          director={director}
          withDirector={withDirector}
          onChoose={(id) => {
            setPopoverError(null);
            onChoose(id);
          }}
          status={statusQ.data}
          busy={busy}
          onStart={() => powerMut.mutate("start")}
          onStop={() => powerMut.mutate("stop")}
          onSwitchAgent={(agent) => agentMut.mutate(agent)}
          error={popoverError}
          onClearError={() => setPopoverError(null)}
        />
        <span data-director-state className="truncate text-[12px] text-fg-muted">
          {state}
        </span>
        <div className="ml-auto flex shrink-0 items-center gap-1 text-[12px]">
          <button
            type="button"
            aria-pressed={fullscreen}
            title={`${fullscreen ? "Restore the split view" : "Fullscreen the director"}${shortcutHint("director.fullscreen")}`}
            aria-label={fullscreen ? "Restore" : "Fullscreen"}
            className={WINDOW_ICON_BUTTON_CLASS}
            onClick={() => onFullscreenChange(!fullscreen)}
          >
            {fullscreen ? <WindowRestoreIcon size={16} /> : <WindowMaximizeIcon size={16} />}
          </button>
          <button
            type="button"
            title={`Hide the director${shortcutHint("director.hide")}`}
            aria-label="Hide"
            className={WINDOW_ICON_BUTTON_CLASS}
            onClick={() => onHiddenChange(true)}
          >
            <WindowMinimizeIcon size={16} />
          </button>
        </div>
      </div>
      <DirectorBody
        key={director.id}
        boardId={director.id}
        status={statusQ.data}
        busy={busy}
        onStart={() => powerMut.mutate("start")}
        onFocusTicket={onFocusTicket}
        hasLabs={hasLabs}
        tab={tab}
      />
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
