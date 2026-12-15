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
import { labParamLabel } from "./studioHelpers";

const IMAGE_EXT_RE = /\.(png|jpe?g|webp|gif)$/i;

const LAB_EXAMPLE_JSON = `{
  "title": "Sun lighting",
  "params": [
    {
      "name": "colour_warmth",
      "label": "Colour warmth",
      "type": "number",
      "min": -1,
      "max": 1,
      "step": 0.1,
      "default": 0
    }
  ],
  "command": "scripts/look.sh --warmth {colour_warmth}",
  "resource": "gpu",
  "shots": ["out/*.png"]
}`;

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

function findBaselineForLab(
  lab: Lab,
  outputPath: string | undefined,
  progressStills: ProgressStill[],
): ProgressStill | undefined {
  if (outputPath) {
    const stem = fileStem(outputPath);
    const normalizedStem = stem.replace(/[_-]+/g, " ");
    for (let i = progressStills.length - 1; i >= 0; i--) {
      const s = progressStills[i];
      const cap = s.caption.trim().toLowerCase();
      if (cap === stem || cap === normalizedStem) return s;
    }
  }
  const labKey = lab.name.toLowerCase();
  for (let i = progressStills.length - 1; i >= 0; i--) {
    const s = progressStills[i];
    if (s.slug.toLowerCase().includes(labKey) || s.caption.toLowerCase().includes(labKey)) {
      return s;
    }
  }
  return progressStills[progressStills.length - 1];
}

