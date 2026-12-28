// Pure derivations behind the Insights page: the four headline numbers and
// the data of its charts and quality table. Mirrors native/linux/src/ui/insights/view_model.rs;
// both are tested against native/linux/tests/fixtures/insights-redesign.json so
// ordering, colors, rounding and legend text stay identical.
import type { UsageTotals } from "@/api/client";
import type {
  InsightsCostSummary,
  InsightsFrictionCounts,
  InsightsFrictionPeriod,
  InsightsModelQuality,
  InsightsQualityCounts,
  InsightsReport,
  InsightsTimeParts,
  InsightsTimeSummary,
} from "@/api/insights";
import { formatTokens } from "../studio/shell";
import { costText, dollars } from "../studio/ticketUsage";

const MIXED = "Mixed";
const UNKNOWN = "Unknown";
export const PALETTE = ["#5b8def", "#f2a541", "#3fb68b", "#c774e8", "#e5646e", "#46b8d0"];
export const MIXED_COLOR = "#8a8a93";
export const UNKNOWN_COLOR = "#4a4a52";
/** Below this width KPIs wrap and charts stack in reading order. */
const NARROW_WIDTH = 900;

export const WEEK_SECONDS = 168 * 3600;
/** Rates and medians with fewer samples than this stay neutral. */
const MIN_TONED_SAMPLE = 10;

export type Tone = "neutral" | "good" | "bad";

export function toneStatus(tone: Tone): string {
  return tone === "good" ? "on target" : tone === "bad" ? "check" : "";
}

export type Kpi = { label: string; value: string; caption: string; tone: Tone };

/** Humanizes seconds: `45s`, `12m`, `2h 15m`, `1d 3h`. */
export function formatHumanDuration(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return "—";
  const s = Math.round(seconds);
  if (s < 60) return `${s}s`;
  if (s < 3600) return `${Math.floor(s / 60)}m`;
  if (s < 86400) {
    const h = Math.floor(s / 3600);
    const m = Math.floor((s % 3600) / 60);
    return m > 0 ? `${h}h ${m}m` : `${h}h`;
  }
  const d = Math.floor(s / 86400);
  const h = Math.floor((s % 86400) / 3600);
  return h > 0 ? `${d}d ${h}h` : `${d}d`;
}

export function harnessShortLabel(id: string, fallback = ""): string {
  const known: Record<string, string> = {
    claude: "Claude",
    agy: "agy",
    opencode: "OpenCode",
    codex: "Codex",
  };
  return known[id] ?? (fallback || id);
}

export function countWord(n: number, singular: string, plural: string): string {
  return `${n} ${n === 1 ? singular : plural}`;
}

export function percent(n: number, d: number): number | undefined {
  return d > 0 ? (100 * n) / d : undefined;
}

function percentText(p: number | undefined): string {
  return p === undefined ? "—" : `${Math.round(p)}%`;
}

function lowerIsBetter(p: number | undefined, n: number, good: number, bad: number): Tone {
  if (p === undefined || n < MIN_TONED_SAMPLE) return "neutral";
  if (p < good) return "good";
  if (p >= bad) return "bad";
  return "neutral";
}

/** The four headline numbers, left to right. */
export function kpis(r: InsightsReport): Kpi[] {
  const t = r.throughput;
  const e = r.efficiency;
  const done = r.time.all;
  const cycle = done.median_seconds ?? undefined;
  let cycleTone: Tone = "neutral";
  if (cycle !== undefined && done.tickets >= MIN_TONED_SAMPLE) {
    if (cycle <= 1800) cycleTone = "good";
    else if (cycle > 3600) cycleTone = "bad";
  }
  const q = r.quality;
  const firstPass = percent(q.first_pass_tickets, q.reviewed_tickets);
  let firstPassTone: Tone = "neutral";
  if (firstPass !== undefined && q.reviewed_tickets >= MIN_TONED_SAMPLE) {
    if (firstPass >= 70) firstPassTone = "good";
    else if (firstPass < 50) firstPassTone = "bad";
  }
  const timeouts = percent(e.timeout_tickets, e.landed_tickets);
  return [
    { label: "Done", value: String(t.done_tickets), caption: "tickets", tone: "neutral" },
    {
      label: "Doing → Done",
      value: cycle === undefined ? "—" : formatHumanDuration(cycle),
      caption: `median · ${countWord(done.tickets, "ticket", "tickets")}`,
      tone: cycleTone,
    },
    {
      label: "First pass",
      value: percentText(firstPass),
      caption: `${q.first_pass_tickets}/${q.reviewed_tickets} reviewed · ${q.not_reviewed_tickets} not reviewed`,
      tone: firstPassTone,
    },
    {
      label: "Timed out",
      value: percentText(timeouts),
      caption: `${e.timeout_tickets}/${e.landed_tickets} landed`,
      tone: lowerIsBetter(timeouts, e.landed_tickets, 5, 10),
    },
  ];
}

