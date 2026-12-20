import type { WorkerModels } from "@/api/modelInsights";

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