export function LabsView({
  boardId,
  labs,
  progressStills,
  sessionId,
}: {
  boardId: number | null;
  labs: Lab[];
  progressStills: ProgressStill[];
  sessionId?: number;
}) {
  const [selectedName, setSelectedName] = useState<string>(labs[0]?.name ?? "");

  const jobsQ = useQuery({
    queryKey: queryKeys.boardJobs(boardId ?? 0),
    queryFn: () => api.listBoardJobs(boardId!),
    enabled: boardId != null && labs.length > 0,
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

  if (boardId == null || labs.length === 0) {
    return (
      <div className="flex h-full items-center justify-center bg-bg px-7 py-6">
        <div className="w-full max-w-xl space-y-4 font-mono text-[13px] leading-relaxed text-fg-dim">
          <p>
            No labs yet. A lab is a{" "}
            <code className="text-fg-muted">.board/labs/&lt;name&gt;.json</code> file in a project:
            knobs, a job command and the shots it renders.
          </p>
          <pre className="overflow-x-auto border border-border bg-surface p-4 text-[12px] leading-relaxed text-fg-muted">
            {LAB_EXAMPLE_JSON}
          </pre>
        </div>
      </div>
    );
  }

  const activeLab = labs.find((l) => l.name === selectedName) ?? labs[0];

  return (
    <div className="grid h-full grid-cols-[220px_1fr] gap-7 overflow-y-auto bg-bg px-7 py-6">
      <div>
        <h2 className="mb-3 font-mono text-[12px] font-medium uppercase tracking-[0.08em] text-fg-muted">
          Labs
        </h2>
        <div className="grid gap-px border border-border bg-border">
          {labs.map((l) => {
            const sel = l.name === activeLab.name;
            return (
              <button
                key={l.name}
                type="button"
                onClick={() => setSelectedName(l.name)}
                aria-current={sel ? "true" : undefined}
                className={`block w-full border-0 px-3.5 py-3 text-left text-sm text-fg ${
                  sel
                    ? "bg-surface-2 shadow-[inset_0_0_0_1px_var(--color-fg-muted)]"
                    : "bg-bg hover:bg-[#111]"
                }`}
              >
                {l.title || l.name}
              </button>
            );
          })}
        </div>
      </div>

      <LabWorkspace
        key={`${boardId}:${activeLab.name}`}
        boardId={boardId}
        lab={activeLab}
        latestJob={latestJobByLab.get(activeLab.name)}
        progressStills={progressStills}
        sessionId={sessionId}
      />
    </div>
  );
}

function LabWorkspace({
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

  const active = Boolean(
    latestJob && (latestJob.state === "queued" || latestJob.state === "running"),
  );

  const firstOutput = useMemo(() => {
    if (!latestJob?.outputs) return null;
    for (let index = 0; index < latestJob.outputs.length; index++) {
      const path = latestJob.outputs[index];
      if (IMAGE_EXT_RE.test(path)) return { path, index };
    }
    return null;
  }, [latestJob]);

  const baseline = useMemo(
    () => findBaselineForLab(lab, firstOutput?.path, progressStills),
    [lab, firstOutput, progressStills],
  );

  const setVal = (name: string, next: ParamValue) => {
    setValues((prev) => ({ ...prev, [name]: next }));
  };

  const statusNote = active
    ? `Job #${latestJob!.id} · ${latestJob!.state}`
    : latestJob?.error
      ? latestJob.error
      : "about a minute, next to the baseline";

  return (
    <div className="grid grid-cols-2 content-start gap-4">
      <h1 className="col-span-full m-0 text-[20px] font-medium text-fg">{lab.title || lab.name}</h1>

      <div className="relative aspect-video w-full overflow-hidden border border-border bg-[#0a0a0a]">
        {baseline ? (
          <img
            src={attachmentUrl(boardId, baseline.slug, baseline.index)}
            alt={`Baseline: ${baseline.caption}`}
            className="h-full w-full object-cover"
          />
        ) : null}
        <div className="pointer-events-none absolute inset-x-0 bottom-0 bg-gradient-to-t from-black/75 via-black/30 to-transparent px-3 pb-2.5 pt-6 text-sm text-fg-soft">
          Baseline{baseline?.group ? ` · ${baseline.group}` : ""}
        </div>
      </div>

      <div className="relative aspect-video w-full overflow-hidden border border-border bg-[#0a0a0a]">
        {firstOutput && latestJob ? (
          <img
            src={jobOutputUrl(latestJob.id, firstOutput.index)}
            alt={`Your last try: ${firstOutput.path}`}
            className="h-full w-full object-cover"
          />
        ) : null}
        <div className="pointer-events-none absolute inset-x-0 bottom-0 bg-gradient-to-t from-black/75 via-black/30 to-transparent px-3 pb-2.5 pt-6 text-sm text-fg-soft">
          Your last try
        </div>
      </div>

      {params.length > 0 && (
        <div className="col-span-full mt-1.5 grid grid-cols-1 gap-6 sm:grid-cols-3">
          {params.map((p) => (
            <LabKnob
              key={p.name}
              param={p}
              value={values[p.name]}
              onChange={(v) => setVal(p.name, v)}
            />
          ))}
        </div>
      )}

      <div className="col-span-full flex items-center gap-3">
        <Button
          variant="primary"
          size="md"
          onClick={() => runMut.mutate()}
          disabled={runMut.isPending || active}
        >
          {runMut.isPending ? "Starting..." : active ? "Rendering..." : "Render"}
        </Button>
        <span
          className={`font-mono text-[12px] ${latestJob?.error ? "text-danger" : "text-fg-dim"}`}
        >
          {statusNote}
        </span>
      </div>

      {runMut.isError && (
        <p className="col-span-full text-xs text-danger">{formatApiError(runMut.error)}</p>
      )}
    </div>
  );
}

function LabKnob({
  param,
  value,
  onChange,
}: {
  param: LabParam;
  value: ParamValue;
  onChange: (next: ParamValue) => void;
}) {
  const label = labParamLabel(param);

  if (param.type === "bool") {
    return (
      <label className="flex cursor-pointer items-center gap-2 text-sm text-fg">
        <input
          type="checkbox"
          checked={Boolean(value)}
          onChange={(e) => onChange(e.target.checked)}
        />
        <span>{label}</span>
      </label>
    );
  }

  if (param.type === "enum") {
    return (
      <label className="grid gap-1.5 text-sm text-fg">
        <span>{label}</span>
        <select
          value={String(value ?? "")}
          onChange={(e) => onChange(e.target.value)}
          className="h-8 border border-border-strong bg-surface px-2 text-sm text-fg"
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
  return (
    <label className="grid gap-1.5 text-sm text-fg">
      <span className="flex items-baseline justify-between">
        <span>{label}</span>
        <span className="font-mono text-xs text-fg-dim">{numVal}</span>
      </span>
      <input
        type="range"
        min={param.min ?? 0}
        max={param.max ?? 100}
        step={param.step ?? 1}
        value={numVal}
        onChange={(e) => onChange(Number(e.target.value))}
        className="w-full"
      />
    </label>
  );
}