type Row = { bucket: string; harness: string; model: string; count: number };
type Bucket = { start: string; total: number; partial: boolean };
type Reconciled = {
  bucket: "day" | "week";
  buckets: Bucket[];
  rows: Row[];
  unattributed: number;
};

const byString = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);

/**
 * Breakdown rows assigned to their bucket. The server leaves out Done
 * tickets it cannot attribute to a harness, so each bucket's total is what
 * its rows add up to and `unattributed` counts the rest.
 */
function reconcile(r: InsightsReport): Reconciled {
  const t = r.throughput;
  const weekly = r.trends.bucket === "week" && r.trends.buckets.length > 0;
  let buckets: Bucket[];
  if (weekly) {
    buckets = r.trends.buckets.map((b) => ({
      start: b.start,
      total: b.done_tickets,
      partial: b.days < 7,
    }));
  } else {
    const perDay = Object.keys(t.done_tickets_per_day).length
      ? t.done_tickets_per_day
      : t.done_breakdown.reduce<Record<string, number>>((acc, row) => {
          acc[row.day_utc] = (acc[row.day_utc] ?? 0) + row.count;
          return acc;
        }, {});
    buckets = Object.keys(perDay)
      .sort(byString)
      .map((day) => ({ start: day, total: perDay[day] ?? 0, partial: false }));
  }
  const first = buckets[0];
  if (first && r.window.since.slice(11, 19) !== "00:00:00") first.partial = true;
  const last = buckets.at(-1);
  if (last) last.partial = true;
  const indexOf = (day: string): number => {
    if (!weekly) return buckets.findIndex((b) => b.start === day);
    for (let i = buckets.length - 1; i >= 0; i--) {
      if ((buckets[i]?.start ?? "") <= day) return i;
    }
    return -1;
  };
  const rows: Row[] = [];
  const sums = buckets.map(() => 0);
  for (const row of t.done_breakdown) {
    const i = indexOf(row.day_utc);
    const bucket = buckets[i];
    if (!bucket) continue;
    sums[i] = (sums[i] ?? 0) + row.count;
    rows.push({
      bucket: bucket.start,
      harness: row.harness,
      model: row.observed_model,
      count: row.count,
    });
  }
  let unattributed = 0;
  buckets.forEach((b, i) => {
    const sum = sums[i] ?? 0;
    unattributed += Math.max(0, b.total - sum);
    b.total = sum;
  });
  return { bucket: weekly ? "week" : "day", buckets, rows, unattributed };
}

function countsBy(rows: Row[], pick: (r: Row) => string): Map<string, number> {
  const counts = new Map<string, number>();
  for (const r of rows) counts.set(pick(r), (counts.get(pick(r)) ?? 0) + r.count);
  return counts;
}

/** Descending count, then ID; Mixed and Unknown last; each with its color. */
function ordered(counts: Map<string, number>): { id: string; count: number; color: string }[] {
  const known = [...counts]
    .filter(([id]) => id !== MIXED && id !== UNKNOWN)
    .sort((a, b) => b[1] - a[1] || byString(a[0], b[0]))
    .map(([id, count], i) => ({ id, count, color: PALETTE[i % PALETTE.length] ?? "" }));
  for (const [id, color] of [
    [MIXED, MIXED_COLOR],
    [UNKNOWN, UNKNOWN_COLOR],
  ] as const) {
    const n = counts.get(id);
    if (n !== undefined) known.push({ id, count: n, color });
  }
  return known;
}

type Slice = { id: string; label: string; count: number; legend: string; color: string };
export type Donut = { total: number; slices: Slice[] };

function harnessLabel(id: string): string {
  return id === MIXED || id === UNKNOWN ? id : harnessShortLabel(id, id);
}

