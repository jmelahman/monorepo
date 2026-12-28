import type { ReactNode } from "react";
import type { InsightsReport } from "@/api/insights";
import { DECISION_COLUMNS, decisionTable } from "./insightsModel";
import {
  type Dot,
  inTheWay,
  type ModelRow,
  models,
  quotaPace,
  TIME_PARTS,
  timeUse,
} from "./kpiModel";

const HATCH = "repeating-linear-gradient(135deg,#2c2c31 0 5px,#3a3a41 5px 10px)";

function Section({ title, take, children }: { title: string; take: string; children?: ReactNode }) {
  return (
    <section className="border-t border-border pt-4">
      <h2 className="text-base font-semibold">{title}</h2>
      {take && <p className="mt-0.5 text-fg-soft">{take}</p>}
      {children}
    </section>
  );
}

function Fine({ children }: { children: string }) {
  return children ? <p className="mt-2.5 text-xs text-fg-dim">{children}</p> : null;
}

export function TimeSection({ data }: { data: InsightsReport }) {
  const time = timeUse(data);
  if (!time) {
    return <Section title="Where a ticket's time goes" take="Appears when a ticket is done." />;
  }
  return (
    <Section title="Where a ticket's time goes" take={time.take}>
      <div className="mt-3.5 grid items-center gap-x-4 gap-y-1 text-[13px] @min-[900px]:grid-cols-[120px_1fr] @min-[900px]:gap-y-2.5">
        {time.rows.map((row) => (
          <TimeBar key={row.label} label={row.label} segments={row.segments} />
        ))}
      </div>
      <ul className="mt-3 flex flex-wrap gap-x-[18px] gap-y-1.5 text-xs text-fg-soft">
        {TIME_PARTS.map(([, name, color]) => (
          <li key={name} className="flex items-center gap-1.5">
            <span aria-hidden className="size-[11px]" style={{ background: color ?? HATCH }} />
            {name}
          </li>
        ))}
      </ul>
      <Fine>{time.fine}</Fine>
    </Section>
  );
}

function shareText(percent: number): string {
  return percent > 0 && percent < 1 ? "under 1%" : `${Math.round(percent)}%`;
}

function TimeBar({
  label,
  segments,
}: {
  label: string;
  segments: { name: string; color: string | null; percent: number }[];
}) {
  const parts = segments.map((s) => `${s.name} ${shareText(s.percent)}`);
  return (
    <>
      <span>{label}</span>
      {/* One tab stop per bar; focus and hover both show every share. */}
      {/* oxlint-disable jsx-a11y/prefer-tag-over-role, jsx-a11y/no-noninteractive-tabindex */}
      <div
        role="img"
        aria-label={`${label}: ${parts.join(", ")}`}
        tabIndex={0}
        className="group relative mb-2.5 flex h-7 gap-0.5 @min-[900px]:mb-0"
      >
        {segments
          .filter((s) => s.percent > 0.3)
          .map((s) => (
            <span
              key={s.name}
              className={`min-w-0 overflow-hidden text-xs leading-7 whitespace-nowrap ${
                s.color ? "text-black" : "text-fg"
              } ${s.percent >= 9 ? "pl-[7px]" : ""}`}
              style={{ flex: `${s.percent} 0 0`, background: s.color ?? HATCH }}
            >
              {s.percent >= 9 ? shareText(s.percent) : ""}
            </span>
          ))}
        <span className="pointer-events-none absolute top-full left-0 z-10 mt-1 hidden flex-col border border-border-strong bg-surface-2 px-2 py-1 text-xs text-fg group-hover:flex group-focus-visible:flex">
          {parts.map((p) => (
            <span key={p}>{p}</span>
          ))}
        </span>
      </div>
      {/* oxlint-enable jsx-a11y/prefer-tag-over-role, jsx-a11y/no-noninteractive-tabindex */}
    </>
  );
}

const tickets = (n: number) => `${n} ${n === 1 ? "ticket" : "tickets"}`;

const MEASURES = [
  { title: "Right the first time", better: "better →", none: "", of: (m: ModelRow) => m.firstPass },
  {
    title: "Time, small tickets",
    better: "← better",
    none: "no small tickets yet",
    of: (m: ModelRow) => m.time,
  },
  {
    title: "Cost, small tickets",
    better: "← better",
    none: "no small tickets yet",
    of: (m: ModelRow) => m.cost,
  },
] as const;

