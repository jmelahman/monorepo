import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import {
  api,
  attachmentUrl,
  formatApiError,
  jobOutputUrl,
  type Job,
  type Lab,
  type LabParam,
  type ProgressStill,
} from "@/api/client";
import { queryKeys } from "@/api/keys";
import { Button } from "./Button";

const IMAGE_EXT_RE = /\.(png|jpe?g|webp|gif)$/i;

type ParamValue = number | string | boolean;

function defaultValues(params: LabParam[]): Record<string, ParamValue> {
  const out: Record<string, ParamValue> = {};
  for (const p of params) {
    if (p.default !== undefined) {
      out[p.name] = p.default;
    } else if (p.type === "number") {
      out[p.name] = p.min ?? 0;
    } else if (p.type === "bool") {
      out[p.name] = false;
    } else if (p.type === "enum") {
      out[p.name] = p.options?.[0] ?? "";
    }
  }
  return out;
}

function fileStem(path: string): string {
  const base = path.split(/[/\\]/).pop() ?? path;
  return base.replace(/\.[^.]+$/, "").toLowerCase();
}

function findBaseline(
  outputPath: string,
  progressStills: ProgressStill[],
): ProgressStill | undefined {
  const stem = fileStem(outputPath);
  const normalizedStem = stem.replace(/[_-]+/g, " ");
  // Search newest first so the baseline is the most recent version on the board.
  for (let i = progressStills.length - 1; i >= 0; i--) {
    const s = progressStills[i];
    const cap = s.caption.trim().toLowerCase();
    if (cap === stem || cap === normalizedStem) {
      return s;
    }
  }
  return undefined;
}

export function LabsView({
  boardId,
  labs,
  progressStills,
  sessionId,
}: {
  boardId: number;
  labs: Lab[];
  progressStills: ProgressStill[];
  sessionId?: number;
}) {
  const jobsQ = useQuery({
    queryKey: queryKeys.boardJobs(boardId),
    queryFn: () => api.listBoardJobs(boardId),
    retry: false,
    refetchInterval: (q) => {
      const list = q.state.data ?? [];
      return list.some((j) => j.state === "queued" || j.state === "running") ? 2000 : 10_000;
    },
  });

  const jobs = jobsQ.data;
  const latestJobByLab = useMemo(() => {
    const map = new Map<string, Job>();
    for (const j of jobs ?? []) {
      if (!j.name?.startsWith("lab:")) continue;
      const labName = j.name.slice(4);
      const prev = map.get(labName);
      if (!prev || j.id > prev.id) {
        map.set(labName, j);
      }
    }
    return map;
  }, [jobs]);

  if (labs.length === 0) {
    return <p className="text-xs text-fg-muted">No labs defined in .board/labs/.</p>;
  }

  return (
    <div className="flex flex-col gap-4">
      {labs.map((lab) => (
        <LabCard
          key={lab.name}
          boardId={boardId}
          lab={lab}
          latestJob={latestJobByLab.get(lab.name)}
          progressStills={progressStills}
          sessionId={sessionId}
        />
      ))}
    </div>
  );
}

