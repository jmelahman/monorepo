import { useQuery } from "@tanstack/react-query";
import { type ReactNode, useEffect, useRef, useState } from "react";
import { api, ApiError, isPreparing } from "@/api/client";
import type { InsightsReport } from "@/api/insights";
import type { ProjectOption } from "../studio/TopBar";
import {
  type Donut,
  daily,
  harnessColors,
  harnessDonut,
  harnessQualityRows,
  type HarnessQualityRow,
  type HarnessQualitySortKey,
  type SortDir,
  harnessShortLabel,
  type Kpi,
  kpis,
  layoutColumns,
  modelDonut,
  modelSplitAvailable,
  noLandedText,
  PALETTE,
  qualityChurnText,
  quota,
  quotaNote,
  reportIsEmpty,
  review,
  sortHarnessQualityRows,
  stages,
  unattributedDone,
  toneStatus,
  versionControlRows,
  type VersionControlRow,
} from "./insightsModel";

const windows = [
  [24, "24h"],
  [168, "7d"],
  [720, "30d"],
  [2160, "90d"],
] as const;

const fieldClass = "border border-border-strong bg-bg px-2 py-1.5 text-fg";
const AHEAD = "#f87171";

export function InsightsView({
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
  const columns = layoutColumns(width);
  const filtered = selectedProject !== "all";
  return (
    <div ref={ref} className="h-full overflow-auto">
      <div className="mx-auto max-w-6xl space-y-5 p-6">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-baseline gap-3">
            <h1 className="text-2xl font-semibold">Insights</h1>
            <span className="font-mono text-xs text-fg-muted">
              {filtered ? "selected project" : "visible projects"}
            </span>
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
          <output>
            {isPreparing(report.failureReason)
              ? "Preparing this report for the first time. It appears here when it is ready…"
              : "Loading report…"}
          </output>
        ) : null}
        {report.data &&
          (reportIsEmpty(report.data) ? (
            <p className="font-mono text-sm text-fg-muted">
              Nothing was finished, reviewed or reported{" "}
              {filtered ? "in this project" : "in the visible projects"} in the last{" "}
              {windows.find(([h]) => h === hours)?.[1] ?? `${hours}h`}.
            </p>
          ) : (
            <Report data={report.data} kpiColumns={columns.kpi} chartColumns={columns.chart} />
          ))}
      </div>
    </div>
  );
}

