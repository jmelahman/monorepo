// Pure derivations behind the Insights page: the four headline numbers and
// the data of its five charts. Mirrors native/linux/src/ui/insights/view_model.rs;
// both are tested against native/linux/tests/fixtures/insights-redesign.json so
// ordering, colors, rounding and legend text stay identical.
import type {
  InsightsHarnessChurnBucket,
  InsightsHarnessQualityRow,
  InsightsReport,
  InsightsVersionControlRow,
} from "@/api/insights";

const MIXED = "Mixed";
const UNKNOWN = "Unknown";
export const PALETTE = ["#5b8def", "#f2a541", "#3fb68b", "#c774e8", "#e5646e", "#46b8d0"];
export const MIXED_COLOR = "#8a8a93";
export const UNKNOWN_COLOR = "#4a4a52";
const REVIEW_COLORS: Record<string, string> = {
  LGTM: "#3fb68b",
  "Changes needed": "#f2a541",
  "Timed out": "#c774e8",
  Error: "#e5646e",
};
/** Below this width KPIs wrap and charts stack in reading order. */
const NARROW_WIDTH = 900;

const WEEK_SECONDS = 168 * 3600;
/** Rates and medians with fewer samples than this stay neutral. */
const MIN_TONED_SAMPLE = 10;

export type Tone = "neutral" | "good" | "bad";

export function toneStatus(tone: Tone): string {
  return tone === "good" ? "on target" : tone === "bad" ? "check" : "";
}

export type Kpi = { label: string; value: string; caption: string; tone: Tone };

