import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { api, isPreparing } from "@/api/client";
import type { InsightsTargets } from "@/api/insights";
import { queryKeys } from "@/api/keys";
import { useToast } from "@/toast";
import {
  parseTarget,
  TARGET_FIELDS,
  type TargetField,
  targetsFrom,
  targetText,
} from "./insightsTargets";

// InsightsSettings is Settings → Insights: the targets of the five numbers.
// Each field saves on Enter or when it loses focus.
export function InsightsSettings() {
  const qc = useQueryClient();
  const { push } = useToast();
  const targetsQ = useQuery({ queryKey: queryKeys.insightsTargets, queryFn: api.insightsTargets });
  const saveMut = useMutation({
    mutationFn: (patch: Partial<InsightsTargets>) => api.setInsightsTargets(patch),
    onSuccess: (targets) => {
      qc.setQueryData(queryKeys.insightsTargets, targets);
      void qc.invalidateQueries({ queryKey: ["insights"] });
    },
    onError: (e) => push("error", String(e)),
  });
  const targets = targetsQ.data;
  const fillMut = useMutation({
    mutationFn: async (now: InsightsTargets) => {
      const report = await api.insights([], 168);
      const patch = targetsFrom(report.kpis?.cards ?? [], now);
      const n = Object.keys(patch).length;
      if (n > 0) await saveMut.mutateAsync(patch).catch(() => {});
      return n;
    },
    onSuccess: (n) => {
      if (n === 0) push("info", "The last 7 days have too little to fill in a target.");
    },
    onError: (e) =>
      push("error", isPreparing(e) ? "The report is being prepared. Try again soon." : String(e)),
  });
  const unset = targets ? TARGET_FIELDS.some((f) => targets[f.id] === null) : false;

  return (
    <div className="flex flex-col gap-5" data-settings-section="insights">
      <div>
        <div className="text-fg">Targets for the five numbers on Insights</div>
        <div className="mt-1.5 text-[13px] text-fg-muted">
          They count for all boards. Leave a field empty for no target. Only you can change them,
          not the workers or the director.
        </div>
      </div>
      {targetsQ.isError && <div className="text-danger">{String(targetsQ.error)}</div>}
      {targets && (
        <>
          <div className="flex flex-col gap-3">
            {TARGET_FIELDS.map((f) => (
              <TargetInput
                key={f.id}
                field={f}
                value={targets[f.id]}
                onSave={(v) => saveMut.mutateAsync({ [f.id]: v })}
              />
            ))}
          </div>
          {unset && (
            <div>
              <button
                type="button"
                disabled={fillMut.isPending}
                onClick={() => fillMut.mutate(targets)}
                className="border border-border-strong px-2.5 py-1.5 text-fg hover:border-accent-500 disabled:opacity-50"
              >
                {fillMut.isPending ? "Reading the last 7 days…" : "Fill in from the last 7 days"}
              </button>
              <div className="mt-1.5 text-[13px] text-fg-muted">
                Sets the empty ones to today's values, where there is enough to go on.
              </div>
            </div>
          )}
        </>
      )}
    </div>
  );
}

function TargetInput({
  field,
  value,
  onSave,
}: {
  field: TargetField;
  value: number | null;
  onSave: (value: number | null) => Promise<unknown>;
}) {
  // draft is what the user is typing; null shows the saved target.
  const [draft, setDraft] = useState<string | null>(null);
  const parsed = draft === null ? value : parseTarget(field, draft);
  const invalid = parsed === undefined;
  const id = `insights-target-${field.id}`;

  const commit = () => {
    if (draft === null || invalid) return;
    if (draft.trim() === targetText(field, value)) {
      setDraft(null);
      return;
    }
    // A refused change falls back to the saved target; the toast says why.
    void onSave(parsed)
      .catch(() => {})
      .finally(() => setDraft(null));
  };

  return (
    <div>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <label htmlFor={id} className="min-w-0 flex-1 basis-[180px] text-fg">
          {field.label}
        </label>
        <input
          id={id}
          type="text"
          inputMode="decimal"
          placeholder="none"
          aria-invalid={invalid}
          aria-describedby={`${id}-unit`}
          className="w-[6.5rem] border border-border-strong bg-bg px-2.5 py-1.5 font-mono text-fg outline-none focus:border-accent-500 aria-invalid:border-danger"
          value={draft ?? targetText(field, value)}
          onChange={(e) => setDraft(e.target.value)}
          onBlur={commit}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              e.preventDefault();
              commit();
            }
          }}
        />
        <span id={`${id}-unit`} className="w-[8.5rem] font-mono text-xs text-fg-dim">
          {field.unit}
        </span>
      </div>
      {invalid && (
        <div role="alert" className="mt-1 text-right text-[13px] text-danger">
          Enter a number {field.zero ? "from 0" : "above 0"} to {field.max}, or leave it empty.
        </div>
      )}
    </div>
  );
}