function useWidth(ref: React.RefObject<HTMLElement | null>): number {
  const [width, setWidth] = useState(1200);
  useEffect(() => {
    const el = ref.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(([entry]) => {
      if (entry) setWidth(entry.contentRect.width);
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, [ref]);
  return width;
}

function Report({
  data,
  kpiColumns,
  chartColumns,
}: {
  data: InsightsReport;
  kpiColumns: number;
  chartColumns: number;
}) {
  const cards = [
    <HarnessCard key="harness" data={data} />,
    <DailyCard key="daily" data={data} />,
    <StagesCard key="stages" data={data} />,
    <ReviewCard key="review" data={data} />,
    <QuotaCard key="quota" data={data} />,
  ];
  const hasLanded = data.throughput.done_tickets > 0 || data.efficiency.landed_tickets > 0;
  return (
    <>
      {hasLanded ? (
        <div
          className="grid gap-2.5"
          style={{ gridTemplateColumns: `repeat(${kpiColumns}, minmax(0, 1fr))` }}
        >
          {kpis(data).map((k) => (
            <KpiCard key={k.label} kpi={k} />
          ))}
        </div>
      ) : (
        <p className="border border-border bg-surface-1 px-3 py-2 font-mono text-sm text-fg-muted">
          {noLandedText(data)}
        </p>
      )}
      <div
        className="grid items-start gap-x-7 gap-y-5"
        style={{ gridTemplateColumns: `repeat(${chartColumns}, minmax(0, 1fr))` }}
      >
        {cards}
      </div>
      <HarnessQualityTable data={data} />
      <VersionControlTable data={data} />
    </>
  );
}

const toneBorder = { good: "#4ade80", bad: "#f87171", neutral: "var(--color-border)" };

function KpiCard({ kpi }: { kpi: Kpi }) {
  const status = toneStatus(kpi.tone);
  return (
    <section
      title={`${kpi.label} ${kpi.value} (${kpi.caption}) ${status}`.trim()}
      className="border border-border bg-surface-1 px-3 py-2"
      style={{ borderTop: `2px solid ${toneBorder[kpi.tone]}` }}
    >
      <p className="font-mono text-[11px] uppercase tracking-widest text-fg-muted">{kpi.label}</p>
      <p className="text-2xl font-medium">{kpi.value}</p>
      <p className="truncate font-mono text-[11px] text-fg-muted">{kpi.caption}</p>
      <p className="font-mono text-[11px]" style={{ color: toneBorder[kpi.tone] }}>
        {status || " "}
      </p>
    </section>
  );
}

function Card({ title, note, children }: { title: string; note?: string; children: ReactNode }) {
  return (
    <section className="space-y-2 border-t border-border pt-2">
      <h2 className="flex flex-wrap items-baseline gap-2.5">
        <span className="text-xs font-semibold uppercase tracking-widest text-accent-500">
          {title}
        </span>
        {note && <span className="font-mono text-xs text-fg-muted">{note}</span>}
      </h2>
      {children}
    </section>
  );
}

function Legend({ entries }: { entries: { text: string; color: string }[] }) {
  return (
    <ul className="flex flex-wrap gap-x-3.5 gap-y-0.5 font-mono text-xs">
      {entries.map((e) => (
        <li key={e.text} className="flex items-center gap-1.5">
          <span aria-hidden className="inline-block size-2.5" style={{ background: e.color }} />
          <span className="whitespace-pre">{e.text}</span>
        </li>
      ))}
    </ul>
  );
}

/* oxlint-disable jsx-a11y/prefer-tag-over-role, jsx-a11y/no-noninteractive-tabindex */
/** Chart wrapper: focusable, labelled, with the breakdown as its tooltip. */
function Figure({
  label,
  height,
  children,
}: {
  label: string;
  height: number;
  children: ReactNode;
}) {
  // The spec asks keyboard focus to reveal the same breakdown as hover, so
  // each chart is one tab stop announced as an image with its full text.
  return (
    <svg
      role="img"
      aria-label={label}
      tabIndex={0}
      width="100%"
      height={height}
      className="block focus-visible:outline focus-visible:outline-accent-500"
    >
      <title>{label}</title>
      {children}
    </svg>
  );
}

/* oxlint-enable jsx-a11y/prefer-tag-over-role, jsx-a11y/no-noninteractive-tabindex */

/** Running starts of each value, for laying segments end to end. */
function starts(values: number[]): number[] {
  return values.map((_, i) => values.slice(0, i).reduce((a, b) => a + b, 0));
}

/** SVG path for a ring segment between two angles measured clockwise from noon. */
function arcPath(cx: number, cy: number, r: number, start: number, end: number): string {
  const point = (a: number) => [cx + r * Math.sin(a), cy - r * Math.cos(a)];
  const [x0, y0] = point(start);
  const [x1, y1] = point(end);
  const large = end - start > Math.PI ? 1 : 0;
  return `M ${x0} ${y0} A ${r} ${r} 0 ${large} 1 ${x1} ${y1}`;
}

function DonutFigure({ donut }: { donut: Donut }) {
  const size = 188;
  const c = size / 2;
  const radius = c - 6;
  const ring = radius * 0.32;
  const mid = radius - ring / 2;
  const positive = donut.slices.filter((s) => s.count > 0);
  const gap = positive.length > 1 ? 0.012 : 0;
  const sweeps = positive.map((s) => (2 * Math.PI * s.count) / donut.total);
  const angles = starts(sweeps);
  const label = [`${donut.total} Done`, ...donut.slices.map((s) => s.legend)].join("\n");
  return (
    <>
      <Figure label={label} height={size}>
        <svg x="50%" overflow="visible">
          <g transform={`translate(${-c} 0)`}>
            <circle
              cx={c}
              cy={c}
              r={mid}
              fill="none"
              className="stroke-surface-2"
              strokeWidth={ring}
            />
            {positive.map((s, i) => {
              const sweep = sweeps[i] ?? 0;
              const start = angles[i] ?? 0;
              return positive.length === 1 ? (
                <circle
                  key={s.id}
                  cx={c}
                  cy={c}
                  r={mid}
                  fill="none"
                  stroke={s.color}
                  strokeWidth={ring}
                />
              ) : (
                <path
                  key={s.id}
                  d={arcPath(c, c, mid, start + gap, Math.max(start + gap, start + sweep - gap))}
                  fill="none"
                  stroke={s.color}
                  strokeWidth={ring}
                >
                  <title>{s.legend}</title>
                </path>
              );
            })}
            <text x={c} y={c + 6} textAnchor="middle" className="fill-fg" fontSize={22}>
              {donut.total}
            </text>
            <text x={c} y={c + 22} textAnchor="middle" className="fill-fg-dim" fontSize={10}>
              Done
            </text>
          </g>
        </svg>
      </Figure>
      <Legend entries={donut.slices.map((s) => ({ text: s.legend, color: s.color }))} />
    </>
  );
}

function HarnessCard({ data }: { data: InsightsReport }) {
  const [split, setSplit] = useState<"harness" | "model">("harness");
  const byHarness = harnessDonut(data);
  if (byHarness.total === 0) return null;
  const canSplit = modelSplitAvailable(data);
  const shown = canSplit && split === "model" ? modelDonut(data) : byHarness;
  const unattributed = unattributedDone(data);
  return (
    <Card
      title={canSplit && split === "model" ? "Done by model" : "Done by harness"}
      note={
        unattributed > 0
          ? `workload share · ${unattributed} without a harness left out`
          : "workload share"
      }
    >
      {canSplit && (
        <fieldset className="flex justify-end gap-0 text-xs">
          <legend className="sr-only">Split by</legend>
          {(["harness", "model"] as const).map((s) => (
            <button
              key={s}
              type="button"
              aria-pressed={split === s}
              onClick={() => setSplit(s)}
              className={`border border-border-strong px-2 py-0.5 ${split === s ? "bg-surface-2 text-fg" : "text-fg-muted"}`}
            >
              {s === "harness" ? "Harness" : "Model"}
            </button>
          ))}
        </fieldset>
      )}
      <DonutFigure donut={shown} />
    </Card>
  );
}

function shortDay(day: string): string {
  const d = new Date(`${day}T00:00:00Z`);
  if (Number.isNaN(d.getTime())) return day;
  return d.toLocaleDateString("en-US", { month: "short", day: "numeric", timeZone: "UTC" });
}

function DailyCard({ data }: { data: InsightsReport }) {
  const ref = useRef<HTMLDivElement>(null);
  const w = useWidth(ref);
  const d = daily(data);
  if (d.columns.every((c) => c.total === 0)) return null;
  const colors = harnessColors(data);
  const height = 190;
  const [left, right, top, bottom] = [28, 6, 16, 20];
  const plotW = Math.max(1, w - left - right);
  const plotH = height - top - bottom;
  const max = Math.max(1, ...d.columns.map((c) => c.total));
  const base = top + plotH;
  const n = d.columns.length;
  const slot = plotW / n;
  const barW = Math.min(40, Math.max(2, slot * 0.68));
  const labelEvery = Math.max(1, Math.ceil(44 / slot));
  const label = d.columns
    .map(
      (c) =>
        `${c.start}${c.partial ? " (partial)" : ""}: ${c.total}  ${c.segments
          .map(([h, count]) => `${harnessShortLabel(h, h)} ${count}`)
          .join(", ")}`,
    )
    .join("\n");
  return (
    <Card
      title={d.bucket === "week" ? "Done per week by harness" : "Done per day by harness"}
      note="UTC · faded = partial"
    >
      <div ref={ref}>
        <Figure label={label} height={height}>
          <line
            x1={left}
            x2={left + plotW}
            y1={base + 0.5}
            y2={base + 0.5}
            className="stroke-border"
          />
          <text x={left - 6} y={top + 4} textAnchor="end" className="fill-fg-dim" fontSize={10}>
            {max}
          </text>
          <text x={left - 6} y={base} textAnchor="end" className="fill-fg-dim" fontSize={10}>
            0
          </text>
          {d.columns.map((c, i) => {
            const x = left + slot * i + (slot - barW) / 2;
            let y = base;
            return (
              <g key={c.start} opacity={c.partial ? 0.45 : 1}>
                <title>{`${c.start}${c.partial ? " (partial)" : ""}: ${c.total}`}</title>
                {c.segments.map(([h, count]) => {
                  const segH = (plotH * count) / max;
                  y -= segH;
                  return (
                    <rect
                      key={h}
                      x={x}
                      y={y}
                      width={barW}
                      height={segH}
                      fill={colors.get(h) ?? PALETTE[0]}
                    />
                  );
                })}
                {c.total > 0 && (
                  <text
                    x={x + barW / 2}
                    y={y - 4}
                    textAnchor="middle"
                    className="fill-fg"
                    fontSize={10}
                  >
                    {c.total}
                  </text>
                )}
                {(i % labelEvery === 0 || i === n - 1) && (
                  <text
                    x={x + barW / 2}
                    y={height - 4}
                    textAnchor="middle"
                    className="fill-fg-dim"
                    fontSize={10}
                  >
                    {shortDay(c.start)}
                  </text>
                )}
              </g>
            );
          })}
        </Figure>
      </div>
      <Legend entries={harnessDonut(data).slices.map((s) => ({ text: s.label, color: s.color }))} />
    </Card>
  );
}

function StagesCard({ data }: { data: InsightsReport }) {
  const rows = stages(data);
  if (rows.every((s) => s.seconds === null)) return null;
  const max = Math.max(0, ...rows.map((s) => s.seconds ?? 0));
  const rowH = 26;
  // Label column, then a bar track of 44% of the width with its value after it.
  const [labelW, trackW] = [26, 44];
  return (
    <Card title="Stage medians" note="landed tickets">
      <Figure
        label={rows.map((s) => `${s.label}: ${s.text}`).join("\n")}
        height={rows.length * rowH}
      >
        {rows.map((s, i) => {
          const pct = max > 0 && s.seconds ? (trackW * s.seconds) / max : 0;
          const y = i * rowH;
          return (
            <g key={s.label} fontSize={12} fontFamily="var(--font-mono, monospace)">
              <text x={0} y={y + 16} className="fill-fg-muted">
                {s.label}
              </text>
              <rect
                x={`${labelW}%`}
                y={y + 4}
                width={`${trackW}%`}
                height={16}
                className="fill-surface-2"
              />
              <rect
                x={`${labelW}%`}
                y={y + 4}
                width={`${pct}%`}
                height={16}
                className="fill-accent-500"
              />
              <text x={`${labelW + trackW + 2}%`} y={y + 16} className="fill-fg">
                {s.text}
              </text>
            </g>
          );
        })}
      </Figure>
    </Card>
  );
}

function ReviewCard({ data }: { data: InsightsReport }) {
  const r = review(data);
  if (!r) return null;
  const total = r.segments.reduce((a, s) => a + s.count, 0);
  const widths = r.segments.map((s) => (total > 0 ? (100 * s.count) / total : 0));
  const lefts = starts(widths);
  const entries = r.segments.map((s) => ({ text: s.text, color: s.color }));
  return (
    <Card title="Auto-review outcomes" note={r.caption}>
      <Figure label={[r.caption, ...entries.map((e) => e.text)].join("\n")} height={34}>
        <rect y={5} width="100%" height={24} className="fill-surface-2" />
        {r.segments.map((s, i) => {
          const w = widths[i] ?? 0;
          const start = lefts[i] ?? 0;
          return (
            <rect
              key={s.label}
              x={`${start}%`}
              y={5}
              width={`${Math.max(0, w - 0.2)}%`}
              height={24}
              fill={s.color}
            >
              <title>{s.text}</title>
            </rect>
          );
        })}
      </Figure>
      <Legend entries={entries} />
    </Card>
  );
}

function QuotaCard({ data }: { data: InsightsReport }) {
  const rows = quota(data);
  if (rows.length === 0) return null;
  const rowH = 44;
  return (
    <Card title="Weekly quota" note={quotaNote(rows)}>
      <Figure
        label={rows.map((q) => `${q.label}: ${q.text}`).join("\n")}
        height={rows.length * rowH}
      >
        {rows.map((q, i) => {
          const y = i * rowH;
          const color = q.ahead ? { fill: AHEAD } : {};
          return (
            <g key={q.label} fontSize={11} fontFamily="var(--font-mono, monospace)">
              <text x={0} y={y + 13} className="fill-fg">
                {q.label}
              </text>
              <text
                x="100%"
                y={y + 13}
                textAnchor="end"
                className={q.ahead ? "" : "fill-fg-muted"}
                {...color}
              >
                {q.text}
              </text>
              <rect y={y + 22} width="100%" height={12} className="fill-surface-2" />
              <rect
                y={y + 22}
                width={`${Math.min(100, Math.max(0, q.used))}%`}
                height={12}
                className={q.ahead ? "" : "fill-accent-500"}
                {...color}
              />
              {q.elapsed !== null && (
                <rect
                  x={`${Math.min(100, Math.max(0, q.elapsed))}%`}
                  y={y + 18}
                  transform="translate(-1 0)"
                  width={2}
                  height={20}
                  className="fill-fg"
                />
              )}
            </g>
          );
        })}
      </Figure>
    </Card>
  );
}

type QualityColumn = {
  key: HarnessQualitySortKey;
  label: string;
  title?: string;
  defaultDir: SortDir;
};

const qualityColumns: QualityColumn[] = [
  { key: "label", label: "Harness / model", defaultDir: "asc" },
  {
    key: "landed",
    label: "Landed",
    defaultDir: "desc",
  },
  {
    key: "abandoned",
    label: "Abandoned / Reopened",
    title: "Archived after work started without landing / landed then moved out of Done",
    defaultDir: "desc",
  },
  {
    key: "churn",
    label: "Churn",
    title:
      "Send-backs (auto-review CHANGES NEEDED + director send-backs) · tickets with at least one",
    defaultDir: "desc",
  },
  {
    key: "first_pass",
    label: "First-pass",
    title: "Landed with zero send-backs",
    defaultDir: "desc",
  },
  {
    key: "time",
    label: "Time to land",
    title: "First dispatch or Doing start to landing, median",
    defaultDir: "asc",
  },
  {
    key: "active",
    label: "Active",
    title: "Median observed worker turn time; unavailable without turn evidence",
    defaultDir: "asc",
  },
  {
    key: "size",
    label: "Size/ticket",
    title: "Median landed diff lines / files",
    defaultDir: "asc",
  },
  {
    key: "size_churn",
    label: "Churn by size",
    title: "S ≤100 lines · M ≤500 · L >500: tickets and send-backs",
    defaultDir: "desc",
  },
  {
    key: "tokens",
    label: "Tokens/landed",
    title: "Known turn tokens per landed ticket · covered tickets",
    defaultDir: "desc",
  },
  {
    key: "defects",
    label: "Post-land defects",
    title: "Not tracked yet; shown as — rather than guessed",
    defaultDir: "desc",
  },
];

function qualityCellTitle(row: HarnessQualityRow, key: HarnessQualitySortKey): string | undefined {
  const sample = (n: number, hasValue: boolean) =>
    hasValue && n < row.landed ? `${n}/${row.landed} landed tickets` : undefined;
  switch (key) {
    case "time":
      return sample(row.time_to_land_n, row.time_to_land_seconds != null);
    case "active":
      return sample(row.active_n, row.active_seconds != null);
    case "size":
      return sample(row.diff_size_tickets, row.median_diff_lines != null);
    case "tokens":
      return sample(row.token_tickets, row.tokens_per_landed_ticket != null);
    default:
      return undefined;
  }
}

function qualityCell(row: HarnessQualityRow, key: HarnessQualitySortKey): string {
  switch (key) {
    case "label":
      return row.label;
    case "landed":
      return String(row.landed);
    case "abandoned":
      return `${row.abandoned}/${row.reopened}`;
    case "churn":
      return qualityChurnText(row);
    case "first_pass":
      return row.first_pass_text;
    case "time":
      return row.time_to_land_text;
    case "active":
      return row.active_text;
    case "size":
      return row.size_text;
    case "size_churn":
      return row.churn_by_size_text;
    case "tokens":
      return row.tokens_text;
    case "defects":
      return row.post_land_defects == null ? "—" : String(row.post_land_defects);
  }
}

function HarnessQualityTable({ data }: { data: InsightsReport }) {
  const rows = harnessQualityRows(data);
  const [sort, setSort] = useState<{ key: HarnessQualitySortKey; dir: SortDir }>({
    key: "landed",
    dir: "desc",
  });
  if (rows.length === 0) return null;
  const sorted = sortHarnessQualityRows(rows, sort.key, sort.dir);
  const toggle = (c: QualityColumn) =>
    setSort((cur) =>
      cur.key === c.key
        ? { key: c.key, dir: cur.dir === "asc" ? "desc" : "asc" }
        : { key: c.key, dir: c.defaultDir },
    );
  return (
    <Card
      title="Harness quality"
      note="landed tickets · click a header to sort · counts show sample size · size = changed lines"
    >
      <div className="overflow-x-auto">
        <table className="w-full border-collapse text-left font-mono text-[11px]">
          <thead>
            <tr className="border-b border-border text-fg-muted">
              {qualityColumns.map((c) => (
                <th key={c.key} scope="col" className="whitespace-nowrap px-1 py-1 font-normal">
                  <button
                    type="button"
                    title={c.title}
                    className="inline-flex items-center gap-1 hover:text-fg"
                    onClick={() => toggle(c)}
                  >
                    {c.key === "defects" ? (
                      <span className="leading-tight">
                        Post-land
                        <br />
                        defects
                      </span>
                    ) : c.key === "abandoned" ? (
                      <span className="leading-tight text-left">
                        Abandoned /
                        <br />
                        Reopened
                      </span>
                    ) : c.key === "time" ? (
                      <span className="leading-tight text-left">
                        Time to
                        <br />
                        land
                      </span>
                    ) : c.key === "tokens" ? (
                      <span className="leading-tight text-left">
                        Tokens /
                        <br />
                        landed
                      </span>
                    ) : (
                      c.label
                    )}
                    {sort.key === c.key && (
                      <span aria-hidden>{sort.dir === "asc" ? "▲" : "▼"}</span>
                    )}
                  </button>
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {sorted.map((row) => (
              <tr
                key={row.id}
                title={
                  row.small_sample
                    ? `${row.landed} landed tickets — small sample (under 5)`
                    : `${row.landed} landed tickets`
                }
                className={`border-b border-border/60 ${
                  row.depth === 0 ? "align-top" : "align-top text-fg-muted"
                }`}
              >
                {qualityColumns.map((c) => (
                  <td
                    key={c.key}
                    title={qualityCellTitle(row, c.key)}
                    className={
                      c.key === "size_churn"
                        ? "whitespace-pre px-1 py-1"
                        : "whitespace-nowrap px-1 py-1"
                    }
                    style={c.key === "label" ? { paddingLeft: row.depth ? 18 : 6 } : undefined}
                  >
                    {c.key === "label" ? (
                      <>
                        {row.depth > 0 && (
                          <span aria-hidden className="mr-1">
                            └
                          </span>
                        )}
                        {row.label}
                        {row.small_sample && (
                          <span
                            className="ml-1.5 text-fg-muted"
                            title="fewer than 5 landed tickets"
                          >
                            &lt;5 tickets
                          </span>
                        )}
                      </>
                    ) : c.key === "size_churn" ? (
                      row.churn_by_size_text.replaceAll(" · ", "\n")
                    ) : (
                      qualityCell(row, c.key)
                    )}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Card>
  );
}

function VersionControlTable({ data }: { data: InsightsReport }) {
  const rows = versionControlRows(data);
  if (rows.length === 0) return null;
  const columns: { key: string; label: string; title: string }[] = [
    { key: "label", label: "Harness / model", title: "Harness, with known observed models nested" },
    {
      key: "commits",
      label: "Commits",
      title: "Landed commits in the window; unclaimed commits are Manual",
    },
    { key: "files", label: "Files", title: "Distinct files touched by those commits" },
    { key: "lines", label: "Lines", title: "Added/removed, non-test and test lines separately" },
    {
      key: "rework",
      label: "Rework 14d",
      title: "Added lines rewritten or deleted within 14 days (git blame survival)",
    },
    {
      key: "follow_up",
      label: "Follow-up 7d",
      title: "Landed tickets whose files got a fix(...) commit or reopened within 7 days",
    },
    { key: "size", label: "Size / ticket", title: "Median landed-ticket diff lines / files" },
  ];
  const cell = (row: VersionControlRow, key: string): string => {
    switch (key) {
      case "label":
        return row.label;
      case "commits":
        return String(row.commits);
      case "files":
        return String(row.files);
      case "lines":
        return row.lines_text;
      case "rework":
        return row.rework_text;
      case "follow_up":
        return row.follow_up_text;
      case "size":
        return row.size_text;
      default:
        return "";
    }
  };
  return (
    <Card
      title="Version control"
      note="landed commits · test lines split out · unclaimed commits are Manual"
    >
      <div className="overflow-x-auto">
        <table className="w-full border-collapse text-left font-mono text-[11px]">
          <thead>
            <tr className="border-b border-border text-fg-muted">
              {columns.map((c) => (
                <th
                  key={c.key}
                  scope="col"
                  title={c.title}
                  className="whitespace-nowrap px-1.5 py-1 font-normal"
                >
                  {c.label}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {rows.map((row) => (
              <tr
                key={row.id}
                title={
                  row.small_sample
                    ? `${row.commits} landed commits — small sample (under 5)`
                    : `${row.commits} landed commits`
                }
                className={`border-b border-border/60 ${
                  row.depth === 0 ? "align-top" : "align-top text-fg-muted"
                }`}
              >
                {columns.map((c) => (
                  <td
                    key={c.key}
                    className="whitespace-nowrap px-1.5 py-1"
                    style={c.key === "label" ? { paddingLeft: row.depth ? 18 : 6 } : undefined}
                  >
                    {c.key === "label" ? (
                      <>
                        {row.depth > 0 && (
                          <span aria-hidden className="mr-1">
                            └
                          </span>
                        )}
                        {row.label}
                        {row.small_sample && (
                          <span
                            className="ml-1.5 text-fg-muted"
                            title="fewer than 5 landed commits"
                          >
                            &lt;5 commits
                          </span>
                        )}
                      </>
                    ) : (
                      cell(row, c.key)
                    )}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Card>
  );
}