function donut(counts: Map<string, number>, label: (id: string) => string): Donut {
  const total = [...counts.values()].reduce((a, b) => a + b, 0);
  const slices = ordered(counts)
    .filter((s) => s.count > 0)
    .map(({ id, count, color }) => {
      const l = label(id);
      return {
        id,
        label: l,
        count,
        color,
        legend: `${l}  ${count} · ${percentText(percent(count, total))}`,
      };
    });
  return { total, slices };
}

/** Done tickets left out of the harness charts for lack of a known harness. */
export function unattributedDone(r: InsightsReport): number {
  return reconcile(r).unattributed;
}

/** Done by worker harness. */
export function harnessDonut(r: InsightsReport): Donut {
  return donut(
    countsBy(reconcile(r).rows, (row) => row.harness),
    harnessLabel,
  );
}

/** Done by observed model. */
export function modelDonut(r: InsightsReport): Donut {
  return donut(
    countsBy(reconcile(r).rows, (row) => row.model),
    (id) => id,
  );
}

/** Offered only when at least 80% of Done map to a single observed model. */
export function modelSplitAvailable(r: InsightsReport): boolean {
  const counts = countsBy(reconcile(r).rows, (row) => row.model);
  let total = 0;
  let known = 0;
  for (const [id, n] of counts) {
    total += n;
    if (id !== MIXED && id !== UNKNOWN) known += n;
  }
  return total > 0 && known * 5 >= total * 4;
}

type DailyColumn = {
  start: string;
  total: number;
  partial: boolean;
  segments: [string, number][];
};
export type Daily = { bucket: "day" | "week"; columns: DailyColumn[] };

/** Stacked Done per day (per week for long windows), in donut order. */
export function daily(r: InsightsReport): Daily {
  const rec = reconcile(r);
  const order = ordered(countsBy(rec.rows, (row) => row.harness)).map((s) => s.id);
  const columns = rec.buckets.map((b) => ({
    start: b.start,
    total: b.total,
    partial: b.partial,
    segments: order
      .map((h): [string, number] => [
        h,
        rec.rows
          .filter((row) => row.bucket === b.start && row.harness === h)
          .reduce((a, row) => a + row.count, 0),
      ])
      .filter(([, n]) => n > 0),
  }));
  return { bucket: rec.bucket, columns };
}

const TIME_PARTS = [
  ["Working", "working_seconds"],
  ["Queued for a job", "queued_seconds"],
  ["Job running", "job_seconds"],
  ["Waiting on user or limit", "waiting_seconds"],
  ["Waiting for review", "review_seconds"],
  ["Unknown", "unknown_seconds"],
] as const satisfies readonly (readonly [string, keyof InsightsTimeParts])[];

export type TimeShare = { label: string; percent: number; text: string };

function durationText(seconds: number | null): string {
  return seconds === null ? "—" : formatHumanDuration(seconds);
}

function shareText(s: InsightsTimeSummary, part: keyof InsightsTimeParts): string {
  return percentText(percent(s.parts[part], s.total_seconds));
}

/** `now`, followed by the window before's value when there is one. */
function withWas(now: string, was: string | null): string {
  return was === null ? now : `${now} · was ${was}`;
}

/** Where all Doing → Done time went; none without a Done ticket. */
export function timeShares(r: InsightsReport): TimeShare[] {
  const { all, previous } = r.time;
  if (all.tickets === 0) return [];
  return TIME_PARTS.map(([label, part]) => ({
    label,
    percent: percent(all.parts[part], all.total_seconds) ?? 0,
    text: withWas(shareText(all, part), previous.tickets > 0 ? shareText(previous, part) : null),
  }));
}

function mixText(entries: [string, number][]): string {
  return entries.map(([name, n]) => `${name} ${n}`).join(", ");
}

/** A harness's working time is unknown before its turns were recorded. */
function recordedNote(r: InsightsReport): string[] {
  const since = r.time.recorded_since.map((h) => `${h.harness} ${h.since.slice(0, 10)}`);
  return since.length === 0 ? [] : [`Worker turns recorded since: ${since.join(", ")}`];
}

/** Median working time, and the model and size mix behind the overall figures. */
export function timeNotes(r: InsightsReport): string[] {
  const { all, previous } = r.time;
  if (all.tickets === 0) return [];
  const was = previous.tickets > 0;
  const models = (o: typeof all) => mixText(o.mix.map((m) => [m.model, m.tickets]));
  const sizes = (o: typeof all) => mixText(o.sizes.map((s) => [s.size, s.tickets]));
  const working = withWas(
    durationText(all.median_working_seconds),
    was ? durationText(previous.median_working_seconds) : null,
  );
  return [
    `Median working ${working} (${all.working_tickets} of ${countWord(all.tickets, "ticket", "tickets")} timed)`,
    `Models: ${withWas(models(all), was ? models(previous) : null)}`,
    `Sizes: ${withWas(sizes(all), was ? sizes(previous) : null)}`,
    ...recordedNote(r),
  ];
}

