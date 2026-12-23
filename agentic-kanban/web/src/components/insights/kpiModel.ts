// Pure derivations behind the top of the Insights page: the five KPI cards and
// the four sections under them. The server judges the KPIs; nothing here may
// claim more than its verdicts or the figures say.
import type { InsightsKpi, InsightsReport, InsightsTimeSummary } from "@/api/insights";
import { dollars } from "../studio/ticketUsage";
import {
  countWord,
  formatAgo,
  formatHumanDuration,
  harnessShortLabel,
  modelLabel,
  percent,
  unixSeconds,
  WEEK_SECONDS,
} from "./insightsModel";

/** Figures from fewer tickets than this are drawn hollow. */
const FEW = 10;
/** Models with fewer reviewed tickets than this are left out. */
const MIN_REVIEWED = 5;

export const VERDICTS = {
  better: "Better",
  worse: "Worse",
  steady: "Steady",
  too_early: "Too early to tell",
} as const;

export const ARROWS = { up: "↑", down: "↓", flat: "→", "": "" } as const;

type Kind = InsightsKpi["kind"];

const oneDecimal = (n: number) => String(n >= 10 ? Math.round(n) : Math.round(n * 10) / 10);

export function kpiValue(kind: Kind, value: number): string {
  switch (kind) {
    case "usd":
      return dollars(value);
    case "seconds":
      return formatHumanDuration(value);
    case "rate":
      return `${Math.round(100 * value)}%`;
    case "minutes_per_hour":
      return `${oneDecimal(value)}m`;
    case "minutes":
      return value < 60 ? `${Math.round(value)}m` : `${oneDecimal(value / 60)}h`;
  }
}

/** The big number. A rate over a handful of tickets is given as the count. */
export function kpiNumber(k: InsightsKpi): string {
  if (k.value === null) return "–";
  if (k.kind === "rate" && k.hits !== null && k.sample < k.sample_needed) {
    return `${k.hits} of ${k.sample}`;
  }
  return kpiValue(k.kind, k.value);
}

/** A target is per hour worked; a card that has only a sum can't show it. */
export function kpiTarget(k: InsightsKpi): number | null {
  return k.kind === "minutes" ? null : k.target;
}

/** The line under the verdict: the earlier value, and how the target stands. */
export function kpiWas(k: InsightsKpi, compared: boolean): string {
  const parts: string[] = [];
  if (compared && k.previous !== null && k.previous_sample >= k.sample_needed) {
    // The sum of minutes has no earlier rate beside it.
    if (k.kind !== "minutes") parts.push(`Was ${kpiValue(k.kind, k.previous)}`);
  }
  if (k.target === null) parts.push(parts.length ? "no target yet" : "No target yet");
  else if (k.target_met !== null) {
    const met = k.target_met ? "target met" : "target not met";
    parts.push(parts.length ? met : `T${met.slice(1)}`);
  }
  return parts.join(" · ");
}

export function kpiWhy(k: InsightsKpi): string {
  return [k.reason, k.coverage.note].filter(Boolean).join(" ");
}

export type SparkPoint = { day: string; value: number | null; text: string };
export type Spark = { points: SparkPoint[]; max: number; target: number | null };

/** "2026-12-20T00:00:00Z" as "20 Dec". */
export function dayText(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleDateString("en-GB", { day: "numeric", month: "short", timeZone: "UTC" });
}

export function kpiSpark(k: InsightsKpi): Spark | null {
  const values = k.points.flatMap((p) => (p.value === null ? [] : [p.value]));
  if (values.length === 0) return null;
  // The points are always per hour worked, also where the value is a sum.
  const kind = k.kind === "minutes" ? "minutes_per_hour" : k.kind;
  const unit = kind === "minutes_per_hour" ? "work hour" : "ticket";
  const target = kpiTarget(k);
  const top = Math.max(...values, target ?? 0);
  return {
    points: k.points.map((p) => {
      const n = Math.round(p.sample);
      const day = dayText(p.start);
      const from = countWord(n, unit, `${unit}s`);
      return {
        day,
        value: p.value,
        text:
          p.value === null
            ? `${day}: too little to show`
            : `${day}: ${kpiValue(kind, p.value)} from ${from}`,
      };
    }),
    max: k.id === "first_pass" ? 1 : top > 0 ? top * 1.25 : 1,
    target,
  };
}

/** A line of the summary, cut where its figures and lead-ins are bold. */
export function boldParts(line: string): { text: string; bold: boolean }[] {
  return line
    .split(/(^(?:In the way|Too early to tell):|\d+%?(?= done| right the first time))/)
    .filter(Boolean)
    .map((text) => ({
      text,
      bold: /^(?:\d+%?|(?:In the way|Too early to tell):)$/.test(text),
    }));
}

