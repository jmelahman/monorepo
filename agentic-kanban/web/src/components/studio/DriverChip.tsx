import { useEffect, useRef, useState } from "react";
import type { Board, DirectorAgent, DirectorStatus } from "@/api/client";
import { Button } from "../Button";
import { DIRECTOR_DRIVERS, directorAgentLabel, formatDriverChip } from "./shell";

// DriverChip is the `[Antigravity ▾]` button in the director dock header and
// its popover menu: board selector, harness switcher, live status and
// Start/Resume/Pause action.
export function DriverChip({
  director,
  withDirector,
  onChoose,
  status,
  busy,
  onStart,
  onPause,
  onSwitchAgent,
  error,
  onClearError,
}: {
  director: Board;
  withDirector: Board[];
  onChoose: (id: number) => void;
  status: DirectorStatus | undefined;
  busy: boolean;
  onStart: () => void;
  onPause: () => void;
  onSwitchAgent: (agent: DirectorAgent) => void;
  error: string | null;
  onClearError: () => void;
}) {
  const [open, setOpen] = useState(false);
  const [openUp, setOpenUp] = useState(false);
  const containerRef = useRef<HTMLDivElement | null>(null);
  const triggerRef = useRef<HTMLButtonElement | null>(null);

  useEffect(() => {
    if (!open) return;
    const onPointerDown = (e: PointerEvent) => {
      if (containerRef.current && !containerRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        setOpen(false);
        triggerRef.current?.focus();
      }
    };
    window.addEventListener("pointerdown", onPointerDown);
    window.addEventListener("keydown", onKeyDown, true);
    return () => {
      window.removeEventListener("pointerdown", onPointerDown);
      window.removeEventListener("keydown", onKeyDown, true);
    };
  }, [open]);

  const toggle = () => {
    if (!open) {
      onClearError();
      const rect = triggerRef.current?.getBoundingClientRect();
      // Open upward when the dock is dragged too short to fit the popover below.
      setOpenUp(rect ? window.innerHeight - rect.bottom < 250 : false);
    }
    setOpen((v) => !v);
  };

  const agent = directorAgentLabel(status?.agent);
  const running = status?.running ?? false;
  const paused = status?.paused ?? false;
  const workers = status?.workers?.length ?? 0;
  const statusWord = !status
    ? "…"
    : running
      ? busy
        ? "Pausing…"
        : "Running"
      : busy
        ? "Starting…"
        : paused
          ? "Paused"
          : "Stopped";

  return (
    <div ref={containerRef} className="relative shrink-0">
      <button
        ref={triggerRef}
        type="button"
        aria-haspopup="dialog"
        aria-expanded={open}
        title={`Director agent: ${agent}`}
        onClick={toggle}
        className="border border-border-strong bg-transparent px-2 py-0.5 font-mono text-[13px] text-fg transition-colors hover:border-accent-500 hover:bg-surface-2 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent-500"
      >
        {formatDriverChip(status?.agent)}
      </button>

      {open && (
        <dialog
          open
          aria-label="Director controls"
          className={`absolute left-0 z-(--z-popover) m-0 flex w-[260px] flex-col gap-2.5 border border-border-strong bg-surface p-3 font-mono text-[12px] text-fg shadow-lg ${
            openUp ? "bottom-full mb-1.5" : "top-full mt-1.5"
          }`}
        >
          <div className="flex flex-col gap-1">
            <label
              htmlFor="director-board-select"
              className="text-[11px] uppercase tracking-[0.06em] text-fg-muted"
            >
              Board
            </label>
            <select
              id="director-board-select"
              aria-label="Director board"
              value={director.id}
              onChange={(e) => {
                onClearError();
                onChoose(Number(e.target.value));
              }}
              className="h-8 w-full cursor-pointer border border-border-strong bg-bg px-2 font-mono text-[12px] text-fg hover:border-accent-500 focus:border-accent-500 focus:outline-none"
            >
              {withDirector.map((b) => (
                <option key={b.id} value={b.id}>
                  {b.name}
                </option>
              ))}
            </select>
          </div>

          <div className="flex flex-col gap-1.5">
            <div className="flex items-center justify-between gap-2">
              <span className="text-[11px] uppercase tracking-[0.06em] text-fg-muted">Harness</span>
              <span className="text-[12px] text-accent-500">{agent}</span>
            </div>
            <div className="grid grid-cols-2 gap-2">
              {DIRECTOR_DRIVERS.map((d) => {
                const active = agent === d.id;
                return (
                  <button
                    key={d.id}
                    type="button"
                    aria-pressed={active}
                    title={`Switch director harness to ${d.id}`}
                    disabled={!status || busy}
                    onClick={() => {
                      if (!active) onSwitchAgent(d.id);
                    }}
                    className={`border px-2.5 py-1.5 text-center font-mono text-[12px] transition-colors disabled:cursor-not-allowed disabled:opacity-50 ${
                      active
                        ? "border-accent-500 bg-accent-600 font-medium text-primary-fg"
                        : "border-border-strong bg-surface-2 text-fg hover:border-accent-500 hover:bg-surface-2/80"
                    }`}
                  >
                    {d.label}
                  </button>
                );
              })}
            </div>
          </div>

          <div className="flex items-center justify-between gap-2 text-[12px] text-fg-muted">
            <span>{statusWord}</span>
            {workers > 0 && <span>{workers === 1 ? "1 worker" : `${workers} workers`}</span>}
          </div>

          {running ? (
            <Button
              size="sm"
              variant="neutral"
              className="w-full justify-center"
              disabled={busy}
              onClick={onPause}
            >
              Pause
            </Button>
          ) : (
            <Button
              size="sm"
              variant="primary"
              className="w-full justify-center"
              disabled={!status || busy}
              onClick={onStart}
            >
              {paused ? "Resume" : "Start"}
            </Button>
          )}

          {error && <p className="text-[11px] text-red-400">{error}</p>}
        </dialog>
      )}
    </div>
  );
}