/** The time table's columns: header and what it means. */
export const TIME_COLUMNS = [
  ["Board", "Board"],
  ["Model", "The model that did the work"],
  ["Size", "The ticket's latest estimate"],
  ["Tickets", "Tickets done in the window"],
  ["Doing → Done", "Median time from Doing to Done"],
  ["Working", "Median time in worker turns, over tickets that recorded them all"],
  ["Queued", "Share of the group's time spent with a job queued"],
] as const;

export type TimeTable = { rows: { key: string; cells: string[] }[]; note: string };

/** Like compared with like: one row per board, model and size. */
export function timeTable(r: InsightsReport): TimeTable | null {
  const t = r.time;
  if (t.all.tickets === 0) return null;
  const rows = t.groups.map((g) => {
    const value = (text: (s: InsightsTimeSummary) => string) =>
      withWas(text(g), g.previous ? text(g.previous) : null);
    return {
      key: `${g.board_id}/${g.model}/${g.size}`,
      cells: [
        g.board,
        g.model,
        g.size,
        value((s) => String(s.tickets)),
        value((s) => durationText(s.median_seconds)),
        value((s) => durationText(s.median_working_seconds)),
        value((s) => shareText(s, "queued_seconds")),
      ],
    };
  });
  return {
    rows,
    note: `Not in a group: ${t.hidden_tickets} in groups under ${t.min_group_tickets}, ${t.unsized_tickets} unsized, ${t.unknown_model_tickets} of unknown model, ${t.mixed_model_tickets} of several models.`,
  };
}

/** The cost table's columns: header and what it means. */
export const COST_COLUMNS = [
  ["Model", "The model behind at least 90% of the work's new tokens"],
  ["Size", "The ticket's latest estimate"],
  ["Tickets", "Tickets done in the window"],
  ["Full figures", "Tickets with all their tokens on record and every model priced"],
  ["Median", "Median cost of a ticket with full figures"],
  ["Total", "What the tickets with full figures cost together"],
] as const;

export const COST_WEEK_COLUMNS = [
  ["Week from", "The first of 7 days, counted back from now"],
  ["Tickets", "Tickets done in the week"],
  ["Full figures", "Tickets with all their tokens on record and every model priced"],
  ["Median", "Median cost of a ticket with full figures"],
  ["S", "Median cost of an S ticket, and how many"],
  ["M", "Median cost of an M ticket, and how many"],
  ["L", "Median cost of an L ticket, and how many"],
  ["Total", "What the tickets with full figures cost together"],
] as const;

export type CostTable = {
  rows: { key: string; small: boolean; cells: string[] }[];
  weekRows: { key: string; small: boolean; cells: string[] }[];
  notes: string[];
};

/** What one ticket costs: dollars, or tokens for a model without a price. */
function costMedian(s: InsightsCostSummary): string {
  if (s.median_usd != null) return dollars(s.median_usd);
  return s.median_new_tokens != null ? `${formatTokens(s.median_new_tokens)} new tokens` : "—";
}

function costTotal(s: InsightsCostSummary): string {
  return s.priced_tickets > 0 ? dollars(s.total_usd) : "—";
}

function costCoverage(s: InsightsCostSummary): string {
  return `${s.priced_tickets} of ${s.tickets} (${percentText(percent(s.priced_tickets, s.tickets))})`;
}

