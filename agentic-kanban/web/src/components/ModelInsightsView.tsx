import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { api } from "@/api/client";
import type { ModelComparison } from "@/api/modelInsights";
import { comparisonGroups, distributionText, elapsed, metric } from "./modelInsightsPresentation";
import type { ProjectOption } from "./studio/TopBar";

const fieldClass = "border border-border-strong bg-bg px-2 py-1.5 text-fg";
const cellClass = "px-2 py-2 align-top";
const windows = [
  [24, "Last 24 hours"],
  [168, "Last 7 days"],
  [720, "Last 30 days"],
  [2160, "Last 90 days"],
] as const;

export function ModelInsightsView({
  projects,
  selectedProject,
}: {
  projects: ProjectOption[];
  selectedProject: string;
}) {
  const [hours, setHours] = useState(168);
  const boardIds = projects
    .filter((b) => selectedProject === "all" || b.id === selectedProject)
    .map((b) => Number(b.id));
  const report = useQuery({
    queryKey: ["model-insights", hours, boardIds],
    queryFn: ({ signal }) => api.modelInsights(boardIds, hours, signal),
    enabled: boardIds.length > 0,
    refetchInterval: 30_000,
  });
  return (
    <div className="h-full overflow-auto">
      <div className="mx-auto max-w-6xl space-y-5 p-6">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div>
            <p className="font-mono text-xs uppercase tracking-widest text-accent-500">
              Insights / Worker evidence
            </p>
            <h1 className="text-2xl font-semibold">Model efficiency & turnaround</h1>
          </div>
          <label className="flex items-center gap-2 text-sm text-fg-muted">
            Window
            <select
              className={fieldClass}
              value={hours}
              onChange={(e) => setHours(+e.target.value)}
            >
              {windows.map(([value, label]) => (
                <option key={value} value={value}>
                  {label}
                </option>
              ))}
            </select>
          </label>
        </div>
        {boardIds.length === 0 ? (
          <p>No projects to report on.</p>
        ) : report.isError ? (
          <p role="alert">
            {report.data
              ? "Could not refresh; showing the last report."
              : "Could not load Insights."}{" "}
            <button type="button" className="underline" onClick={() => void report.refetch()}>
              Retry
            </button>
          </p>
        ) : report.isPending ? (
          <output>Loading report…</output>
        ) : null}
        {report.data && (
          <Results key={`${hours}:${boardIds.join(",")}`} data={report.data} projects={projects} />
        )}
      </div>
    </div>
  );
}

function Results({
  data,
  projects,
}: {
  data: Awaited<ReturnType<typeof api.modelInsights>>;
  projects: ProjectOption[];
}) {
  const [category, setCategory] = useState("");
  const evidence = data.model_efficiency;
  if (!evidence?.comparisons) return <p>Model comparisons are unavailable on this server.</p>;
  const categories = [...new Set(evidence.comparisons.map((g) => g.task_category))].sort();
  const selected = categories.includes(category) ? category : "";
  const date = (s: string) => new Date(s).toLocaleString();
  return (
    <>
      <div className="space-y-2 border border-border bg-surface-1 p-4 text-sm">
        <p className="text-fg-muted">
          {date(data.window.since)} → {date(data.window.until)}
        </p>
        <p>
          <strong>{evidence.landed_tickets} landed</strong> · {evidence.tickets_with_turn_evidence}{" "}
          with turn evidence · {evidence.mixed_model_tickets} mixed-model (landed or unfinished) ·{" "}
          {evidence.unfinished_tickets} unfinished
        </p>
        <p className="text-fg-muted">
          Compare only within a project, task category and window. No throughput ranking. Waiting is
          elapsed time not covered by observed activity. Token averages include known usage only.
        </p>
      </div>
      {evidence.comparisons.length === 0 ? (
        <p>No tickets landed in this window.</p>
      ) : (
        <>
          <label className="flex items-center gap-2 text-sm text-fg-muted">
            Task category
            <select
              className={fieldClass}
              value={selected}
              onChange={(e) => setCategory(e.target.value)}
            >
              <option value="">All categories (shown separately)</option>
              {categories.map((c) => (
                <option key={c}>{c}</option>
              ))}
            </select>
          </label>
          {comparisonGroups(evidence.comparisons, selected).map((g) => (
            <Group
              key={JSON.stringify([
                g.board_id,
                g.task_category,
                g.harness,
                g.observed_model,
                g.mixed_model,
                g.mixed_harness,
              ])}
              group={g}
              project={projects.find((b) => +b.id === g.board_id)?.label ?? `Board ${g.board_id}`}
            />
          ))}
        </>
      )}
    </>
  );
}

