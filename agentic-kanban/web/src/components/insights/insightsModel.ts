// Pure derivations behind the Insights page: the four headline numbers and
// the data of its five charts. Mirrors native/linux/src/ui/insights/view_model.rs;
// both are tested against native/linux/tests/fixtures/insights-redesign.json so
// ordering, colors, rounding and legend text stay identical.
import type { InsightsReport } from "@/api/insights";

export const MIXED = "Mixed";
export const UNKNOWN = "Unknown";
export const PALETTE = ["#5b8def", "#f2a541", "#3fb68b", "#c774e8", "#e5646e", "#46b8d0"];
export const MIXED_COLOR = "#8a8a93";
export const UNKNOWN_COLOR = "#4a4a52";
export const REVIEW_COLORS: Record<string, string> = {
  LGTM: "#3fb68b",
  "Changes needed": "#f2a541",
  "Timed out": "#c774e8",
  Error: "#e5646e",
};
/** Below this width KPIs wrap and charts stack in reading order. */
export const NARROW_WIDTH = 900;

const WEEK_SECONDS = 168 * 3600;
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

function percent(n: number, d: number): number | undefined {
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
  const cycle = t.median_doing_to_done_seconds ?? undefined;
  let cycleTone: Tone = "neutral";
  if (cycle !== undefined && t.doing_to_done_tickets >= MIN_TONED_SAMPLE) {
    if (cycle <= 1800) cycleTone = "good";
    else if (cycle > 3600) cycleTone = "bad";
  }
  const lgtm = percent(e.first_pass_lgtm_tickets, e.landed_tickets);
  let lgtmTone: Tone = "neutral";
  if (lgtm !== undefined && e.landed_tickets >= MIN_TONED_SAMPLE) {
    if (lgtm >= 70) lgtmTone = "good";
    else if (lgtm < 50) lgtmTone = "bad";
  }
  const timeouts = percent(e.timeout_tickets, e.landed_tickets);
  return [
    { label: "Done", value: String(t.done_tickets), caption: "tickets", tone: "neutral" },
    {
      label: "Doing → Done",
      value: cycle === undefined ? "—" : formatHumanDuration(cycle),
      caption: `median · n=${t.doing_to_done_tickets}`,
      tone: cycleTone,
    },
    {
      label: "First-pass LGTM",
      value: percentText(lgtm),
      caption: `${e.first_pass_lgtm_tickets}/${e.landed_tickets} landed`,
      tone: lgtmTone,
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

export type Slice = { id: string; label: string; count: number; legend: string; color: string };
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

export type DailyColumn = {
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

export type Stage = { label: string; seconds: number | null; text: string };

/** Independent stage medians; each has its own landed sample. */
export function stages(r: InsightsReport): Stage[] {
  const e = r.efficiency;
  return (
    [
      ["Doing → Review", e.median_doing_to_review_seconds, e.doing_to_review_tickets],
      ["Review → Done", e.median_review_to_done_seconds, e.review_to_done_tickets],
    ] as const
  ).map(([label, seconds, n]) => ({
    label,
    seconds: seconds ?? null,
    text: `${seconds == null ? "—" : formatHumanDuration(seconds)} · n=${n}`,
  }));
}

export type Review = {
  caption: string;
  segments: { label: string; count: number; text: string; color: string }[];
};

/**
 * Auto-review round outcomes as one 100% bar, timeouts apart from other
 * errors, leaving out outcomes with no rounds; null without rounds.
 */
export function review(r: InsightsReport): Review | null {
  const q = r.quality_loop;
  if (q.auto_review_rounds <= 0) return null;
  return {
    caption: `${q.auto_review_rounds} rounds`,
    segments: (
      [
        ["LGTM", q.auto_review_lgtm],
        ["Changes needed", q.auto_review_changes_needed],
        ["Timed out", q.auto_review_timeouts],
        ["Error", Math.max(0, q.auto_review_errors - q.auto_review_timeouts)],
      ] as const
    )
      .filter(([, count]) => count > 0)
      .map(([label, count]) => ({
        label,
        count,
        text: `${label} ${count} · ${percentText(percent(count, q.auto_review_rounds))}`,
        color: REVIEW_COLORS[label] ?? "",
      })),
  };
}

export type Quota = {
  label: string;
  used: number;
  elapsed: number | null;
  text: string;
  ahead: boolean;
};

function unixSeconds(ts?: string | null): number | undefined {
  if (!ts) return undefined;
  const ms = Date.parse(ts);
  return Number.isNaN(ms) ? undefined : Math.floor(ms / 1000);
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
    if (!valid) {
      return [{ label, used, elapsed: null, text: `${usedText} · pace unavailable`, ahead: false }];
    }
    const elapsed = 100 * (1 - remaining / WEEK_SECONDS);
    const diff = used - elapsed;
    const pp = Math.round(diff);
    const sign = pp < 0 ? "−" : "+";
    const hours = Math.round((WEEK_SECONDS - remaining) / 3600);
    return [
      {
        label,
        used,
        elapsed,
        text: `${usedText} · ~${Math.round(elapsed)}% elapsed (${hours}h) · ${sign}${Math.abs(pp)} pp`,
        ahead: diff > 10,
      },
    ];
  });
}

/** KPI and chart columns for a width in CSS px. */
export function layoutColumns(width: number): { kpi: number; chart: number } {
  return width >= NARROW_WIDTH ? { kpi: 4, chart: 2 } : { kpi: 2, chart: 1 };
}

/** Nothing finished, reviewed, landed or reported: show one message. */
export function reportIsEmpty(r: InsightsReport): boolean {
  return (
    r.throughput.done_tickets === 0 &&
    r.efficiency.landed_tickets === 0 &&
    r.quality_loop.auto_review_rounds === 0 &&
    quota(r).length === 0
  );
}

/** Color for each harness, shared by the donut and the stacked columns. */
export function harnessColors(r: InsightsReport): Map<string, string> {
  return new Map(harnessDonut(r).slices.map((s) => [s.id, s.color]));
}