function costNotes(r: InsightsReport): string[] {
  const { all, previous, agents, prices_checked } = r.cost;
  const notes: string[] = [];
  if (all.tickets > 0) {
    const was = previous.priced_tickets > 0;
    const left = [
      all.partial_tickets > 0 && `${all.partial_tickets} partly known`,
      all.unknown_tickets > 0 && `${all.unknown_tickets} unknown`,
      all.unpriced_tickets > 0 && `${all.unpriced_tickets} without a list price`,
    ].filter(Boolean);
    notes.push(
      `Median ticket: ${withWas(costMedian(all), was ? costMedian(previous) : null)}`,
      `Total: ${withWas(costTotal(all), was ? costTotal(previous) : null)}`,
      `Automatic reviews in that: ${withWas(dollars(all.reviews_usd), was ? dollars(previous.reviews_usd) : null)}`,
      `Full figures: ${withWas(costCoverage(all), previous.tickets > 0 ? costCoverage(previous) : null)}`,
    );
    if (left.length > 0) notes.push(`Left out of the dollars: ${left.join(", ")}`);
  }
  const hasTokens = (u: UsageTotals) => u.cost_usd != null || u.unpriced_tokens > 0;
  if (hasTokens(agents)) {
    const text = (u: UsageTotals) => (hasTokens(u) ? costText(u, false) : dollars(0));
    const since =
      agents.previous === null && agents.recorded_since
        ? ` (recorded since ${agents.recorded_since.slice(0, 10)})`
        : "";
    notes.push(
      `Directors and staff agents, on no ticket: ${withWas(text(agents), agents.previous ? text(agents.previous) : null)}${since}`,
    );
  }
  if (notes.length > 0) {
    notes.push(
      `Estimates at public API list prices, checked ${prices_checked}. Not what you pay on a subscription.`,
    );
  }
  return notes;
}

/** What Done tickets cost, by model and size and by week. */
export function costTable(r: InsightsReport): CostTable | null {
  const c = r.cost;
  const notes = costNotes(r);
  if (c.prices_checked === "" || notes.length === 0) return null;
  const small = (s: InsightsCostSummary) => s.priced_tickets < c.min_group_tickets;
  return {
    rows: c.groups.map((g) => {
      const value = (text: (s: InsightsCostSummary) => string) =>
        withWas(text(g), g.previous ? text(g.previous) : null);
      return {
        key: `${g.model}/${g.size}`,
        small: small(g),
        cells: [
          g.model,
          g.size,
          value((s) => String(s.tickets)),
          value((s) => String(s.priced_tickets)),
          value(costMedian),
          value(costTotal),
        ],
      };
    }),
    weekRows: c.weeks.map((w) => ({
      key: w.since,
      small: small(w),
      cells: [
        w.since.slice(0, 10),
        String(w.tickets),
        String(w.priced_tickets),
        costMedian(w),
        ...w.sizes.map((s) =>
          s.median_usd == null ? "—" : `${dollars(s.median_usd)} (${s.priced_tickets})`,
        ),
        costTotal(w),
      ],
    })),
    notes,
  };
}

export type Quota = {
  label: string;
  used: number;
  elapsed: number | null;
  text: string;
  ahead: boolean;
  stale: boolean;
};

/** Readings older than this are marked with their age instead of "now". */
const STALE_AFTER_SECONDS = 30 * 60;

export function quotaNote(rows: Quota[]): string {
  return rows.some((q) => q.stale)
    ? "machine-wide · old readings marked · tick = week elapsed"
    : "machine-wide · tick = week elapsed";
}

export function unixSeconds(ts?: string | null): number | undefined {
  if (!ts) return undefined;
  const ms = Date.parse(ts);
  return Number.isNaN(ms) ? undefined : Math.floor(ms / 1000);
}

export function formatAgo(seconds: number): string {
  const s = Math.max(0, Math.round(seconds));
  if (s < 60) return "just now";
  if (s < 3600) return `${Math.round(s / 60)}m ago`;
  return `${formatHumanDuration(s)} ago`;
}

/** Weekly quota bullets per provider: fill is used, tick is week elapsed. */
export function quota(r: InsightsReport): Quota[] {
  const generated = unixSeconds(r.generated_at);
  return r.spend.harnesses.flatMap((h): Quota[] => {
    const used = h.weekly_percent;
    if (used == null) return [];
    const reset = unixSeconds(h.weekly_resets_at);
    const remaining =
      generated !== undefined && reset !== undefined ? reset - generated : undefined;
    const valid = remaining !== undefined && remaining > 0 && remaining <= WEEK_SECONDS;
    const usedText = `${Math.round(used)}% used`;
    const label = harnessShortLabel(h.id, h.label);
    const seen = unixSeconds(h.last_seen_at);
    const age = generated !== undefined && seen !== undefined ? generated - seen : undefined;
    const stale = age !== undefined && age > STALE_AFTER_SECONDS;
    const ageSuffix = stale ? ` · as of ${formatAgo(age)}` : "";
    if (!valid) {
      return [
        {
          label,
          used,
          elapsed: null,
          text: `${usedText} · pace unavailable${ageSuffix}`,
          ahead: false,
          stale,
        },
      ];
    }
    const elapsed = 100 * (1 - remaining / WEEK_SECONDS);
    const diff = used - elapsed;
    const pp = Math.round(diff);
    const absPp = Math.abs(pp);
    const pace =
      pp === 0
        ? "on pace"
        : `${countWord(absPp, "point", "points")} ${pp > 0 ? "ahead" : "behind"}`;
    return [
      {
        label,
        used,
        elapsed,
        text: `${usedText} · ${Math.round(elapsed)}% elapsed · ${pace}${ageSuffix}`,
        ahead: diff > 10,
        stale,
      },
    ];
  });
}

