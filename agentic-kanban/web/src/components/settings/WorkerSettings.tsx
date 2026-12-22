import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { api, type WorkerLimit, type WorkerLimitsPatch } from "@/api/client";
import { queryKeys } from "@/api/keys";
import { useToast } from "@/toast";
import { limitText, parseLimit } from "./workerLimits";

// WorkerSettings is Settings → Workers: the limits counted across all boards.
// Each field saves on Enter or when it loses focus.
export function WorkerSettings() {
  const qc = useQueryClient();
  const { push } = useToast();
  const limitsQ = useQuery({ queryKey: queryKeys.workerLimits, queryFn: api.workerLimits });
  const harnessesQ = useQuery({ queryKey: queryKeys.harnesses, queryFn: api.listHarnesses });
  const saveMut = useMutation({
    mutationFn: (patch: WorkerLimitsPatch) => api.setWorkerLimits(patch),
    onSuccess: (limits) => {
      qc.setQueryData(queryKeys.workerLimits, limits);
      // Every board's free slots may have changed.
      void qc.invalidateQueries({ queryKey: ["queue"] });
      void qc.invalidateQueries({ queryKey: queryKeys.usage });
    },
    onError: (e) => push("error", String(e)),
  });
  const limits = limitsQ.data;
  const labels = new Map((harnessesQ.data ?? []).map((h) => [h.id, h.label]));

  return (
    <div className="flex flex-col gap-5" data-settings-section="workers">
      <div>
        <div className="text-fg">Workers at once, across all boards</div>
        <div className="mt-1.5 text-[13px] text-fg-muted">
          A worker starts only when its own board and these limits all have room. Leave a field
          empty for no limit; 0 allows none. Lowering a limit doesn't stop workers that are running.
        </div>
      </div>
      {limitsQ.isError && <div className="text-danger">{String(limitsQ.error)}</div>}
      {limits && (
        <div className="flex flex-col gap-3">
          <LimitField
            id="worker-limit-total"
            label="All workers"
            limit={limits.total}
            onSave={(total) => saveMut.mutateAsync({ total })}
          />
          {Object.entries(limits.harnesses).map(([id, limit]) => (
            <LimitField
              key={id}
              id={`worker-limit-${id}`}
              label={labels.get(id) ?? id}
              limit={limit}
              onSave={(n) => saveMut.mutateAsync({ harnesses: { [id]: n } })}
            />
          ))}
        </div>
      )}
    </div>
  );
}

function LimitField({
  id,
  label,
  limit,
  onSave,
}: {
  id: string;
  label: string;
  limit: WorkerLimit;
  onSave: (limit: number | null) => Promise<unknown>;
}) {
  // draft is what the user is typing; null shows the saved limit.
  const [draft, setDraft] = useState<string | null>(null);
  const parsed = draft == null ? limit.limit : parseLimit(draft);
  const invalid = parsed === undefined;

  const commit = () => {
    if (draft == null || invalid) return;
    if (parsed === limit.limit) {
      setDraft(null);
      return;
    }
    // A refused change falls back to the saved limit; the toast says why.
    void onSave(parsed)
      .catch(() => {})
      .finally(() => setDraft(null));
  };

  return (
    <div>
      <div className="flex items-center gap-3">
        <label htmlFor={id} className="min-w-0 flex-1 text-fg">
          {label}
        </label>
        <span className="font-mono text-xs text-fg-dim">{limitText(limit)}</span>
        <input
          id={id}
          type="text"
          inputMode="numeric"
          placeholder="no limit"
          aria-invalid={invalid}
          className="w-[6.5rem] border border-border-strong bg-bg px-2.5 py-1.5 font-mono text-fg outline-none focus:border-accent-500 aria-invalid:border-danger"
          value={draft ?? (limit.limit == null ? "" : String(limit.limit))}
          onChange={(e) => setDraft(e.target.value)}
          onBlur={commit}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              e.preventDefault();
              commit();
            }
          }}
        />
      </div>
      {invalid && (
        <div className="mt-1 text-right text-[13px] text-danger">
          Enter a whole number, or leave it empty for no limit.
        </div>
      )}
    </div>
  );
}
