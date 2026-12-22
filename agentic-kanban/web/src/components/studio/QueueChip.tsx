import { useQuery } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import type { UsageWorker } from "@/api/client";
import { api } from "@/api/client";
import { queuedCount } from "@/api/director";
import { queryKeys } from "@/api/keys";
import { useClickOutside } from "@/hooks/useClickOutside";
import { ignoreNotFound } from "../studioHelpers";
import {
  activityLabel,
  fallbackUsageWorkers,
  formatDuration,
  harnessUsageChip,
  harnessUsageWarning,
  queueChipLabel,
  queueChipTitle,
  queueTone,
  usageCompactSummary,
  usageHarnessFreshness,
  usageHarnessTooltip,
  usageHarnessWindows,
  usageWorkerGroups,
  usageWorkerGroupsFromWorkers,
  workerDurationSeconds,
  type QueueTone,
} from "./shell";

const POLL_MS = 5000;

const TONE_CLASS: Record<QueueTone, string> = {
  running: "border-border text-success hover:border-success",
  stalled: "border-danger bg-danger/15 text-danger hover:bg-danger/25 hover:text-fg",
  idle: "border-border text-fg-dim hover:border-border-strong hover:text-fg",
};

// useQueue polls a board's work queue summary (GET /api/boards/{id}/queue).
function useQueue(boardId: number | null) {
  return useQuery({
    queryKey: queryKeys.queue(boardId ?? 0),
    queryFn: () => api.queue(boardId!),
    enabled: boardId != null && boardId > 0,
    refetchInterval: POLL_MS,
    retry: false,
  });
}