export function periodText(hours: number): string {
  return hours % 24 === 0 && hours > 24 ? `${hours / 24} days` : `${hours} hours`;
}

export function comparedText(r: InsightsReport): string {
  const p = r.kpis?.period;
  if (!p) return "";
  if (p.compared) return `compared with the ${periodText(r.window.hours)} before`;
  return p.previous_done_tickets > 0
    ? "no full earlier period yet"
    : "nothing earlier to compare with";
}

// --- Where a ticket's time goes ---

export const TIME_PARTS = [
  ["working_seconds", "Working", "#5b8def"],
  ["review_seconds", "Waiting for review", "#c774e8"],
  ["queued_seconds", "Waiting in the job queue", "#f2a541"],
  ["job_seconds", "Job running", "#3fb68b"],
  ["waiting_seconds", "Waiting for you", "#e5646e"],
  ["unknown_seconds", "Not recorded", null],
] as const;

const WAITS = [
  ["review_seconds", "for review"],
  ["queued_seconds", "in the job queue"],
  ["waiting_seconds", "for you"],
] as const;

export type TimeRow = {
  label: string;
  segments: { name: string; color: string | null; percent: number }[];
};
export type TimeUse = { take: string; rows: TimeRow[]; fine: string };

export function timeUse(r: InsightsReport): TimeUse | null {
  const { all, previous } = r.time;
  if (all.tickets === 0 || all.total_seconds === 0) return null;
  const compared = (r.kpis?.period.compared ?? false) && previous.total_seconds > 0;
  const share = (s: InsightsTimeSummary, part: keyof InsightsTimeSummary["parts"]) =>
    percent(s.parts[part], s.total_seconds) ?? 0;
  const row = (label: string, s: InsightsTimeSummary): TimeRow => ({
    label,
    segments: TIME_PARTS.map(([part, name, color]) => ({ name, color, percent: share(s, part) })),
  });

  const waits = WAITS.map(([part, name]) => ({
    name,
    now: share(all, part),
    before: share(previous, part),
  })).sort((a, b) => b.now - a.now);
  const biggest = waits[0];
  const take =
    biggest && biggest.now >= 1
      ? [`The biggest recorded wait is ${biggest.name}.`]
      : ["No waiting was recorded."];
  // With few tickets, or less of the time recorded in one period, a part grows
  // on paper without anybody waiting longer.
  const shift = Math.abs(share(all, "unknown_seconds") - share(previous, "unknown_seconds"));
  const grew = waits
    .filter((w) => w.now - w.before >= Math.max(10, shift))
    .sort((a, b) => b.now - b.before - (a.now - a.before))[0];
  if (compared && all.tickets >= FEW && previous.tickets >= FEW && grew) {
    const from = grew.before < 1 ? "nothing" : `${Math.round(grew.before)}%`;
    take.push(`Waiting ${grew.name} grew from ${from} to ${Math.round(grew.now)}%.`);
  }

  const span = periodText(r.window.hours);
  const unknown = share(all, "unknown_seconds");
  const fine: string[] = [];
  if (all.tickets < FEW) fine.push(`From ${countWord(all.tickets, "ticket", "tickets")}.`);
  if (unknown >= 10) {
    const part =
      unknown >= 50 ? "More than half" : unknown >= 45 ? "Nearly half" : `${Math.round(unknown)}%`;
    fine.push(`${part} of the time isn't recorded, so the other parts are at least this large.`);
  }
  if (!compared) fine.push("The earlier period appears here once there is a full one.");
  return {
    take: take.join(" "),
    rows: [row(`Last ${span}`, all), ...(compared ? [row(`${span} before`, previous)] : [])],
    fine: fine.join(" "),
  };
}

// --- Models compared ---

/** One dot: where it sits, what it says and how many tickets it stands on. */
export type Dot = { at: number; text: string; tickets: number; few: boolean };
export type ModelRow = {
  model: string;
  reviewed: number;
  firstPass: Dot;
  time: Dot | null;
  cost: Dot | null;
};
export type Models = { take: string; rows: ModelRow[]; board: string; fine: string };

type Placed = { value: number; text: string; tickets: number };