export function ModelsSection({ data, wide }: { data: InsightsReport; wide: boolean }) {
  const compared = models(data);
  if (!compared) {
    return <Section title="Models compared" take="Appears when a model has 5 reviewed tickets." />;
  }
  const { rows } = compared;
  return (
    <Section title="Models compared" take={compared.take}>
      {wide ? (
        <table className="mt-3.5 w-full table-fixed border-collapse text-left text-[13px]">
          <thead>
            <tr className="text-xs text-fg-muted">
              <th scope="col" className="w-[210px]">
                <span className="sr-only">Model</span>
              </th>
              {MEASURES.map((m) => (
                <th key={m.title} scope="col" className="pb-1.5 pl-8 font-normal">
                  <span className="flex justify-between">
                    {m.title} <span>{m.better}</span>
                  </span>
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {rows.map((row) => (
              <tr key={row.model} className="h-11">
                <th scope="row" className="border-t border-border font-normal">
                  <span className="block truncate" title={row.model}>
                    {row.model}
                  </span>
                  <span className="block text-[11px] leading-[1.3] text-fg-dim">
                    {row.reviewed} reviewed
                  </span>
                </th>
                {MEASURES.map((m) => (
                  <td key={m.title} className="pl-8">
                    <div className="flex h-11 flex-col justify-center border-t border-border">
                      <Strip dot={m.of(row)} none={m.none} />
                    </div>
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      ) : (
        MEASURES.map((m) => {
          const measured = rows.flatMap((row) => {
            const dot = m.of(row);
            return dot ? [{ row, dot }] : [];
          });
          return (
            <div key={m.title} className="pt-4 text-[13px]">
              <h3 className="flex justify-between pb-1.5 text-xs text-fg-muted">
                {m.title} <span>{m.better}</span>
              </h3>
              {measured.length === 0 && <span className="text-xs text-fg-dim">{m.none}</span>}
              <ul>
                {measured.map(({ row, dot }) => (
                  <li key={row.model} className="border-t border-border pt-2 pb-4">
                    <span className="mb-3.5 flex justify-between gap-3">
                      <span className="truncate">{row.model}</span>
                      <small className="shrink-0 text-[11px] text-fg-dim">
                        {m.none ? tickets(dot.tickets) : `${row.reviewed} reviewed`}
                      </small>
                    </span>
                    <Strip dot={dot} none="" />
                  </li>
                ))}
              </ul>
            </div>
          );
        })
      )}
      <Fine>
        {[compared.fine, compared.board && `Times are from ${compared.board} only.`]
          .filter(Boolean)
          .join(" ")}
      </Fine>
    </Section>
  );
}

function Strip({ dot, none }: { dot: Dot | null; none: string }) {
  if (!dot) return <span className="text-xs text-fg-dim">{none}</span>;
  const left = `${dot.at}%`;
  return (
    <div
      className="relative mr-[72px] ml-1.5 h-px bg-border-strong"
      title={`${dot.text}, from ${tickets(dot.tickets)}`}
    >
      <span
        aria-hidden
        className={`absolute -top-1.5 -ml-1.5 size-3 rounded-full ring-2 ring-bg ${
          dot.few ? "border-2 border-[#5d95b1] bg-bg" : "bg-accent-500"
        }`}
        style={{ left }}
      />
      <span
        className={`absolute -top-2.5 ml-3 bg-bg px-[3px] whitespace-nowrap ${dot.few ? "text-fg-muted" : ""}`}
        style={{ left }}
      >
        {dot.text}
        <span className="sr-only">, from {tickets(dot.tickets)}</span>
      </span>
    </div>
  );
}

export function InTheWaySection({ data }: { data: InsightsReport }) {
  const way = inTheWay(data);
  if (!way) return <Section title="What got in the way" take="Nothing reported." />;
  return (
    <Section title="What got in the way" take={way.take}>
      <div className="mt-3.5 grid gap-x-12 gap-y-4 text-[13px] @min-[900px]:grid-cols-2">
        {way.causes.length > 0 && (
          <div>
            <h3 className="mb-2.5 font-semibold text-fg-soft">Time lost, as reported by workers</h3>
            <ul>
              {way.causes.map((c) => (
                <li
                  key={c.name}
                  className="grid h-8 grid-cols-[162px_1fr] items-center gap-3 @min-[900px]:grid-cols-[190px_1fr]"
                >
                  <span>{c.name}</span>
                  <span className="flex items-center gap-2 pr-[70px] whitespace-nowrap">
                    <span
                      aria-hidden
                      className="h-4 min-w-0.5 shrink-0 rounded-r-[3px] bg-accent-500"
                      style={{ width: `${c.width}%` }}
                    />
                    {c.text}
                  </span>
                </li>
              ))}
            </ul>
            <Fine>{way.causesFine}</Fine>
          </div>
        )}
        {way.fixes.length > 0 && (
          <div>
            <h3 className="mb-2.5 font-semibold text-fg-soft">Did the fixes work?</h3>
            <ul>
              {way.fixes.map((f) => (
                <li
                  key={f.key}
                  className="grid gap-x-3 gap-y-0.5 border-t border-border py-[7px] first:border-t-0 first:pt-0 @min-[900px]:grid-cols-[150px_1fr]"
                >
                  <b className={`font-semibold ${f.stopped ? "text-fg-soft" : "text-[#f87171]"}`}>
                    {f.stopped ? "✓ Quiet so far" : "✕ Still happening"}
                  </b>
                  <span className="min-w-0 break-words">
                    {f.title}
                    <small className="block text-xs text-fg-dim">{f.counts}</small>
                  </span>
                </li>
              ))}
            </ul>
            <Fine>{way.fixesFine}</Fine>
          </div>
        )}
      </div>
    </Section>
  );
}

const clamp = (n: number) => Math.min(100, Math.max(0, n));

export function QuotaSection({ data }: { data: InsightsReport }) {
  const rows = quotaPace(data);
  if (rows.length === 0) return null;
  const marked = rows.some((q) => q.elapsed !== null);
  return (
    <Section
      title="Weekly quota"
      take={marked ? "The white mark shows how much of the week has passed." : ""}
    >
      <ul className="mt-3.5 grid gap-x-8 gap-y-[18px] text-[13px] @min-[900px]:grid-cols-3">
        {rows.map((q) => (
          <li key={q.label}>
            <b className="font-semibold">{q.label}</b> {Math.round(q.used)}% used
            {q.elapsed !== null && (
              <span className="sr-only">, {Math.round(q.elapsed)}% of the week has passed</span>
            )}
            <div aria-hidden className="relative mt-2.5 mb-2 h-3 bg-surface-3">
              <div
                className={`h-full ${q.hot ? "bg-[#f87171]" : "bg-accent-500"}`}
                style={{ width: `${clamp(q.used)}%` }}
              />
              {q.elapsed !== null && (
                <div
                  className="absolute -top-1 h-5 w-0.5 bg-fg"
                  style={{ left: `${clamp(q.elapsed)}%` }}
                />
              )}
            </div>
            <span className={q.hot ? "text-[#f87171]" : ""}>{q.text}</span>
            {q.read && <small className="block text-xs text-fg-muted">{q.read}</small>}
          </li>
        ))}
      </ul>
    </Section>
  );
}

export function DecisionSection({ data }: { data: InsightsReport }) {
  const table = decisionTable(data);
  if (!table) return null;
  return (
    <Section title="Decision models" take={table.take}>
      {table.rows.length > 0 && (
        <div className="mt-3.5 overflow-x-auto">
          <table className="w-full border-collapse text-left text-[13px]">
            <thead>
              <tr className="text-xs text-fg-muted">
                {DECISION_COLUMNS.map(([label, title], i) => (
                  <th
                    key={label}
                    scope="col"
                    title={title}
                    className={`pb-1.5 font-normal ${i > 0 ? "pl-6" : ""} ${i === 1 || i === 2 || i === 3 ? "text-right" : ""}`}
                  >
                    {label}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {table.rows.map((row) => (
                <tr key={row.key} className="border-t border-border">
                  {row.cells.map((cell, i) => (
                    <td
                      key={DECISION_COLUMNS[i]?.[0] ?? i}
                      className={`py-2 ${i > 0 ? "pl-6" : ""} ${i === 1 || i === 2 || i === 3 ? "text-right tabular-nums" : ""} ${i === 4 && row.small ? "text-fg-dim" : ""}`}
                    >
                      {cell}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <Fine>{table.note}</Fine>
    </Section>
  );
}