// QueueChip is the top bar's agent status / queue dropdown. The button keeps
// the compact queue state plus any plan usage; clicking opens the queue
// details, per-harness usage and running workers grouped by harness.
export function QueueChip({
  boardId,
  boardName,
  onOpenTicket,
}: {
  boardId: number | null;
  boardName?: string;
  onOpenTicket: (boardId: number, ticketId: number) => void;
}) {
  const q = useQueue(boardId).data ?? null;
  const usageQ = useQuery({
    queryKey: queryKeys.usage,
    queryFn: () => ignoreNotFound(() => api.usage(), null),
    refetchInterval: POLL_MS,
    retry: false,
  });
  const usage = usageQ.data ?? null;
  const tone = queueTone(q);
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement | null>(null);
  useClickOutside(ref, () => setOpen(false), { enabled: open });
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        setOpen(false);
      }
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, [open]);

  const displayWorkers: UsageWorker[] =
    usage?.workers && usage.workers.length > 0 ? usage.workers : fallbackUsageWorkers(q, boardName);
  const groups =
    usage?.workers && usage.workers.length > 0
      ? usageWorkerGroups(usage)
      : usageWorkerGroupsFromWorkers(displayWorkers, usage?.harnesses ?? []);
  const compact = usageCompactSummary(usage);
  const reviewing = q?.reviewing_workers ?? 0;
  const stateText =
    tone === "running"
      ? q && q.running_workers === 0 && reviewing > 0
        ? "● REVIEWING"
        : "● RUNNING"
      : tone === "stalled"
        ? "● STALLED"
        : "○ IDLE";

  return (
    <div ref={ref} className="relative min-w-0">
      <button
        type="button"
        data-queue-state={tone}
        aria-haspopup="dialog"
        aria-expanded={open}
        title={usage ? `${queueChipTitle(q)}\n${compact}` : queueChipTitle(q)}
        onClick={() => setOpen((v) => !v)}
        className={`block max-w-[min(46vw,100%)] truncate border px-2.5 py-1 font-mono text-[12px] font-medium tracking-[0.03em] ${TONE_CLASS[tone]}`}
      >
        {queueChipLabel(q, usage)}
      </button>
      {open && (
        <dialog
          open
          aria-label="Agent status and usage"
          className="absolute left-auto right-0 top-full z-(--z-popover) m-0 mt-1 max-h-[75vh] w-[440px] max-w-[calc(100vw-2rem)] overflow-y-auto border border-border-strong bg-bg p-3 font-mono text-[12px] text-fg shadow-lg"
        >
          <section aria-label="Queue">
            <div className="flex items-center justify-between gap-2">
              <span
                className={
                  tone === "stalled"
                    ? "text-danger"
                    : tone === "running"
                      ? "text-success"
                      : "text-fg-muted"
                }
              >
                {stateText}
              </span>
              <span className="text-fg-muted">QUEUED {q ? queuedCount(q) : 0}</span>
            </div>
            {q?.reason &&
              (q.stalled_session && q.stalled_session.ticket_id > 0 ? (
                <button
                  type="button"
                  onClick={() => {
                    setOpen(false);
                    onOpenTicket(q.board_id, q.stalled_session!.ticket_id);
                  }}
                  className="mt-1 block border-0 bg-transparent p-0 text-left text-[11px] text-danger underline underline-offset-2 hover:text-fg"
                >
                  {q.reason}
                </button>
              ) : (
                <div className="mt-1 text-[11px] text-danger">{q.reason}</div>
              ))}
            {q && (
              <div className="mt-0.5 text-[11px] text-fg-dim">
                {q.running_workers} working · {reviewing} reviewing · {q.waiting_workers} waiting ·{" "}
                {q.active_workers}/{q.slots} slots
                {q.global_limit != null &&
                  ` · ${q.global_used ?? 0}/${q.global_limit} on all boards`}
              </div>
            )}
          </section>

          {usage && usage.harnesses.length > 0 && (
            <section aria-label="Usage" className="mt-3 border-t border-border pt-2">
              <div className="mb-1.5 text-[11px] uppercase tracking-[0.06em] text-fg-muted">
                Harnesses
              </div>
              <ul className="flex flex-col gap-1">
                {usage.harnesses.map((h) => {
                  const freshness = usageHarnessFreshness(h);
                  const windows = usageHarnessWindows(h);
                  return (
                    <li
                      key={h.id}
                      title={usageHarnessTooltip(h)}
                      className={`flex flex-col gap-0.5 ${
                        harnessUsageWarning(h)
                          ? "text-warning"
                          : h.plan?.stale
                            ? "text-fg-dim"
                            : "text-fg"
                      }`}
                    >
                      <div className="flex items-center justify-between gap-2">
                        <span className="truncate">{harnessUsageChip(h)}</span>
                        {freshness && (
                          <span
                            title={usageHarnessTooltip(h)}
                            className="shrink-0 text-[10px] text-fg-dim"
                          >
                            {freshness}
                          </span>
                        )}
                      </div>
                      {windows.length > 0 && (
                        <ul className="flex flex-col gap-0.5 pl-2 text-[11px] text-fg-muted">
                          {windows.map((w) => (
                            <li
                              key={w.label}
                              className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-0.5"
                            >
                              <span className="shrink-0 whitespace-nowrap">{w.label}</span>
                              <span className="ml-auto whitespace-nowrap text-right">{w.text}</span>
                            </li>
                          ))}
                        </ul>
                      )}
                    </li>
                  );
                })}
              </ul>
            </section>
          )}

          <section aria-label="Running workers" className="mt-3 border-t border-border pt-2">
            <div className="mb-1.5 flex items-center justify-between text-[11px] uppercase tracking-[0.06em] text-fg-muted">
              <span>Running workers</span>
              <span>{displayWorkers.length}</span>
            </div>
            {displayWorkers.length === 0 ? (
              <div className="text-[11px] text-fg-dim">No running workers</div>
            ) : (
              <div className="flex flex-col gap-2">
                {groups.map((g) => (
                  <div key={g.harness}>
                    <div className="mb-0.5 text-[10px] uppercase tracking-[0.06em] text-fg-dim">
                      {g.label} · {g.workers.length}
                    </div>
                    <ul className="flex flex-col">
                      {g.workers.map((w) => {
                        const title = w.title || w.slug || `Session ${w.session_id}`;
                        const dur = formatDuration(workerDurationSeconds(w));
                        return (
                          <li key={`${w.harness}-${w.session_id}`}>
                            <button
                              type="button"
                              disabled={w.ticket_id <= 0}
                              onClick={() => {
                                if (w.ticket_id <= 0) return;
                                setOpen(false);
                                onOpenTicket(w.board_id || boardId || 0, w.ticket_id);
                              }}
                              className="flex w-full flex-col gap-0.5 border-0 bg-transparent px-1 py-1 text-left text-fg hover:bg-surface-2 disabled:cursor-default disabled:opacity-70"
                            >
                              <span className="truncate">{title}</span>
                              <span className="truncate text-[11px] text-fg-muted">
                                {[w.project, activityLabel(w.activity, w.column), dur]
                                  .filter(Boolean)
                                  .join(" · ")}
                              </span>
                            </button>
                          </li>
                        );
                      })}
                    </ul>
                  </div>
                ))}
              </div>
            )}
          </section>
        </dialog>
      )}
    </div>
  );
}