function LabCard({
  boardId,
  lab,
  latestJob,
  progressStills,
  sessionId,
}: {
  boardId: number;
  lab: Lab;
  latestJob?: Job;
  progressStills: ProgressStill[];
  sessionId?: number;
}) {
  const qc = useQueryClient();
  const params = lab.params ?? [];
  const [values, setValues] = useState<Record<string, ParamValue>>(() => defaultValues(params));

  const runMut = useMutation({
    mutationFn: () => api.runLab(boardId, lab.name, values, sessionId),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: queryKeys.boardJobs(boardId) });
    },
  });

  const active = latestJob && (latestJob.state === "queued" || latestJob.state === "running");

  const imageOutputs = useMemo(() => {
    if (!latestJob?.outputs) return [];
    return latestJob.outputs
      .map((path, index) => ({ path, index }))
      .filter((o) => IMAGE_EXT_RE.test(o.path));
  }, [latestJob]);

  const setVal = (name: string, next: ParamValue) => {
    setValues((prev) => ({ ...prev, [name]: next }));
  };

  return (
    <section className="flex flex-col gap-3 rounded border border-border bg-surface p-3">
      <div className="flex items-center justify-between gap-2">
        <div className="min-w-0">
          <h3 className="truncate text-sm font-medium text-fg">{lab.title}</h3>
          <div className="font-mono text-[11px] text-fg-muted">
            {lab.name}
            {lab.resource ? ` · ${lab.resource}` : ""}
          </div>
        </div>
        <Button
          variant="primary"
          size="sm"
          onClick={() => runMut.mutate()}
          disabled={runMut.isPending || Boolean(active)}
        >
          {runMut.isPending ? "Starting..." : active ? latestJob.state : "Run"}
        </Button>
      </div>

      {params.length > 0 && (
        <div className="flex flex-col gap-2">
          {params.map((p) => (
            <LabParamField
              key={p.name}
              param={p}
              value={values[p.name]}
              onChange={(v) => setVal(p.name, v)}
            />
          ))}
        </div>
      )}

      {runMut.isError && <p className="text-xs text-danger">{formatApiError(runMut.error)}</p>}

      {latestJob && (
        <div className="flex flex-col gap-2 border-t border-border pt-2">
          <div className="flex items-center justify-between text-xs text-fg-muted">
            <span>
              Job <span className="font-mono text-fg">#{latestJob.id}</span> ·{" "}
              <span className="font-mono text-fg">{latestJob.state}</span>
            </span>
            {latestJob.error && <span className="text-danger">{latestJob.error}</span>}
          </div>

          {imageOutputs.length > 0 && (
            <div className="flex flex-col gap-3">
              {imageOutputs.map((out) => {
                const baseline = findBaseline(out.path, progressStills);
                const outUrl = jobOutputUrl(latestJob.id, out.index);
                return (
                  <div key={out.path} className="grid grid-cols-2 gap-2">
                    <div className="flex flex-col overflow-hidden rounded border border-border bg-bg">
                      <div className="border-b border-border px-2 py-1 text-[11px] text-fg-muted">
                        Baseline{baseline?.group ? ` (${baseline.group})` : ""}
                      </div>
                      {baseline ? (
                        <img
                          src={attachmentUrl(boardId, baseline.slug, baseline.index)}
                          alt={`Baseline: ${baseline.caption}`}
                          className="aspect-video w-full object-cover"
                        />
                      ) : (
                        <div className="flex aspect-video items-center justify-center text-xs text-fg-muted">
                          No baseline
                        </div>
                      )}
                    </div>
                    <div className="flex flex-col overflow-hidden rounded border border-border bg-bg">
                      <div className="truncate border-b border-border px-2 py-1 text-[11px] text-fg-muted">
                        Lab · {out.path}
                      </div>
                      <img
                        src={outUrl}
                        alt={`Lab output: ${out.path}`}
                        className="aspect-video w-full object-cover"
                      />
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>
      )}
    </section>
  );
}

function LabParamField({
  param,
  value,
  onChange,
}: {
  param: LabParam;
  value: ParamValue;
  onChange: (next: ParamValue) => void;
}) {
  if (param.type === "bool") {
    return (
      <label className="flex cursor-pointer items-center justify-between gap-2 text-xs">
        <span className="font-mono text-fg-muted">{param.name}</span>
        <input
          type="checkbox"
          checked={Boolean(value)}
          onChange={(e) => onChange(e.target.checked)}
          className="h-4 w-4 accent-accent-500"
        />
      </label>
    );
  }

  if (param.type === "enum") {
    return (
      <label className="flex items-center justify-between gap-2 text-xs">
        <span className="font-mono text-fg-muted">{param.name}</span>
        <select
          value={String(value ?? "")}
          onChange={(e) => onChange(e.target.value)}
          className="h-7 rounded border border-border bg-bg px-2 text-xs text-fg"
        >
          {(param.options ?? []).map((opt) => (
            <option key={opt} value={opt}>
              {opt}
            </option>
          ))}
        </select>
      </label>
    );
  }

  const numVal = typeof value === "number" ? value : Number(value) || 0;
  const hasRange = param.min != null && param.max != null;

  return (
    <label className="flex items-center justify-between gap-2 text-xs">
      <span className="shrink-0 font-mono text-fg-muted">{param.name}</span>
      <div className="flex items-center gap-2">
        {hasRange && (
          <input
            type="range"
            min={param.min}
            max={param.max}
            step={param.step ?? "any"}
            value={numVal}
            onChange={(e) => onChange(Number(e.target.value))}
            className="w-28 accent-accent-500"
          />
        )}
        <input
          type="number"
          min={param.min}
          max={param.max}
          step={param.step ?? "any"}
          value={numVal}
          onChange={(e) => onChange(Number(e.target.value))}
          className="h-7 w-20 rounded border border-border bg-bg px-2 font-mono text-xs text-fg"
        />
      </div>
    </label>
  );
}