export function models(r: InsightsReport): Models | null {
  const known = r.quality.models.filter(
    (m) => m.attribution === "observed" || m.attribution === "requested",
  );
  const shown = known
    .filter((m) => m.reviewed_tickets >= MIN_REVIEWED)
    .sort((a, b) => b.reviewed_tickets - a.reviewed_tickets);
  if (shown.length === 0) return null;

  // A median can't be put together from several boards' medians, so the times
  // are those of the board with the most small tickets, and the page names it.
  const small = r.time.groups.filter((g) => g.size === "S" && g.median_seconds !== null);
  const perBoard = new Map<number, number>();
  for (const g of small) perBoard.set(g.board_id, (perBoard.get(g.board_id) ?? 0) + g.tickets);
  const board = [...perBoard].sort((a, b) => b[1] - a[1])[0]?.[0];

  const names = new Set(shown.map((m) => m.model));
  const times = new Map<string, Placed>();
  for (const g of small) {
    if (g.board_id !== board || !names.has(g.model)) continue;
    const value = g.median_seconds ?? 0;
    times.set(g.model, { value, text: formatHumanDuration(value), tickets: g.tickets });
  }
  const costs = new Map<string, Placed>();
  for (const g of r.cost.groups) {
    if (g.size !== "S" || g.median_usd === null || !names.has(g.model)) continue;
    costs.set(g.model, {
      value: g.median_usd,
      text: dollars(g.median_usd),
      tickets: g.priced_tickets,
    });
  }
  const dot = (p: Placed | undefined, all: Map<string, Placed>): Dot | null => {
    if (!p) return null;
    const top = Math.max(...[...all.values()].map((o) => o.value));
    return {
      at: top > 0 ? (100 * p.value) / top : 0,
      text: p.text,
      tickets: p.tickets,
      few: p.tickets < FEW,
    };
  };
  const rows = shown.map((m): ModelRow => {
    const rate = percent(m.first_pass_tickets, m.reviewed_tickets) ?? 0;
    return {
      model: modelLabel(m),
      reviewed: m.reviewed_tickets,
      firstPass: {
        at: rate,
        text: `${Math.round(rate)}%`,
        tickets: m.reviewed_tickets,
        few: m.reviewed_tickets < FEW,
      },
      time: dot(times.get(m.model), times),
      cost: dot(costs.get(m.model), costs),
    };
  });
  const fine: string[] = [];
  if (rows.some((m) => [m.firstPass, m.time, m.cost].some((d) => d?.few))) {
    fine.push("Hollow dot: fewer than 10 tickets, so don't rely on it.");
  }
  const left = known.length - shown.length;
  if (left > 0) {
    fine.push(
      `Left out: ${countWord(left, "model", "models")} with fewer than ${MIN_REVIEWED} reviewed tickets.`,
    );
  }
  if (costs.size > 0) fine.push("Costs are at list prices, which is not what you pay.");
  return {
    take: modelsTake(rows),
    rows,
    board: perBoard.size > 1 ? (small.find((g) => g.board_id === board)?.board ?? "") : "",
    fine: fine.join(" "),
  };
}

function modelsTake(rows: ModelRow[]): string {
  if (rows.length === 1) return "Only one model has enough reviewed tickets.";
  const ranked = [...rows].sort((a, b) => b.firstPass.at - a.firstPass.at);
  const [best, second] = ranked;
  if (!best || !second) return "";
  const lead = best.firstPass.at - second.firstPass.at;
  if (lead < 10) return "No clear winner: the best two are close at right the first time.";
  if (best.firstPass.few) {
    return `No clear winner yet: ${best.model} is right the first time more often, but on few tickets.`;
  }
  return second.firstPass.few || ranked.some((m) => m.firstPass.few)
    ? `${best.model} is right the first time most often so far, but some models have few tickets.`
    : `${best.model} is right the first time most often.`;
}

// --- What got in the way ---

const CAUSES: Record<string, [name: string, phrase: string]> = {
  environment: ["Machine and setup", "machine setup"],
  tooling: ["Tools", "tools"],
  flaky: ["Random test failures", "random test failures"],
  tests: ["Other test trouble", "other test trouble"],
  spec: ["Unclear tickets", "unclear tickets"],
  permissions: ["Permissions", "permissions"],
  review: ["Reviews", "reviews"],
  other: ["Other causes", "other causes"],
};

export type Cause = { name: string; text: string; width: number };
export type FixRow = { key: string; stopped: boolean; title: string; counts: string };
export type InTheWay = {
  take: string;
  causes: Cause[];
  causesFine: string;
  fixes: FixRow[];
  fixesFine: string;
};

const TOP_CAUSES = 5;
const TOP_FIXES = 3;

function lostText(minutes: number): string {
  return formatHumanDuration(minutes * 60);
}

const units = (minutes: number): [string, string] =>
  minutes >= 120 ? ["hour", "hours"] : ["minute", "minutes"];

const capital = (s: string) => s.slice(0, 1).toUpperCase() + s.slice(1);