/** KPI and chart columns for a width in CSS px. */
export function layoutColumns(width: number): { kpi: number; chart: number } {
  return width >= NARROW_WIDTH ? { kpi: 4, chart: 2 } : { kpi: 2, chart: 1 };
}

/** Nothing finished, landed or reported: show one message. */
export function reportIsEmpty(r: InsightsReport): boolean {
  return (
    r.throughput.done_tickets === 0 &&
    r.efficiency.landed_tickets === 0 &&
    quota(r).length === 0 &&
    r.friction.days.length === 0 &&
    r.friction.fixes.length === 0 &&
    r.decision.calls === 0
  );
}

/** Color for each harness, shared by the donut and the stacked columns. */
export function harnessColors(r: InsightsReport): Map<string, string> {
  return new Map(harnessDonut(r).slices.map((s) => [s.id, s.color]));
}

/** Groups with fewer landed tickets than this are greyed. */
const SMALL_GROUP = 5;

/** The quality table's columns: header and what it means. */
export const QUALITY_COLUMNS = [
  ["Model", "The model that did the work"],
  ["Landed", "Landed tickets"],
  ["First pass", "Reviewed tickets that were never sent back"],
  ["Sent back", "Reviews that asked for changes"],
  [
    "Follow-up fix",
    "Tickets where another ticket's fix commit changed at least 5 of their lines within 7 days. So far: landed less than 7 days ago",
  ],
  ["Reviewed by", "Reviewer and number of reviews"],
] as const;

export type QualityRow = { small: boolean; cells: string[] };
export type QualityTable = { rows: QualityRow[]; note: string };

function rateText(n: number, of: number): string {
  return `${percentText(percent(n, of))} (${n}/${of})`;
}

function qualityRow(label: string, c: InsightsQualityCounts): QualityRow {
  const reviewed = c.reviewed_tickets > 0;
  const fixes: string[] = [];
  if (c.follow_up_tickets > 0) fixes.push(rateText(c.follow_up_fixed_tickets, c.follow_up_tickets));
  if (c.follow_up_open_tickets > 0) {
    fixes.push(`${c.follow_up_open_fixed_tickets}/${c.follow_up_open_tickets} so far`);
  }
  return {
    small: c.landed_tickets < SMALL_GROUP,
    cells: [
      label,
      String(c.landed_tickets),
      reviewed ? rateText(c.first_pass_tickets, c.reviewed_tickets) : "not reviewed",
      reviewed ? String(c.send_backs) : "—",
      fixes.join(", ") || "unknown",
      c.reviewers.map((v) => `${v.reviewer || "unknown model"} ${v.reviews}`).join(", ") || "—",
    ],
  };
}

export function modelLabel(m: InsightsModelQuality): string {
  switch (m.attribution) {
    case "observed":
      return m.model;
    case "requested":
      return `${m.model} (requested)`;
    case "mixed":
      return "Several models";
    default: {
      const harnesses = m.harnesses.map((h) => harnessShortLabel(h)).join(", ");
      return harnesses ? `Unknown (${harnesses})` : "Unknown";
    }
  }
}

/** One row per model that did the work, then all of them; null without landed tickets. */
export function qualityTable(r: InsightsReport): QualityTable | null {
  const q = r.quality;
  if (q.landed_tickets === 0) return null;
  const since = q.director_reviews_since?.slice(0, 10);
  return {
    rows: [...q.models.map((m) => qualityRow(modelLabel(m), m)), qualityRow("All", q)],
    note: since ? `Director reviews count from ${since}.` : "",
  };
}

