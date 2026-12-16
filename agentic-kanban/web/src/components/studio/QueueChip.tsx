import { useQuery } from "@tanstack/react-query";
import type { QueueSummary } from "@/api/client";
import { api } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { queueChipLabel, queueChipTitle, queueTone, type QueueTone } from "./shell";

const POLL_MS = 5000;

const TONE_CLASS: Record<QueueTone, string> = {
  running: "border-border text-success hover:border-success",
  stalled: "border-danger bg-danger/15 text-danger hover:bg-danger/25 hover:text-fg",
  idle: "border-border text-fg-dim hover:border-border-strong hover:text-fg",
};

// useQueue polls a board's work queue summary (GET /api/boards/{id}/queue).
export function useQueue(boardId: number | null) {
  return useQuery({
    queryKey: queryKeys.queue(boardId ?? 0),
    queryFn: () => api.queue(boardId!),
    enabled: boardId != null && boardId > 0,
    refetchInterval: POLL_MS,
    retry: false,
  });
}

// QueueChip is the top bar's queue state: "● RUNNING 1/2 · READY 3", red
// when stalled. A click hands the summary to onOpen, which jumps to the
// stalled worker's ticket or the first waiting question.
export function QueueChip({
  boardId,
  onOpen,
}: {
  boardId: number | null;
  onOpen: (summary: QueueSummary | null) => void;
}) {
  const q = useQueue(boardId).data ?? null;
  const tone = queueTone(q);
  return (
    <button
      type="button"
      data-queue-state={tone}
      title={queueChipTitle(q)}
      onClick={() => onOpen(q)}
      className={`max-w-[46vw] truncate border px-2.5 py-1 font-mono text-[12px] font-medium tracking-[0.03em] ${TONE_CLASS[tone]}`}
    >
      {queueChipLabel(q)}
    </button>
  );
}