/** Humanizes seconds: `45s`, `12m`, `2h 15m`, `1d 3h`. */
function formatHumanDuration(seconds: number): string {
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

function countWord(n: number, singular: string, plural: string): string {
  return `${n} ${n === 1 ? singular : plural}`;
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
      caption: `median · ${countWord(t.doing_to_done_tickets, "ticket", "tickets")}`,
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
    text: `${seconds == null ? "—" : formatHumanDuration(seconds)} · ${countWord(n, "ticket", "tickets")}`,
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
  stale: boolean;
};

/** Readings older than this are marked with their age instead of "now". */
const STALE_AFTER_SECONDS = 30 * 60;

export function quotaNote(rows: Quota[]): string {
  return rows.some((q) => q.stale)
    ? "machine-wide · old readings marked · tick = week elapsed"
    : "machine-wide · tick = week elapsed";
}

function unixSeconds(ts?: string | null): number | undefined {
  if (!ts) return undefined;
  const ms = Date.parse(ts);
  return Number.isNaN(ms) ? undefined : Math.floor(ms / 1000);
}

function formatAgo(seconds: number): string {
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

/** Nothing finished, reviewed, landed or reported: show one message. */
export function reportIsEmpty(r: InsightsReport): boolean {
  return (
    r.throughput.done_tickets === 0 &&
    r.efficiency.landed_tickets === 0 &&
    r.quality_loop.auto_review_rounds === 0 &&
    quota(r).length === 0 &&
    harnessQualityRows(r).length === 0 &&
    versionControlRows(r).length === 0
  );
}

/** Color for each harness, shared by the donut and the stacked columns. */
export function harnessColors(r: InsightsReport): Map<string, string> {
  return new Map(harnessDonut(r).slices.map((s) => [s.id, s.color]));
}

type HarnessQualityBucket = {
  tickets: number;
  review_churn: number;
  churned_tickets: number;
  first_pass_tickets: number;
  first_pass_rate: number | null;
  text: string;
};

export type HarnessQualityRow = {
  id: string;
  harness: string;
  model: string;
  label: string;
  depth: number;
  small_sample: boolean;
  landed: number;
  abandoned: number;
  reopened: number;
  review_churn: number;
  churned: number;
  first_pass_count: number;
  first_pass_rate: number | null;
  first_pass_text: string;
  post_land_defects: number | null;
  time_to_land_seconds: number | null;
  time_to_land_n: number;
  time_to_land_text: string;
  active_seconds: number | null;
  active_n: number;
  active_text: string;
  tokens_per_landed_ticket: number | null;
  token_tickets: number;
  token_coverage: number | null;
  tokens_text: string;
  median_diff_lines: number | null;
  median_diff_files: number | null;
  diff_size_tickets: number;
  size_text: string;
  churn_by_size: {
    small: HarnessQualityBucket;
    medium: HarnessQualityBucket;
    large: HarnessQualityBucket;
  };
  churn_by_size_text: string;
};

function formatTokenCount(n: number): string {
  if (!Number.isFinite(n) || n < 0) return "—";
  if (n >= 1_000_000) {
    const scaled = Math.round(n / 10_000);
    return `${Math.floor(scaled / 100)}.${String(scaled % 100).padStart(2, "0")}M`;
  }
  if (n >= 1000) {
    const scaled = Math.round(n / 100);
    return `${Math.floor(scaled / 10)}.${scaled % 10}K`;
  }
  return String(Math.round(n));
}

function qualityBucket(raw: InsightsHarnessChurnBucket): HarnessQualityBucket {
  const tickets = raw.tickets;
  const firstPass = raw.first_pass_tickets;
  return {
    tickets,
    review_churn: raw.review_churn,
    churned_tickets: raw.churned_tickets,
    first_pass_tickets: firstPass,
    first_pass_rate: tickets > 0 ? firstPass / tickets : null,
    text: `${countWord(tickets, "ticket", "tickets")}, ${countWord(raw.review_churn, "send-back", "send-backs")}`,
  };
}

function qualityRow(
  raw: InsightsHarnessQualityRow,
  observedModel: string,
  depth: number,
): HarnessQualityRow {
  const harness = raw.harness;
  const model = depth === 0 ? "" : observedModel;
  const harnessLabel =
    harness === MIXED || harness === UNKNOWN ? harness : harnessShortLabel(harness, harness);
  const label = depth === 0 ? harnessLabel : model;
  const landed = raw.landed_tickets;
  const firstPass = raw.first_pass_tickets;
  const firstPassRate = landed > 0 ? firstPass / landed : null;
  const firstPassText = landed > 0 ? `${Math.round((100 * firstPass) / landed)}%` : "—";
  const durationText = (seconds: number | null | undefined) =>
    seconds == null ? "—" : formatHumanDuration(seconds);
  const timeSeconds = raw.median_time_to_land_seconds ?? null;
  const activeSeconds = raw.median_active_seconds ?? null;
  const tokensPer = raw.tokens_per_landed_ticket ?? null;
  const tokensText = tokensPer == null ? "—" : formatTokenCount(tokensPer);
  const lines = raw.median_diff_lines ?? null;
  const files = raw.median_diff_files ?? null;
  const roundedLines = lines == null ? 0 : Math.round(lines);
  const roundedFiles = Math.round(files ?? 0);
  const sizeText =
    lines == null
      ? "—"
      : `${countWord(roundedLines, "line", "lines")} / ${countWord(roundedFiles, "file", "files")}`;
  const small = qualityBucket(raw.churn_by_size.small);
  const medium = qualityBucket(raw.churn_by_size.medium);
  const large = qualityBucket(raw.churn_by_size.large);
  const sizeParts = (
    [
      ["S", small],
      ["M", medium],
      ["L", large],
    ] as const
  )
    .filter(([, b]) => b.tickets > 0 || b.review_churn > 0)
    .map(([name, b]) => `${name} ${b.text}`);
  const churnBySizeText = sizeParts.length > 0 ? sizeParts.join(" · ") : "—";
  return {
    id: depth === 0 ? harness : `${harness}/${model}`,
    harness,
    model,
    label,
    depth,
    small_sample: raw.small_sample,
    landed,
    abandoned: raw.abandoned_tickets,
    reopened: raw.reopened_tickets,
    review_churn: raw.review_churn,
    churned: raw.churned_tickets,
    first_pass_count: firstPass,
    first_pass_rate: firstPassRate,
    first_pass_text: firstPassText,
    post_land_defects: raw.post_land_defects,
    time_to_land_seconds: timeSeconds,
    time_to_land_n: raw.time_to_land_tickets,
    time_to_land_text: durationText(timeSeconds),
    active_seconds: activeSeconds,
    active_n: raw.active_time_tickets,
    active_text: durationText(activeSeconds),
    tokens_per_landed_ticket: tokensPer,
    token_tickets: raw.token_tickets,
    token_coverage: raw.token_coverage ?? null,
    tokens_text: tokensText,
    median_diff_lines: lines,
    median_diff_files: files,
    diff_size_tickets: raw.diff_size_tickets,
    size_text: sizeText,
    churn_by_size: { small, medium, large },
    churn_by_size_text: churnBySizeText,
  };
}

function qualityRowIsZero(raw: InsightsHarnessQualityRow): boolean {
  const b = raw.churn_by_size;
  return (
    raw.landed_tickets === 0 &&
    raw.abandoned_tickets === 0 &&
    raw.reopened_tickets === 0 &&
    raw.review_churn === 0 &&
    raw.churned_tickets === 0 &&
    raw.first_pass_tickets === 0 &&
    raw.post_land_defects == null &&
    raw.time_to_land_tickets === 0 &&
    raw.median_time_to_land_seconds == null &&
    raw.active_time_tickets === 0 &&
    raw.median_active_seconds == null &&
    raw.token_tickets === 0 &&
    raw.tokens_per_landed_ticket == null &&
    raw.diff_size_tickets === 0 &&
    raw.median_diff_lines == null &&
    [b.small, b.medium, b.large].every(
      (x) => x.tickets === 0 && x.review_churn === 0 && x.churned_tickets === 0,
    )
  );
}

/** Per-harness rows with nested known-model rows, in server order. */
export function harnessQualityRows(r: InsightsReport): HarnessQualityRow[] {
  const rows: HarnessQualityRow[] = [];
  for (const h of r.harness_quality.harnesses) {
    if (qualityRowIsZero(h)) continue;
    rows.push(qualityRow(h, "", 0));
    for (const m of h.models ?? []) {
      if (qualityRowIsZero(m)) continue;
      rows.push(qualityRow(m, m.observed_model || "Unknown", 1));
    }
  }
  return rows;
}

/** Churn cell text with its units spelled out. */
export function qualityChurnText(row: HarnessQualityRow): string {
  return `${countWord(row.review_churn, "send-back", "send-backs")} · ${countWord(row.churned, "ticket", "tickets")}`;
}

export type HarnessQualitySortKey =
  | "label"
  | "landed"
  | "abandoned"
  | "churn"
  | "first_pass"
  | "time"
  | "active"
  | "size"
  | "size_churn"
  | "tokens"
  | "defects";

export type SortDir = "asc" | "desc";

type QualitySortValue = string | number | [number, number] | null;

function compareQualitySortValues(
  a: string | number | [number, number],
  b: string | number | [number, number],
): number {
  if (Array.isArray(a) && Array.isArray(b)) {
    return a[0] !== b[0] ? a[0] - b[0] : a[1] - b[1];
  }
  if (typeof a === "number" && typeof b === "number") return a - b;
  return String(a).localeCompare(String(b));
}

function qualitySortValue(row: HarnessQualityRow, key: HarnessQualitySortKey): QualitySortValue {
  switch (key) {
    case "label":
      return row.label.toLowerCase();
    case "landed":
      return row.landed;
    case "abandoned":
      return [row.abandoned, row.reopened];
    case "churn":
      return [row.review_churn, row.churned];
    case "first_pass":
      return row.first_pass_rate;
    case "time":
      return row.time_to_land_seconds;
    case "active":
      return row.active_seconds;
    case "size":
      return row.median_diff_lines;
    case "size_churn":
      return [
        row.churn_by_size.small.review_churn +
          row.churn_by_size.medium.review_churn +
          row.churn_by_size.large.review_churn,
        row.churn_by_size.small.tickets +
          row.churn_by_size.medium.tickets +
          row.churn_by_size.large.tickets,
      ];
    case "tokens":
      return row.tokens_per_landed_ticket;
    case "defects":
      return row.post_land_defects;
  }
}

/**
 * Sorts comparison rows by one metric. Unknown values (dash) always sink to
 * the end in both directions, so a missing sample never tops a "worst" sort.
 */
function compareQualityRows(
  a: HarnessQualityRow,
  b: HarnessQualityRow,
  key: HarnessQualitySortKey,
  dir: SortDir,
): number {
  const av = qualitySortValue(a, key);
  const bv = qualitySortValue(b, key);
  if (av == null || bv == null) {
    if (av == null && bv == null) return 0;
    return av == null ? 1 : -1;
  }
  const order = compareQualitySortValues(av, bv);
  return dir === "asc" ? order : -order;
}

/**
 * Sorts parent harness rows by one metric while keeping each harness's
 * nested model rows adjacent; models sort among themselves by the same
 * metric. Unknown values (dash) always sink to the end in both directions.
 */
export function sortHarnessQualityRows(
  rows: HarnessQualityRow[],
  key: HarnessQualitySortKey,
  dir: SortDir,
): HarnessQualityRow[] {
  const groups: HarnessQualityRow[][] = [];
  for (const row of rows) {
    if (row.depth === 0 || groups.length === 0) {
      groups.push([row]);
    } else {
      groups[groups.length - 1]!.push(row);
    }
  }
  for (const group of groups) {
    const [parent, ...models] = group;
    models.sort((a, b) => compareQualityRows(a, b, key, dir));
    group.splice(0, group.length, parent!, ...models);
  }
  groups.sort((a, b) => compareQualityRows(a[0]!, b[0]!, key, dir));
  return groups.flat();
}

export type VersionControlRow = {
  id: string;
  harness: string;
  model: string;
  label: string;
  depth: number;
  small_sample: boolean;
  landed_tickets: number;
  commits: number;
  files: number;
  lines_added: number;
  lines_removed: number;
  test_lines_added: number;
  test_lines_removed: number;
  non_test_lines_added: number;
  non_test_lines_removed: number;
  lines_text: string;
  rework_rate: number | null;
  rework_text: string;
  follow_up_tickets: number;
  follow_up_rate: number | null;
  follow_up_text: string;
  change_size_tickets: number;
  median_change_lines: number | null;
  median_change_files: number | null;
  size_text: string;
};

function versionControlRow(
  raw: InsightsVersionControlRow,
  observedModel: string,
  depth: number,
): VersionControlRow {
  const harness = raw.harness;
  const model = depth === 0 ? "" : observedModel;
  const harnessLabel =
    harness === MIXED || harness === UNKNOWN ? harness : harnessShortLabel(harness, harness);
  const label = depth === 0 ? harnessLabel : model;
  const added = raw.lines_added;
  const removed = raw.lines_removed;
  const testAdded = raw.test_lines_added;
  const testRemoved = raw.test_lines_removed;
  const rate = raw.rework_rate ?? null;
  const reworkText =
    rate == null
      ? "—"
      : `${Math.round(rate * 100)}% · ${raw.reworked_lines}/${raw.rework_added_lines}`;
  const followRate = raw.follow_up_fix_rate ?? null;
  const followText =
    followRate == null
      ? "—"
      : `${Math.round(followRate * 100)}% · ${raw.follow_up_fix_tickets}/${raw.landed_tickets}`;
  const lines = raw.median_change_lines ?? null;
  const files = raw.median_change_files ?? null;
  const roundedLines = lines == null ? 0 : Math.round(lines);
  const roundedFiles = Math.round(files ?? 0);
  const sizeText =
    lines == null
      ? "—"
      : `${countWord(roundedLines, "line", "lines")} / ${countWord(roundedFiles, "file", "files")} · ${countWord(raw.change_size_tickets, "ticket", "tickets")}`;
  return {
    id: depth === 0 ? harness : `${harness}/${model}`,
    harness,
    model,
    label,
    depth,
    small_sample: raw.small_sample,
    landed_tickets: raw.landed_tickets,
    commits: raw.landed_commits,
    files: raw.files_touched,
    lines_added: added,
    lines_removed: removed,
    test_lines_added: testAdded,
    test_lines_removed: testRemoved,
    non_test_lines_added: raw.non_test_lines_added,
    non_test_lines_removed: raw.non_test_lines_removed,
    lines_text: `+${added}/-${removed} · non-test +${raw.non_test_lines_added}/-${raw.non_test_lines_removed} · test +${testAdded}/-${testRemoved}`,
    rework_rate: rate,
    rework_text: reworkText,
    follow_up_tickets: raw.follow_up_fix_tickets,
    follow_up_rate: followRate,
    follow_up_text: followText,
    change_size_tickets: raw.change_size_tickets,
    median_change_lines: lines,
    median_change_files: files,
    size_text: sizeText,
  };
}

function versionControlRowIsZero(raw: InsightsVersionControlRow): boolean {
  return (
    raw.landed_commits === 0 &&
    raw.landed_tickets === 0 &&
    raw.files_touched === 0 &&
    raw.lines_added === 0 &&
    raw.lines_removed === 0 &&
    raw.reworked_lines === 0 &&
    raw.follow_up_fix_tickets === 0 &&
    raw.change_size_tickets === 0
  );
}

/** Per-harness version-control rows with nested observed-model rows, in server order. */
export function versionControlRows(r: InsightsReport): VersionControlRow[] {
  const rows: VersionControlRow[] = [];
  for (const h of r.version_control.harnesses) {
    if (versionControlRowIsZero(h)) continue;
    rows.push(versionControlRow(h, "", 0));
    for (const m of h.models ?? []) {
      if (versionControlRowIsZero(m)) continue;
      rows.push(versionControlRow(m, m.observed_model || "Unknown", 1));
    }
  }
  return rows;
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
