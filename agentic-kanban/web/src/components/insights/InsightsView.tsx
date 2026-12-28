import { useQuery } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { api, ApiError, isPreparing } from "@/api/client";
import type { InsightsKpis, InsightsReport } from "@/api/insights";
import type { ProjectOption } from "../studio/TopBar";
import { InsightsDetails } from "./InsightsDetails";
import {
  DecisionSection,
  InTheWaySection,
  ModelsSection,
  QuotaSection,
  TimeSection,
} from "./InsightsSections";
import { reportIsEmpty } from "./insightsModel";
import { KpiCards } from "./KpiCards";
import { boldParts, comparedText, periodText } from "./kpiModel";
import { useWidth } from "./useWidth";

const windows = [24, 48, 168, 720, 2160];

const KPI_DOCS = "https://jmelahman.github.io/agentic-kanban/guide/insights-kpis";
const linkClass = "text-accent-500 underline underline-offset-[3px] hover:text-fg";

export function InsightsView({
  projects,
  selectedProject,
  onOpenTargets,
}: {
  projects: ProjectOption[];
  selectedProject: string;
  onOpenTargets: () => void;
}) {
  const [hours, setHours] = useState(168);
  const boardIds = projects
    .filter((b) => selectedProject === "all" || b.id === selectedProject)
    .map((b) => Number(b.id));
  const report = useQuery({
    queryKey: ["insights", hours, boardIds],
    queryFn: ({ signal }) => api.insights(boardIds, hours, signal),
    enabled: boardIds.length > 0,
    refetchInterval: 30_000,
    // A report being prepared is retried until it is there. Anything else
    // keeps the app-wide rule from main.tsx.
    retry: (count, err) =>
      isPreparing(err) || (!(err instanceof ApiError && err.status < 500) && count < 3),
    retryDelay: (count, err) => (isPreparing(err) ? 2_000 : Math.min(1_000 * 2 ** count, 30_000)),
  });
  const ref = useRef<HTMLDivElement>(null);
  const width = useWidth(ref);
  const filtered = selectedProject !== "all";
  return (
    <div ref={ref} className="@container h-full overflow-auto text-sm">
      <div className="mx-auto flex max-w-[1280px] flex-col gap-[26px] p-4 @min-[900px]:gap-8 @min-[900px]:p-6">
        <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
          <div className="flex items-baseline gap-3">
            <h1 className="text-xl font-semibold @min-[900px]:text-2xl">Insights</h1>
            {filtered && <span className="text-xs text-fg-muted">selected project</span>}
          </div>
          <div className="flex flex-wrap items-center gap-2 text-[13px] text-fg-muted">
            <select
              aria-label="Period"
              className="border border-border-strong bg-bg px-2.5 py-[5px] text-fg"
              value={hours}
              onChange={(e) => setHours(+e.target.value)}
            >
              {windows.map((h) => (
                <option key={h} value={h}>
                  Last {periodText(h)}
                </option>
              ))}
            </select>
            {report.data && comparedText(report.data)}
          </div>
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
          <output>
            {isPreparing(report.failureReason)
              ? "Preparing this report for the first time. It appears here when it is ready…"
              : "Loading report…"}
          </output>
        ) : null}
        {report.data && <Report data={report.data} width={width} filtered={filtered} />}
        <div className="flex flex-wrap gap-x-6 gap-y-2 text-[13px]">
          <a href={KPI_DOCS} target="_blank" rel="noreferrer" className={linkClass}>
            What these numbers mean
          </a>
          <button type="button" onClick={onOpenTargets} className={linkClass}>
            Change the targets
          </button>
        </div>
      </div>
    </div>
  );
}

function Report({
  data,
  width,
  filtered,
}: {
  data: InsightsReport;
  width: number;
  filtered: boolean;
}) {
  return (
    <>
      {data.kpis && (
        <>
          <Summary kpis={data.kpis} />
          <KpiCards kpis={data.kpis} />
        </>
      )}
      <TimeSection data={data} />
      <ModelsSection data={data} wide={width >= 900} />
      <InTheWaySection data={data} />
      <QuotaSection data={data} />
      <DecisionSection data={data} />
      <details className="border border-border px-3.5 py-3">
        <summary className="cursor-pointer">
          Details
          <span className="ml-2 text-xs text-fg-muted">
            done per day, by harness, timeouts, full tables
          </span>
        </summary>
        <div className="mt-5 space-y-5">
          {reportIsEmpty(data) ? (
            <p className="text-fg-muted">
              Nothing was finished or reported{" "}
              {filtered ? "in this project" : "in the visible projects"} in the last{" "}
              {periodText(data.window.hours)}.
            </p>
          ) : (
            <InsightsDetails data={data} width={width} />
          )}
        </div>
      </details>
    </>
  );
}

function Summary({ kpis }: { kpis: InsightsKpis }) {
  return (
    <section aria-label="Summary">
      <h2 className="text-xl font-semibold leading-[1.35] text-balance @min-[900px]:text-2xl">
        {kpis.headline}
      </h2>
      {kpis.lines.map((line) => (
        <p key={line} className="mt-2 max-w-[100ch] text-fg-soft @min-[900px]:text-[15px]">
          {boldParts(line).map((p) =>
            p.bold ? (
              <b key={p.text} className="font-semibold text-fg">
                {p.text}
              </b>
            ) : (
              p.text
            ),
          )}
        </p>
      ))}
      {kpis.note && <p className="mt-2 max-w-[100ch] text-xs text-fg-dim">{kpis.note}</p>}
    </section>
  );
}