function Group({ group: g, project }: { group: ModelComparison; project: string }) {
  const small = g.small_sample ? " · Small sample" : "";
  return (
    <section className="space-y-3 border border-border bg-surface-1 p-4 text-sm">
      <p className="font-mono text-xs uppercase tracking-widest text-accent-500">
        {project} / {g.task_category}
      </p>
      <h2 className="text-base font-semibold">
        {g.mixed_harness ? "Mixed harnesses" : g.harness || "Unknown harness"} ·{" "}
        {g.mixed_model ? "Mixed models" : g.observed_model || "Unattributed model"}
      </h2>
      <p>
        {g.sample_size} landed{small} · {g.reviewed_tickets}/{g.sample_size} reviewed ·{" "}
        {g.reviewer_timeouts}/{g.reviewed_tickets} reviewer timeouts · {g.changes_requested}/
        {g.reviewed_tickets} needed rework
      </p>
      <p className="text-fg-muted">
        {g.missing_turn_evidence_tickets} without turns · {g.incomplete_model_tickets} missing
        some/all model evidence · {g.incomplete_token_tickets} missing some/all token evidence
      </p>
      <dl className="grid grid-cols-2 gap-3 border-y border-border py-3 sm:grid-cols-5">
        {[
          ["Dispatch → landed", distributionText(g.turnaround_seconds)],
          ["Active", distributionText(g.active_seconds)],
          ["Waiting", distributionText(g.waiting_seconds)],
          ["Review rounds", distributionText(g.review_rounds, metric)],
          [
            "Tokens per landed ticket",
            `${metric(g.tokens_per_landed_ticket)} (${g.token_tickets}/${g.sample_size} with usage)`,
          ],
        ].map(([name, value]) => (
          <div key={name}>
            <dt className="text-fg-muted">{name}</dt>
            <dd className="font-mono">{value}</dd>
          </div>
        ))}
      </dl>
      <p className="text-xs text-fg-muted">
        Distributions show median / p90 and measured ticket count.
      </p>
      <details>
        <summary className="cursor-pointer text-accent-500">
          Supporting tickets ({g.sample_size})
        </summary>
        <div className="overflow-x-auto">
          <table className="w-full text-left">
            <thead>
              <tr>
                {[
                  "Ticket",
                  "Requested / observed",
                  "Turnaround",
                  "Active",
                  "Waiting",
                  "Rounds",
                  "Known tokens",
                  "Review",
                ].map((name) => (
                  <th key={name} scope="col" className={cellClass}>
                    {name}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {g.tickets.map((t) => (
                <tr key={t.slug} className="border-t border-border">
                  <th scope="row" className={cellClass}>
                    {t.slug}
                    <div className="font-normal text-xs text-fg-muted">
                      {t.first_dispatch_at
                        ? new Date(t.first_dispatch_at).toLocaleString()
                        : "Dispatch unavailable"}
                      {" → "}
                      {new Date(t.landed_at).toLocaleString()}
                    </div>
                  </th>
                  <td className={cellClass}>
                    {t.requested_models?.join(", ") || "—"} / {t.observed_models?.join(", ") || "—"}
                    <br />
                    {t.turns_without_model}/{t.turns} turns lack model
                  </td>
                  <td className={cellClass}>{elapsed(t.turnaround_seconds)}</td>
                  <td className={cellClass}>{elapsed(t.active_seconds)}</td>
                  <td className={cellClass}>{elapsed(t.waiting_seconds)}</td>
                  <td className={cellClass}>{metric(t.review_rounds)}</td>
                  <td className={cellClass}>
                    {metric(t.total_tokens)} ({t.turns_with_tokens}/{t.turns} turns)
                  </td>
                  <td className={cellClass}>
                    {[t.changes_requested && "Rework", t.reviewer_timeout && "Timeout"]
                      .filter(Boolean)
                      .join(", ") || (t.review_rounds == null ? "Unreviewed" : "—")}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </details>
    </section>
  );
}
