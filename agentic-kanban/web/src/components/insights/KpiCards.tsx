import { useRef, useState } from "react";
import type { InsightsKpi, InsightsKpis } from "@/api/insights";
import {
  ARROWS,
  kpiNumber,
  kpiSpark,
  kpiTarget,
  kpiValue,
  kpiWas,
  kpiWhy,
  type Spark,
  VERDICTS,
} from "./kpiModel";
import { useWidth } from "./useWidth";

const GOOD = "#4ade80";
const BAD = "#f87171";

const TONES = {
  better: { border: GOOD, text: GOOD, line: GOOD },
  worse: { border: BAD, text: BAD, line: BAD },
  steady: { border: "var(--color-border-strong)", text: undefined, line: "#a1a1aa" },
  too_early: { border: "var(--color-border-strong)", text: undefined, line: "#a1a1aa" },
} as const;

export function KpiCards({ kpis }: { kpis: InsightsKpis }) {
  return (
    <ul
      aria-label="The five numbers"
      className="grid gap-3 @min-[900px]:grid-cols-3 @min-[1200px]:grid-cols-5"
    >
      {kpis.cards.map((k) => (
        <KpiCard key={k.id} kpi={k} compared={kpis.period.compared} />
      ))}
    </ul>
  );
}

function KpiCard({ kpi, compared }: { kpi: InsightsKpi; compared: boolean }) {
  const tone = TONES[kpi.verdict];
  const spark = kpiSpark(kpi);
  const target = kpiTarget(kpi);
  const arrow = ARROWS[kpi.direction];
  return (
    <li
      data-kpi={kpi.id}
      data-verdict={kpi.verdict}
      className="grid min-w-0 grid-cols-[158px_minmax(0,1fr)] content-start gap-x-2.5 border border-t-[3px] border-border bg-surface px-3.5 pt-3 pb-3.5 @min-[900px]:flex @min-[900px]:flex-col"
      style={{ borderTopColor: tone.border }}
    >
      <h3 className="col-span-full min-h-[21px] font-semibold">{kpi.title}</h3>
      <div className={spark ? "" : "col-span-full"}>
        <p
          className={`mt-2 text-[32px] leading-[1.15] font-medium tracking-[-0.02em] whitespace-nowrap @min-[900px]:text-[38px] ${
            kpi.verdict === "too_early" ? "text-fg-muted" : ""
          }`}
        >
          {kpiNumber(kpi)}
        </p>
        <p className="text-xs leading-[1.4] text-fg-muted">{kpi.unit}</p>
        <p className="mt-2 text-[15px] font-semibold text-fg-soft" style={{ color: tone.text }}>
          {arrow && kpi.verdict !== "too_early" && <span aria-hidden>{arrow} </span>}
          {VERDICTS[kpi.verdict]}
        </p>
        <p className="min-h-[18px] text-xs text-fg-muted">{kpiWas(kpi, compared)}</p>
      </div>
      {spark && (
        <Sparkline
          title={kpi.title}
          spark={spark}
          color={tone.line}
          target={target === null ? "" : `target ${kpiValue(kpi.kind, target)}`}
        />
      )}
      <p className="col-span-full mt-2 text-xs leading-[1.45] text-fg-muted">{kpiWhy(kpi)}</p>
    </li>
  );
}

const HEIGHT = 78;
const BASE = 60;
const TOP = 6;

/** The value over the period. Pointing at it, or the arrow keys, read a day. */
function Sparkline({
  title,
  spark,
  color,
  target,
}: {
  title: string;
  spark: Spark;
  color: string;
  target: string;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const w = useWidth(ref);
  const [picked, setPicked] = useState<number | null>(null);
  const { points, max } = spark;
  const n = points.length;
  const x = (i: number) => (n > 1 ? 6 + ((w - 14) * i) / (n - 1) : w / 2);
  const y = (v: number) => BASE - ((BASE - TOP) * Math.min(v, max)) / max;
  const drawn = points.flatMap((p, i) => (p.value === null ? [] : [{ i, value: p.value }]));
  const last = drawn[drawn.length - 1];
  const shown = picked === null ? undefined : points[picked];
  const inline = w > 200;
  const move = (i: number) => setPicked(Math.max(0, Math.min(n - 1, i)));
  const label = [`${title} over time${target && `, ${target}`}`, ...points.map((p) => p.text)].join(
    "\n",
  );
  return (
    <div ref={ref} className="relative mt-2 min-w-0 @min-[900px]:mt-2.5">
      {/* One tab stop per chart, announced as an image with all its values. */}
      {/* oxlint-disable jsx-a11y/prefer-tag-over-role, jsx-a11y/no-noninteractive-tabindex, jsx-a11y/no-noninteractive-element-interactions */}
      <svg
        role="img"
        aria-label={label}
        tabIndex={0}
        width="100%"
        height={HEIGHT}
        className="block"
        onPointerMove={(e) => {
          const at = e.clientX - e.currentTarget.getBoundingClientRect().left;
          move(n > 1 ? Math.round(((at - 6) / Math.max(1, w - 14)) * (n - 1)) : 0);
        }}
        onPointerLeave={() => setPicked(null)}
        onFocus={() => setPicked((p) => p ?? n - 1)}
        onBlur={() => setPicked(null)}
        onKeyDown={(e) => {
          if (e.key !== "ArrowLeft" && e.key !== "ArrowRight") return;
          e.preventDefault();
          move((picked ?? n - 1) + (e.key === "ArrowLeft" ? -1 : 1));
        }}
      >
        <line x1={0} x2={w} y1={BASE} y2={BASE} className="stroke-border" />
        {spark.target !== null && (
          <line
            x1={0}
            x2={w}
            y1={y(spark.target)}
            y2={y(spark.target)}
            className="stroke-fg-soft"
            strokeWidth={1.5}
            strokeDasharray="6 4"
          />
        )}
        {picked !== null && (
          <line x1={x(picked)} x2={x(picked)} y1={TOP} y2={BASE} className="stroke-border-strong" />
        )}
        <path
          d={drawn.map((p, k) => `${k ? "L" : "M"}${x(p.i)} ${y(p.value)}`).join("")}
          fill="none"
          stroke={color}
          strokeWidth={2}
          strokeLinejoin="round"
        />
        {last && (
          <circle
            cx={x(last.i)}
            cy={y(last.value)}
            r={4.5}
            fill={color}
            className="stroke-surface"
            strokeWidth={2}
          />
        )}
        <g fontSize={11} className="fill-fg-dim">
          <text x={0} y={HEIGHT - 2}>
            {points[0]?.day}
          </text>
          {n > 1 && (
            <text x={w} y={HEIGHT - 2} textAnchor="end">
              {points[n - 1]?.day}
            </text>
          )}
          {inline && target && (
            <text x={w / 2} y={HEIGHT - 2} textAnchor="middle" className="fill-fg-soft">
              - - {target}
            </text>
          )}
        </g>
      </svg>
      {/* oxlint-enable jsx-a11y/prefer-tag-over-role, jsx-a11y/no-noninteractive-tabindex, jsx-a11y/no-noninteractive-element-interactions */}
      {!inline && target && (
        <p aria-hidden className="mt-1.5 text-right text-xs text-fg-muted">
          - - {target}
        </p>
      )}
      {shown && (
        <p
          aria-hidden
          className="pointer-events-none absolute right-0 bottom-full z-10 border border-border-strong bg-surface-2 px-2 py-1 text-xs whitespace-nowrap text-fg"
        >
          {shown.text}
        </p>
      )}
    </div>
  );
}
