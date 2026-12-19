import type { Distribution, ModelComparison, WorkerModels } from "@/api/modelInsights";

export function workerModelText(
  evidence?: WorkerModels,
  override?: string,
  pending = false,
): string {
  const observed = evidence?.observed_models ?? [];
  return [
    `Requested: ${evidence?.requested_model || override || (evidence ? "Harness default" : "Unavailable")}`,
    `Observed: ${observed.length ? observed.join(", ") : evidence ? "Not observed" : pending ? "Loading…" : "Unavailable"}${observed.length > 1 ? " (mixed)" : ""}`,
  ].join(" · ");
}

export function comparisonGroups(groups: ModelComparison[], category: string) {
  return category ? groups.filter((g) => g.task_category === category) : groups;
}

export function metric(value?: number) {
  return value == null ? "—" : value.toLocaleString(undefined, { maximumFractionDigits: 1 });
}

export function elapsed(seconds?: number) {
  if (seconds == null) return "—";
  if (seconds < 60) return `${metric(seconds)}s`;
  if (seconds < 3600) return `${metric(seconds / 60)}m`;
  if (seconds < 86400) return `${metric(seconds / 3600)}h`;
  return `${metric(seconds / 86400)}d`;
}

export function distributionText(d: Distribution, fmt = elapsed) {
  return `${fmt(d.median)} / ${fmt(d.p90)} (n=${d.n})`;
}