export function inTheWay(r: InsightsReport): InTheWay | null {
  const f = r.friction;
  const byCause = new Map<string, number>();
  let reports = 0;
  let untimed = 0;
  let total = 0;
  for (const d of f.days) {
    reports += d.reports;
    untimed += d.unestimated_reports;
    total += d.minutes;
    for (const c of d.categories) {
      byCause.set(c.category, (byCause.get(c.category) ?? 0) + c.minutes);
    }
  }
  if (reports === 0 && f.fixes.length === 0) return null;
  const ranked = [...byCause].filter(([, m]) => m > 0).sort((a, b) => b[1] - a[1]);
  const most = ranked[0]?.[1] ?? 0;
  const phrase = (id: string) => CAUSES[id]?.[1] ?? id;

  let take = "";
  if (total > 0) {
    const top = ranked.slice(0, ranked.length > 2 ? 2 : 1);
    const lost = top.reduce((sum, [, m]) => sum + m, 0);
    const names = capital(top.map(([id]) => phrase(id)).join(" and "));
    const [part, whole] = total >= 120 ? [lost / 60, total / 60] : [lost, total];
    const share = Math.round(part) < Math.round(whole) ? Math.round(part) : "nearly all";
    const of = `${lost === total ? "all" : share} of the ${countWord(Math.round(whole), ...units(total))}`;
    take = `${names} cost the most: ${of} reported lost.`;
  } else if (reports > 0) {
    take = "No report said how much time was lost.";
  } else {
    take = "Nothing reported in this period.";
  }

  const stopped = f.fixes.filter((x) => x.after.reports === 0);
  const again = f.fixes.filter((x) => x.after.reports > 0);
  const byReports = (a: (typeof stopped)[0], b: (typeof stopped)[0]) =>
    b.before.reports - a.before.reports;
  const shown = [...again.sort(byReports), ...stopped.sort(byReports)].slice(0, TOP_FIXES);
  const moreAgain = again.filter((x) => !shown.includes(x)).length;
  const moreQuiet = stopped.filter((x) => !shown.includes(x)).length;
  const fine: string[] = [];
  if (moreAgain > 0) {
    fine.push(`${moreAgain} more landed and still ${moreAgain === 1 ? "happens" : "happen"}.`);
  }
  if (moreQuiet > 0) {
    fine.push(
      `${moreQuiet} more ${moreQuiet === 1 ? "fix landed and is" : "fixes landed and are"} quiet so far.`,
    );
  }
  const unsure = stopped.filter((x) => x.status !== "no_recurrence").length;
  if (unsure > 0) {
    fine.push(
      unsure === stopped.length
        ? "None has seen enough recorded work since to be sure."
        : `${unsure} of the quiet ones ${unsure === 1 ? "has" : "have"} seen too little recorded work to be sure.`,
    );
  }
  return {
    take,
    causes: ranked.slice(0, TOP_CAUSES).map(([id, m]) => ({
      name: CAUSES[id]?.[0] ?? capital(id),
      text: lostText(m),
      width: (100 * m) / most,
    })),
    causesFine:
      untimed > 0 && total > 0
        ? `${untimed} of ${countWord(reports, "report", "reports")} gave no time, so the real loss is higher.`
        : "",
    fixes: shown.map((x) => ({
      key: `${x.board_id}/${x.ticket}`,
      stopped: x.after.reports === 0,
      title: x.title || x.ticket,
      counts: `${countWord(x.before.reports, "report", "reports")} before the fix, ${x.after.reports} since`,
    })),
    fixesFine: fine.join(" "),
  };
}

// --- Weekly quota ---

export type QuotaPace = {
  label: string;
  used: number;
  /** How much of the week has passed, null when the reset isn't known. */
  elapsed: number | null;
  hot: boolean;
  text: string;
  read: string;
};

export function quotaPace(r: InsightsReport): QuotaPace[] {
  const now = unixSeconds(r.generated_at);
  return r.spend.harnesses.flatMap((h): QuotaPace[] => {
    if (h.weekly_percent == null) return [];
    const used = h.weekly_percent;
    const reset = unixSeconds(h.weekly_resets_at);
    const left = now !== undefined && reset !== undefined ? reset - now : undefined;
    const known = left !== undefined && left > 0 && left <= WEEK_SECONDS;
    const elapsed = known ? 100 * (1 - left / WEEK_SECONDS) : null;
    const over = left !== undefined && left <= 0;
    const seen = unixSeconds(h.last_seen_at);
    return [
      {
        label: harnessShortLabel(h.id, h.label),
        used,
        elapsed,
        hot: elapsed !== null && used - elapsed > 10,
        text: over
          ? "The week has started again since"
          : used >= 100
            ? "Used up"
            : used >= 90
              ? "Nearly used up"
              : elapsed === null
                ? "Pace not known"
                : used <= elapsed
                  ? "Lasts the week at this pace"
                  : "Runs out early at this pace",
        read: now !== undefined && seen !== undefined ? `read ${formatAgo(now - seen)}` : "",
      },
    ];
  });
}
