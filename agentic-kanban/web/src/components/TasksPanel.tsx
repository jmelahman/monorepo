import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useMemo, useRef, useState } from "react";
import { api, type Session } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { forwardedPortUrl } from "@/forwardedPort";
import { useCopyFeedback } from "@/hooks/useCopyFeedback";
import { CheckIcon, CopyIcon } from "@/icons";
import { useToast } from "@/toast";
import { Button } from "./Button";
import { formatJobRows, formatRunMeta, type TaskTone } from "./studio/ticketPane";

const TONE_CLASS: Record<TaskTone, string> = {
  running: "text-accent-500",
  passed: "text-success",
  failed: "text-danger",
  queued: "text-warning",
  neutral: "text-fg-dim",
};

export function TasksPanel({
  ticketId,
  session,
  studioMode = false,
}: {
  ticketId: number;
  session: Session | null;
  boardId: number;
  studioMode?: boolean;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const sessionId = session?.id ?? null;
  const sessionRunning = session != null && session.status !== "stopped";

  const jobsQ = useQuery({
    queryKey: queryKeys.ticketJobs(ticketId),
    queryFn: () => api.listTicketJobs(ticketId),
    refetchInterval: 3000,
  });
  const tasksQ = useQuery({
    queryKey: queryKeys.tasks(sessionId ?? 0),
    queryFn: () => api.discoverTasks(sessionId as number),
    enabled: sessionRunning,
  });
  const runsQ = useQuery({
    queryKey: queryKeys.runs(sessionId ?? 0),
    queryFn: () => api.listTaskRuns(sessionId as number),
    enabled: sessionId != null,
    refetchInterval: 2000,
  });
  const portsQ = useQuery({
    queryKey: queryKeys.ports(sessionId ?? 0),
    queryFn: () => api.listPorts(sessionId as number),
    enabled: sessionRunning,
    refetchInterval: 2000,
  });

  const [openOutputId, setOpenOutputId] = useState<number | null>(null);
  const [outputLines, setOutputLines] = useState<string[]>([]);
  const { copied, markCopied, reset: resetCopied } = useCopyFeedback(1500);

  useEffect(() => {
    resetCopied();
    setOutputLines([]);
    if (openOutputId === null) return;
    const es = new EventSource(`/api/task-runs/${openOutputId}/output`);
    es.onmessage = (e) => setOutputLines((prev) => [...prev.slice(-500), e.data]);
    es.addEventListener("end", () => es.close());
    return () => es.close();
  }, [openOutputId, resetCopied]);

  const onCopy = () => {
    navigator.clipboard.writeText(outputLines.join("\n"));
    markCopied();
  };

  const startMut = useMutation({
    mutationFn: (label: string) => api.startTaskRun(session!.id, label),
    onSuccess: (run) => {
      setOpenOutputId(run.id);
      if (sessionId != null) {
        qc.invalidateQueries({ queryKey: queryKeys.runs(sessionId) });
        qc.invalidateQueries({ queryKey: queryKeys.ports(sessionId) });
      }
    },
  });
  const stopMut = useMutation({
    mutationFn: (id: number) => api.stopTaskRun(id),
    onSuccess: () => {
      if (sessionId != null) qc.invalidateQueries({ queryKey: queryKeys.runs(sessionId) });
    },
  });

  const warnings = useMemo(() => tasksQ.data?.warnings ?? [], [tasksQ.data?.warnings]);
  const lastWarningKey = useRef<string>("");
  useEffect(() => {
    const key = warnings.join("\n");
    if (key && key !== lastWarningKey.current) {
      lastWarningKey.current = key;
      for (const w of warnings) toast.push("error", w);
    }
  }, [warnings, toast]);

  const [nowSecs, setNowSecs] = useState(() => Math.floor(Date.now() / 1000));
  const jobs = jobsQ.data ?? [];
  const tasks = tasksQ.data?.tasks ?? [];
  const runs = runsQ.data ?? [];
  const hasRunning =
    jobs.some((j) => j.state === "running") || runs.some((r) => r.status === "running");

  useEffect(() => {
    if (!hasRunning) return;
    const t = setInterval(() => setNowSecs(Math.floor(Date.now() / 1000)), 5000);
    return () => clearInterval(t);
  }, [hasRunning]);

  const jobRows = formatJobRows(jobs, nowSecs);
  const ports = portsQ.data ?? [];
  const portByContainer = new Map(ports.map((p) => [p.container_port, p]));

  if (!studioMode && (!session || session.status === "stopped") && jobRows.length === 0) {
    return <p className="p-4 text-sm text-fg-muted">Start the session to discover tasks.</p>;
  }

  const isLoading = jobsQ.isLoading && (sessionId == null || runsQ.isLoading);
  const isEmpty = jobRows.length === 0 && runs.length === 0 && tasks.length === 0;

  if (studioMode && isLoading) {
    return (
      <div className="p-5">
        <div className="flex flex-col items-center gap-1.5 border border-border bg-surface/40 px-6 py-8 text-center">
          <div className="text-sm text-fg-dim">Loading tasks…</div>
        </div>
      </div>
    );
  }

  if (studioMode && isEmpty) {
    return (
      <div className="p-5">
        <div className="flex flex-col items-center gap-1.5 border border-border bg-surface/40 px-6 py-8 text-center">
          <div className="text-sm text-fg-dim">No tasks or checks yet</div>
          <div className="font-mono text-[11px] text-fg-dim">
            Jobs, task runs, and PR checks for this ticket appear here.
          </div>
        </div>
      </div>
    );
  }

  return (
    <div className="flex h-full flex-col gap-4 overflow-y-auto px-5 py-4 text-sm [scrollbar-gutter:stable]">
      {jobRows.length > 0 && (
        <section>
          <h3 className="mb-2 font-mono text-[12px] font-medium uppercase tracking-[0.08em] text-accent-500">
            Jobs
          </h3>
          <ul className="divide-y divide-border border border-border bg-bg">
            {jobRows.map((row) => (
              <li
                key={row.id}
                className="flex items-center justify-between gap-3 px-3 py-2 text-sm"
              >
                <span className="min-w-0 flex-1 truncate text-fg">{row.title}</span>
                <span className={`shrink-0 font-mono text-xs ${TONE_CLASS[row.tone]}`}>
                  {row.meta}
                </span>
              </li>
            ))}
          </ul>
        </section>
      )}

      {runs.length > 0 && (
        <section>
          <h3 className="mb-2 font-mono text-[12px] font-medium uppercase tracking-[0.08em] text-accent-500">
            Runs
          </h3>
          <ul className="divide-y divide-border border border-border bg-bg">
            {runs.map((r) => {
              const { meta, tone } = formatRunMeta(r, nowSecs);
              return (
                <li key={r.id} className="px-3 py-2">
                  <div className="flex items-center justify-between gap-3">
                    <div className="min-w-0 flex-1">
                      <div className="truncate text-fg">{r.task_label || r.command}</div>
                    </div>
                    <div className="flex shrink-0 items-center gap-2">
                      <span className={`font-mono text-xs ${TONE_CLASS[tone]}`}>{meta}</span>
                      {openOutputId === r.id && (
                        <Button
                          variant="ghost"
                          size="sm"
                          onClick={onCopy}
                          aria-label={copied ? "copied" : "copy output"}
                          title={copied ? "copied" : "copy output"}
                        >
                          {copied ? <CheckIcon /> : <CopyIcon />}
                        </Button>
                      )}
                      <Button
                        variant="ghost"
                        size="sm"
                        onClick={() => setOpenOutputId(openOutputId === r.id ? null : r.id)}
                      >
                        {openOutputId === r.id ? "hide" : "output"}
                      </Button>
                      {r.status === "running" && (
                        <Button
                          variant="neutral"
                          size="sm"
                          onClick={() => stopMut.mutate(r.id)}
                          pending={stopMut.isPending && stopMut.variables === r.id}
                          idleLabel="stop"
                          pendingLabel="stopping…"
                        />
                      )}
                    </div>
                  </div>
                  {openOutputId === r.id && <TaskOutput lines={outputLines} />}
                </li>
              );
            })}
          </ul>
        </section>
      )}

      {(!studioMode || tasks.length > 0) && sessionRunning && (
        <section>
          <h3 className="mb-2 font-mono text-[12px] font-medium uppercase tracking-[0.08em] text-fg-muted">
            Detected tasks
          </h3>
          {tasks.length === 0 && (
            <p className="text-fg-muted">No .vscode/tasks.json or launch.json detected.</p>
          )}
          <ul className="flex flex-col gap-1">
            {tasks.map((t) => {
              const port = t.has_port ? portByContainer.get(t.container_port!) : undefined;
              return (
                <li
                  key={t.label}
                  className="flex items-center justify-between border border-border bg-surface px-3 py-1.5"
                >
                  <div>
                    <div className="font-medium">{t.label}</div>
                    <div className="font-mono text-xs text-fg-muted">
                      {t.command} {t.args?.join(" ")}
                    </div>
                  </div>
                  <div className="flex items-center gap-2">
                    {t.has_port && (
                      <span className="font-mono text-xs text-fg-muted">
                        :{t.container_port}
                        {port && (
                          <a
                            className="ml-1 text-accent-500"
                            href={forwardedPortUrl(port.host_port)}
                            target="_blank"
                            rel="noreferrer"
                          >
                            → :{port.host_port}
                          </a>
                        )}
                      </span>
                    )}
                    <Button
                      variant="primary"
                      size="sm"
                      onClick={() => startMut.mutate(t.label)}
                      pending={startMut.isPending && startMut.variables === t.label}
                      idleLabel="run"
                      pendingLabel="starting…"
                    />
                  </div>
                </li>
              );
            })}
          </ul>
        </section>
      )}
    </div>
  );
}

function TaskOutput({ lines }: { lines: string[] }) {
  const ref = useRef<HTMLPreElement>(null);

  // `lines` isn't referenced inside, but every append produces a new array
  // identity, so listing it as a dep is what triggers the autoscroll.
  useEffect(() => {
    ref.current?.scrollTo({ top: ref.current.scrollHeight });
  }, [lines]);

  return (
    <pre
      ref={ref}
      className="mt-2 max-h-64 overflow-y-auto border border-border bg-bg p-2 font-mono text-xs leading-tight text-fg [scrollbar-gutter:stable]"
    >
      {lines.join("\n")}
    </pre>
  );
}
