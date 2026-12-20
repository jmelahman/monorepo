import { useQuery } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { api, type Session } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { buildTaskRows, type TaskTone } from "./studio/ticketPane";

const TONE_CLASS: Record<TaskTone, string> = {
  running: "text-accent-500",
  passed: "text-success",
  failed: "text-danger",
  queued: "text-warning",
  neutral: "text-fg-dim",
};

/**
 * Read-only flat list of a ticket's jobs, task runs, and PR checks, matching
 * native `render_ticket_tasks` (native/linux/src/ui/ticket/render.rs).
 */
export function TasksPanel({ ticketId, session }: { ticketId: number; session: Session | null }) {
  const sessionId = session?.id ?? null;
  const hasPr = sessionId != null && session?.pr_number != null && session.pr_number > 0;

  const jobsQ = useQuery({
    queryKey: queryKeys.ticketJobs(ticketId),
    queryFn: () => api.listTicketJobs(ticketId),
    refetchInterval: 3000,
  });
  const runsQ = useQuery({
    queryKey: queryKeys.runs(sessionId ?? 0),
    queryFn: () => api.listTaskRuns(sessionId as number),
    enabled: sessionId != null,
    refetchInterval: 2000,
  });
  // Only fetched (and polled) when the session has a PR, like native.
  const prQ = useQuery({
    queryKey: queryKeys.prDetail(sessionId ?? 0),
    queryFn: () => api.prDetail(sessionId as number),
    enabled: hasPr,
    staleTime: 30_000,
    refetchInterval: (q) => ((q.state.data?.checks?.pending ?? 0) > 0 ? 15_000 : 60_000),
    retry: false,
  });

  const [nowSecs, setNowSecs] = useState(() => Math.floor(Date.now() / 1000));
  const jobs = jobsQ.data ?? [];
  const runs = runsQ.data ?? [];
  const prDetail = hasPr ? prQ.data : undefined;
  const rows = buildTaskRows(jobs, runs, prDetail, nowSecs);
  const hasRunning = rows.some((r) => r.tone === "running");

  useEffect(() => {
    if (!hasRunning) return;
    const t = setInterval(() => setNowSecs(Math.floor(Date.now() / 1000)), 5000);
    return () => clearInterval(t);
  }, [hasRunning]);

  const runsSettled = sessionId == null || !runsQ.isPending;
  const prSettled = !hasPr || !prQ.isPending;
  const loaded = !jobsQ.isPending && runsSettled && prSettled;
  // Native reports an error only when both jobs and task runs fail; without a
  // session there are no runs to fail, so a jobs error shows the empty card.
  const error = jobsQ.isError && sessionId != null && runsQ.isError ? jobsQ.error : null;

  if (!loaded) return <TasksCard title="Loading tasks…" />;
  if (error)
    return (
      <TasksCard
        title="Could not load tasks"
        body={error instanceof Error ? error.message : String(error)}
      />
    );
  if (rows.length === 0) {
    return (
      <TasksCard
        title="No tasks or checks yet"
        body="Jobs, task runs, and PR checks for this ticket appear here."
      />
    );
  }

  return (
    <div className="h-full overflow-y-auto px-5 py-4 text-sm [scrollbar-gutter:stable]">
      <ul className="divide-y divide-border border border-border bg-bg" data-tasks-list>
        {rows.map((row) => (
          <li key={row.key} className="flex items-center justify-between gap-3 px-3.5 py-2.5">
            <span className="min-w-0 flex-1 truncate text-fg">{row.title}</span>
            <span className={`shrink-0 font-mono text-xs ${TONE_CLASS[row.tone]}`}>{row.meta}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}

function TasksCard({ title, body }: { title: string; body?: string }) {
  return (
    <div className="p-5">
      <div className="flex flex-col items-center gap-1.5 border border-border bg-surface/40 px-6 py-8 text-center">
        <div className="text-sm text-fg-dim">{title}</div>
        {body && <div className="font-mono text-[11px] text-fg-dim">{body}</div>}
      </div>
    </div>
  );
}