/** Plain message in place of dash-only landed-ticket tables. */
export function noLandedText(r: InsightsReport): string {
  const hours = r.window.hours;
  const span =
    hours === 1
      ? "1 hour"
      : hours === 24
        ? "24 hours"
        : hours % 24 !== 0
          ? `${hours} hours`
          : `${countWord(hours / 24, "day", "days")}`;
  return `No tickets landed in ${span}.`;
}

export const FRICTION_DAY_COLUMNS = [
  ["Day (UTC)", "UTC calendar day"],
  ["Category", "Friction category"],
  ["Reports", "Total friction reports"],
  ["Minutes", "Stated minutes lost; reports without minutes are counted separately"],
  ["Worker-hours", "Hours from completed recorded worker turns only"],
  ["Per worker-hour", "Reports and stated minutes per recorded worker-hour"],
] as const;

export const FRICTION_FIX_COLUMNS = [
  ["Fix", "Landed fix ticket linked to friction reports"],
  ["Landed (UTC)", "Latest landing timestamp"],
  ["Before", "Linked reports, minutes and recorded worker-hours before landing"],
  ["After", "Linked recurrences, minutes and recorded worker-hours after landing"],
  ["Status", "Whether the fix has enough recorded hours to judge"],
] as const;

export type FrictionTable = {
  dayRows: { key: string; cells: string[] }[];
  fixRows: { key: string; cells: string[] }[];
  note: string;
};

function frictionMinutesText(c: InsightsFrictionCounts): string {
  if (c.minutes > 0 && c.unestimated_reports > 0) {
    return `${c.minutes}m (+${c.unestimated_reports} no min)`;
  }
  if (c.minutes > 0) return `${c.minutes}m`;
  if (c.unestimated_reports > 0) return `${c.unestimated_reports} no min`;
  return "0m";
}

function frictionHoursText(hours: number, recording: string): string {
  if (recording === "before") return "before recording";
  if (recording === "partial") return `${hours.toFixed(1)}h (partial)`;
  return `${hours.toFixed(1)}h`;
}

function frictionRateText(c: InsightsFrictionCounts, recording: string): string {
  if (recording !== "complete" || c.reports_per_hour === null) {
    return "—";
  }
  if (c.minutes_per_hour === null) {
    return `${c.reports_per_hour.toFixed(2)}/h`;
  }
  return `${c.reports_per_hour.toFixed(2)}/h, ${c.minutes_per_hour.toFixed(1)}m/h`;
}

function frictionPeriodText(p: InsightsFrictionPeriod): string {
  return `${p.reports} rep, ${frictionMinutesText(p)} / ${frictionHoursText(p.worker_hours, p.recording)}`;
}

function frictionFixStatusText(status: string): string {
  switch (status) {
    case "before_recording":
      return "before recording";
    case "too_early":
      return "too early";
    case "recurred":
      return "recurred";
    case "no_recurrence":
      return "none linked since";
    default:
      return status;
  }
}

/** Daily friction rates and landed-fix comparisons; null when empty. */
export function frictionTable(r: InsightsReport): FrictionTable | null {
  const f = r.friction;
  if (f.days.length === 0 && f.fixes.length === 0) return null;
  const dayRows: { key: string; cells: string[] }[] = [];
  for (const d of f.days) {
    const hours = frictionHoursText(d.worker_hours, d.recording);
    if (d.categories.length === 0) {
      dayRows.push({
        key: `${d.day}/-`,
        cells: [d.day, "—", "0", "0m", hours, frictionRateText(d, d.recording)],
      });
      continue;
    }
    for (const c of d.categories) {
      dayRows.push({
        key: `${d.day}/${c.category}`,
        cells: [
          d.day,
          c.category,
          String(c.reports),
          frictionMinutesText(c),
          hours,
          frictionRateText(c, d.recording),
        ],
      });
    }
  }
  const fixRows = f.fixes.map((fix) => ({
    key: `${fix.board_id}/${fix.ticket}`,
    cells: [
      fix.ticket,
      fix.landed_at.slice(0, 16).replace("T", " "),
      frictionPeriodText(fix.before),
      frictionPeriodText(fix.after),
      frictionFixStatusText(fix.status),
    ],
  }));
  const notes: string[] = [];
  if (f.recorded_since) {
    notes.push(`All-harness turns recorded since ${f.recorded_since.slice(0, 10)}.`);
  }
  if (f.min_worker_hours > 0) {
    notes.push(`Fixes judged after ${f.min_worker_hours}h before and after.`);
  }
  return { dayRows, fixRows, note: notes.join(" ") };
}

