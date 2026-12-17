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

export type BoardLab = {
  boardId: number;
  boardLabel?: string;
  lab: Lab;
  progressStills?: ProgressStill[];
};

type ParamValue = number | string | boolean;

export function defaultValues(params: LabParam[]): Record<string, ParamValue> {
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

export function formatParamNumber(val: number, step?: number): string {
  const s = step ?? 1;
  const decimals = s >= 1 || s <= 0 ? 0 : Math.min(String(s).split(".")[1]?.length ?? 2, 4);
  const factor = 10 ** decimals;
  const rounded = Math.round(val * factor) / factor;
  const clean = Math.abs(rounded) < 1e-12 ? 0 : rounded;
  if (decimals === 0) return clean.toFixed(0);
  return clean.toFixed(decimals).replace(/0+$/, "").replace(/\.$/, "");
}

function fileStem(path: string): string {
  const base = path.split(/[/\\]/).pop() ?? path;
  return base.replace(/\.[^.]+$/, "").toLowerCase();
}

export function findBaselineForLab(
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

function labKey(item: BoardLab): string {
  return `${item.boardId}:${item.lab.name}`;
}

export function LabsView({ labs, sessionId }: { labs: BoardLab[]; sessionId?: number }) {
  const [selectedKey, setSelectedKey] = useState<string>(labs[0] ? labKey(labs[0]) : "");

  const active = labs.find((l) => labKey(l) === selectedKey) ?? labs[0];

  if (labs.length === 0 || !active) {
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

  const multiBoard = labs.some((l) => l.boardId !== labs[0].boardId);

  return (
    <div className="grid h-full grid-cols-[220px_1fr] gap-7 overflow-y-auto bg-bg px-7 py-6">
      <div>
        <h2 className="mb-3 font-mono text-[11px] font-medium uppercase tracking-[0.08em] text-fg-muted">
          Labs
        </h2>
        <div className="grid gap-px border border-border bg-border">
          {labs.map((item) => {
            const key = labKey(item);
            const sel = key === labKey(active);
            return (
              <button
                key={key}
                type="button"
                onClick={() => setSelectedKey(key)}
                aria-current={sel ? "true" : undefined}
                className={`block w-full border-0 border-l-2 px-3.5 py-2.5 text-left text-[13px] text-fg ${
                  sel ? "border-l-fg bg-surface-3" : "border-l-transparent bg-bg hover:bg-surface-2"
                }`}
              >
                <span className="block truncate">{item.lab.title?.trim() || item.lab.name}</span>
                {multiBoard && item.boardLabel && (
                  <span className="mt-0.5 block truncate font-mono text-[11px] text-fg-muted">
                    {item.boardLabel}
                  </span>
                )}
              </button>
            );
          })}
        </div>
      </div>

      <LabWorkspace
        key={labKey(active)}
        boardId={active.boardId}
        lab={active.lab}
        progressStills={active.progressStills ?? []}
        sessionId={sessionId}
      />
    </div>
  );
}

function LabWorkspace({
  boardId,
  lab,
  progressStills,
  sessionId,
}: {
  boardId: number;
  lab: Lab;
  progressStills: ProgressStill[];
  sessionId?: number;
}) {
  const qc = useQueryClient();
  const params = lab.params ?? [];
  const [values, setValues] = useState<Record<string, ParamValue>>(() => defaultValues(params));

  const jobsQ = useQuery({
    queryKey: queryKeys.boardJobs(boardId),
    queryFn: () => api.listBoardJobs(boardId),
    retry: false,
    refetchInterval: (q) => {
      const list = q.state.data ?? [];
      return list.some((j) => j.state === "queued" || j.state === "running") ? 2000 : 10_000;
    },
  });

  const latestJob = useMemo(() => {
    const want = `lab:${lab.name}`;
    let latest: Job | undefined;
    for (const j of jobsQ.data ?? []) {
      if (j.name !== want) continue;
      if (!latest || j.id > latest.id) latest = j;
    }
    return latest;
  }, [jobsQ.data, lab.name]);

  const runMut = useMutation({
    mutationFn: () => api.runLab(boardId, lab.name, values, sessionId),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: queryKeys.boardJobs(boardId) });
    },
  });

  const active = Boolean(
    latestJob && (latestJob.state === "queued" || latestJob.state === "running"),
  );

  let firstOutput: { path: string; index: number } | null = null;
  for (let index = 0; index < (latestJob?.outputs?.length ?? 0); index++) {
    const path = latestJob!.outputs![index];
    if (IMAGE_EXT_RE.test(path)) {
      firstOutput = { path, index };
      break;
    }
  }

  const baseline = findBaselineForLab(lab, firstOutput?.path, progressStills);

  const setVal = (name: string, next: ParamValue) => {
    setValues((prev) => ({ ...prev, [name]: next }));
  };

  const statusNote = active
    ? `Job #${latestJob!.id} · ${latestJob!.state}`
    : latestJob?.error
      ? latestJob.error
      : "about a minute, next to the baseline";

  return (
    <div className="flex min-w-0 flex-col gap-4">
      <h1 className="m-0 text-[20px] font-medium text-fg">{lab.title?.trim() || lab.name}</h1>

      <div className="grid grid-cols-2 gap-4">
        <div className="relative aspect-video w-full overflow-hidden border border-border bg-[#0a0a0a]">
          {baseline ? (
            <img
              src={attachmentUrl(boardId, baseline.slug, baseline.index)}
              alt={`Baseline: ${baseline.caption}`}
              className="h-full w-full object-cover"
            />
          ) : (
            <div className="flex h-full w-full items-center justify-center px-3 text-center font-mono text-[12px] text-fg-dim">
              No baseline still yet
            </div>
          )}
          <div className="pointer-events-none absolute inset-x-0 bottom-0 bg-gradient-to-t from-black/75 via-black/30 to-transparent px-3 pb-2.5 pt-6 font-mono text-sm text-fg-soft">
            {baseline?.group?.trim() ? `Baseline · ${baseline.group.trim()}` : "Baseline"}
          </div>
        </div>

        <div className="relative aspect-video w-full overflow-hidden border border-border bg-[#0a0a0a]">
          {firstOutput && latestJob ? (
            <img
              src={jobOutputUrl(latestJob.id, firstOutput.index)}
              alt={`Your last try: ${firstOutput.path}`}
              className="h-full w-full object-cover"
            />
          ) : (
            <div className="flex h-full w-full items-center justify-center px-3 text-center font-mono text-[12px] text-fg-dim">
              {active ? "Rendering…" : "Click Render to try these parameters"}
            </div>
          )}
          <div className="pointer-events-none absolute inset-x-0 bottom-0 bg-gradient-to-t from-black/75 via-black/30 to-transparent px-3 pb-2.5 pt-6 font-mono text-sm text-fg-soft">
            Your last try
          </div>
        </div>
      </div>

      {params.length > 0 && (
        <div className="mt-1 grid grid-cols-1 gap-x-6 gap-y-4 sm:grid-cols-2 lg:grid-cols-3">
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

      <div className="mt-1 flex items-center gap-3">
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

      {runMut.isError && <p className="text-xs text-danger">{formatApiError(runMut.error)}</p>}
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
      <label className="flex cursor-pointer items-center gap-2 text-[13px] text-fg">
        <input
          type="checkbox"
          checked={Boolean(value)}
          onChange={(e) => onChange(e.target.checked)}
          className="[accent-color:var(--color-fg)]"
        />
        <span>{label}</span>
      </label>
    );
  }

  if (param.type === "enum") {
    return (
      <label className="grid gap-1.5 text-[13px] text-fg">
        <span>{label}</span>
        <select
          value={String(value ?? "")}
          onChange={(e) => onChange(e.target.value)}
          className="h-8 border border-border-strong bg-surface px-2 text-[13px] text-fg"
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
    <label className="grid gap-1.5 text-[13px] text-fg">
      <span className="flex items-baseline justify-between gap-2">
        <span>{label}</span>
        <span className="font-mono text-[12px] text-fg-dim">
          {formatParamNumber(numVal, param.step)}
        </span>
      </span>
      <input
        type="range"
        min={param.min ?? 0}
        max={param.max ?? 100}
        step={param.step ?? 1}
        value={numVal}
        onChange={(e) => onChange(Number(e.target.value))}
        className="mt-1 h-1 w-full cursor-pointer [accent-color:var(--color-fg)]"
      />
    </label>
  );
}