export const DECISION_COLUMNS = [
  ["Use", "Call site where the decision model ran"],
  ["Calls", "Total calls in the period"],
  ["In time", "Share of calls that answered before the time limit"],
  ["p95 time", "95th-percentile response time"],
  [
    "Accuracy",
    "Correct share of reviewed answers (shown from 10 reviewed; timeouts and errors excluded)",
  ],
] as const;

export type DecisionRow = {
  key: string;
  small: boolean;
  cells: string[];
};

export type DecisionTable = {
  take: string;
  rows: DecisionRow[];
  note: string;
};

const DECISION_SITE_LABELS: Record<string, string> = {
  finished_triage: "Finished work",
  error_pretriage: "Error alerts",
  notice_attention: "Notice priority",
  permission_classification: "Permission prompts",
  checkin_worker_state: "Long-running check-ins",
};

export function decisionSiteLabel(site: string): string {
  return DECISION_SITE_LABELS[site] ?? site;
}

export function formatLatencyMs(ms: number | null): string {
  if (ms === null || !Number.isFinite(ms) || ms < 0) return "—";
  if (ms < 1000) return `${Math.round(ms)}ms`;
  return `${(ms / 1000).toFixed(1)}s`;
}

const UNKNOWN_DECISION_MODEL = "unknown model";

function isUnknownDecisionModel(model: string): boolean {
  return model === "" || model === UNKNOWN_DECISION_MODEL;
}

/** Per-use decision-model table for the configured model; null when no calls ran. */
export function decisionTable(r: InsightsReport): DecisionTable | null {
  const d = r.decision;
  if (d.calls === 0) return null;
  const minReviewed = d.min_reviewed > 0 ? d.min_reviewed : 10;
  const distinctSiteModels = new Set(
    d.sites.map((s) => s.model).filter((m) => !isUnknownDecisionModel(m)),
  );
  const configured = !isUnknownDecisionModel(d.configured_model) ? d.configured_model : "";
  const headerModel =
    configured || (distinctSiteModels.size === 1 ? [...distinctSiteModels][0] : "");

  const unknownOther = d.other_models.filter((s) => isUnknownDecisionModel(s.model));
  const namedOther = d.other_models.filter((s) => !isUnknownDecisionModel(s.model));
  const seenSites = new Set(d.sites.map((s) => s.call_site));
  const displayed = [
    ...d.sites.flatMap((s) => [s, ...unknownOther.filter((u) => u.call_site === s.call_site)]),
    ...unknownOther.filter((u) => !seenSites.has(u.call_site)),
  ];

  const rows: DecisionRow[] = displayed.map((s) => {
    const unknown = isUnknownDecisionModel(s.model);
    const modelName = unknown ? UNKNOWN_DECISION_MODEL : s.model;
    const label =
      unknown || (modelName !== "" && modelName !== headerModel)
        ? `${decisionSiteLabel(s.call_site)} (${modelName})`
        : decisionSiteLabel(s.call_site);
    const inTime = s.answered_rate !== null ? s.answered_rate * 100 : percent(s.answered, s.calls);
    let accuracy: string;
    if (s.reviewed >= minReviewed && s.accuracy !== null) {
      accuracy = `${Math.round(s.accuracy * 100)}% of ${s.reviewed} reviewed`;
    } else if (s.reviewed > 0) {
      accuracy = `too few reviewed (${s.reviewed})`;
    } else {
      accuracy = "too few reviewed";
    }
    return {
      key: `${s.call_site}/${modelName}`,
      small: s.reviewed < minReviewed,
      cells: [
        label,
        String(s.calls),
        percentText(inTime),
        formatLatencyMs(s.latency_p95_ms),
        accuracy,
      ],
    };
  });

  let take: string;
  if (rows.length === 0 && namedOther.length > 0) {
    take = headerModel
      ? `No calls yet for ${headerModel} in this period.`
      : "No calls for the current model in this period.";
  } else {
    take = headerModel ? `${headerModel} · server-wide` : "server-wide";
  }

  const notes: string[] = [];
  if (namedOther.length > 0) {
    notes.push("Earlier models are kept separate; run kanban insights to compare them.");
  }
  if (displayed.some((s) => s.timeouts > 0 || s.errors > 0)) {
    notes.push("Timeouts and errors are excluded from accuracy.");
  }
  return { take, rows, note: notes.join(" ") };
}
