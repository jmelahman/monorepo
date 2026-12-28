import type { UsageTotals } from "./tickets";

// InsightsReport is the part of GET /api/insights the Insights page reads.
// normalizeInsights fills what older servers omit so the page can derive
// its numbers without null checks.
type InsightsDoneBreakdownRow = {
  day_utc: string;
  harness: string;
  observed_model: string;
  count: number;
};

type InsightsHarnessSpend = {
  id: string;
  label: string;
  weekly_percent?: number | null;
  weekly_resets_at?: string | null;
  last_seen_at?: string | null;
};

type InsightsTrendBucket = { start: string; days: number; done_tickets: number };

/** Doing → Done seconds, every one of them in exactly one part. */
export type InsightsTimeParts = {
  working_seconds: number;
  queued_seconds: number;
  job_seconds: number;
  /** Waiting for the user's answer or a harness limit. */
  waiting_seconds: number;
  review_seconds: number;
  unknown_seconds: number;
};

export type InsightsTimeSummary = {
  tickets: number;
  median_seconds: number | null;
  /** Tickets whose every work attempt recorded turns. */
  working_tickets: number;
  median_working_seconds: number | null;
  total_seconds: number;
  parts: InsightsTimeParts;
};

type InsightsTimeOverall = InsightsTimeSummary & {
  mix: { model: string; tickets: number }[];
  sizes: { size: string; tickets: number }[];
};

export type InsightsTimeGroup = InsightsTimeSummary & {
  board_id: number;
  board: string;
  model: string;
  size: string;
  /** The same group in the window before. */
  previous: InsightsTimeSummary | null;
};

/** Done tickets at list prices; the four kinds of ticket add up to `tickets`. */
export type InsightsCostSummary = {
  tickets: number;
  /** Tokens fully on record and every model priced: the only ones in the dollars. */
  priced_tickets: number;
  unpriced_tickets: number;
  partial_tickets: number;
  unknown_tickets: number;
  median_usd: number | null;
  total_usd: number;
  reviews_usd: number;
  /** Without cache reads; covers the unpriced tickets too. */
  median_new_tokens: number | null;
};

/** The cost section; without `prices_checked` the server is older than it. */
type InsightsCost = {
  min_group_tickets: number;
  prices_checked: string;
  all: InsightsCostSummary;
  previous: InsightsCostSummary;
  groups: (InsightsCostSummary & {
    model: string;
    size: string;
    previous: InsightsCostSummary | null;
  })[];
  weeks: (InsightsCostSummary & {
    since: string;
    sizes: { size: string; priced_tickets: number; median_usd: number | null }[];
  })[];
  /** Directors and staff agents, who are on no ticket. */
  agents: UsageTotals & { previous: UsageTotals | null; recorded_since: string | null };
};

type InsightsTime = {
  min_group_tickets: number;
  all: InsightsTimeOverall;
  previous: InsightsTimeOverall;
  groups: InsightsTimeGroup[];
  hidden_tickets: number;
  unsized_tickets: number;
  unknown_model_tickets: number;
  mixed_model_tickets: number;
  /** From when each harness's worker turns have been recorded. */
  recorded_since: { harness: string; since: string }[];
};

/** Quality figures of a group of landed tickets. */
export type InsightsQualityCounts = {
  landed_tickets: number;
  reviewed_tickets: number;
  not_reviewed_tickets: number;
  first_pass_tickets: number;
  send_backs: number;
  /** Landed at least 7 days ago; the open ones are younger. */
  follow_up_tickets: number;
  follow_up_fixed_tickets: number;
  follow_up_open_tickets: number;
  follow_up_open_fixed_tickets: number;
  reviewers: { reviewer: string; reviews: number }[];
};

export type InsightsModelQuality = InsightsQualityCounts & {
  model: string;
  attribution: string;
  harnesses: string[];
};

type InsightsQuality = InsightsQualityCounts & {
  director_reviews_since?: string | null;
  models: InsightsModelQuality[];
};

export type InsightsFrictionCounts = {
  reports: number;
  minutes: number;
  unestimated_reports: number;
  reports_per_hour: number | null;
  minutes_per_hour: number | null;
};

export type InsightsFrictionPeriod = InsightsFrictionCounts & {
  since: string;
  until: string;
  worker_seconds: number;
  worker_hours: number;
  recording: string;
};

export type InsightsFrictionCategory = InsightsFrictionCounts & {
  category: string;
};

export type InsightsFrictionDay = InsightsFrictionCounts & {
  day: string;
  worker_seconds: number;
  worker_hours: number;
  recording: string;
  categories: InsightsFrictionCategory[];
};

export type InsightsFrictionFix = {
  board_id: number;
  board: string;
  ticket: string;
  title: string;
  landed_at: string;
  status: string;
  before: InsightsFrictionPeriod;
  after: InsightsFrictionPeriod;
};

type InsightsFriction = {
  min_worker_hours: number;
  recorded_since: string | null;
  days: InsightsFrictionDay[];
  fixes: InsightsFrictionFix[];
};

/** One of the five numbers at the top, judged by the server. */
export type InsightsKpi = {
  id: string;
  title: string;
  kind: "usd" | "seconds" | "rate" | "minutes_per_hour" | "minutes";
  unit: string;
  value: number | null;
  previous: number | null;
  target: number | null;
  /** Null without a target, a value or enough of a sample. */
  target_met: boolean | null;
  verdict: "better" | "worse" | "steady" | "too_early";
  direction: "up" | "down" | "flat" | "";
  reason: string;
  /** Tickets, or work hours, the value stands on. */
  sample: number;
  previous_sample: number;
  sample_needed: number;
  /** How many of the sample a rate counts. */
  hits: number | null;
  coverage: { note: string };
  points: { start: string; value: number | null; sample: number }[];
};

export type InsightsKpis = {
  headline: string;
  lines: string[];
  note: string;
  period: { compared: boolean; done_tickets: number; previous_done_tickets: number };
  cards: InsightsKpi[];
};

/** The user's targets, null where none is set. Speed is in seconds. */
export type InsightsTargets = {
  cost: number | null;
  speed: number | null;
  first_pass: number | null;
  follow_up: number | null;
  friction: number | null;
};

export type InsightsDecisionQuestion = {
  question_id: string;
  reviewed: number;
  correct: number;
  wrong: number;
  unsure: number;
  accuracy: number | null;
};

export type InsightsDecisionSite = {
  call_site: string;
  model: string;
  calls: number;
  answered: number;
  timeouts: number;
  errors: number;
  applied: number;
  hit_rate: number | null;
  answered_rate: number | null;
  latency_p95_ms: number | null;
  reviewed: number;
  correct: number;
  wrong: number;
  unsure: number;
  accuracy: number | null;
  questions: InsightsDecisionQuestion[];
};

export type InsightsDecision = {
  scope: string;
  configured_model: string;
  min_reviewed: number;
  calls: number;
  answered: number;
  timeouts: number;
  errors: number;
  applied: number;
  hit_rate: number | null;
  answered_rate: number | null;
  latency_p95_ms: number | null;
  sites: InsightsDecisionSite[];
  other_models: InsightsDecisionSite[];
};

export type InsightsReport = {
  generated_at: string;
  window: {
    hours: number;
    since: string;
    until: string;
    scope?: string;
    board_id?: number | null;
    board_ids?: number[];
  };
  throughput: {
    done_tickets: number;
    done_tickets_per_day: Record<string, number>;
    done_breakdown: InsightsDoneBreakdownRow[];
  };
  spend: { harnesses: InsightsHarnessSpend[] };
  quality: InsightsQuality;
  efficiency: {
    landed_tickets: number;
    timeout_tickets: number;
  };
  time: InsightsTime;
  cost: InsightsCost;
  trends: { bucket: string; buckets: InsightsTrendBucket[] };
  friction: InsightsFriction;
  decision: InsightsDecision;
  /** Null from servers older than the KPIs. */
  kpis: InsightsKpis | null;
};

type Loose = { [K in keyof InsightsReport]?: Partial<InsightsReport[K]> } & {
  generated_at?: string;
};

function normalizeCounts(raw: Partial<InsightsQualityCounts>): InsightsQualityCounts {
  return {
    landed_tickets: raw.landed_tickets ?? 0,
    reviewed_tickets: raw.reviewed_tickets ?? 0,
    not_reviewed_tickets: raw.not_reviewed_tickets ?? 0,
    first_pass_tickets: raw.first_pass_tickets ?? 0,
    send_backs: raw.send_backs ?? 0,
    follow_up_tickets: raw.follow_up_tickets ?? 0,
    follow_up_fixed_tickets: raw.follow_up_fixed_tickets ?? 0,
    follow_up_open_tickets: raw.follow_up_open_tickets ?? 0,
    follow_up_open_fixed_tickets: raw.follow_up_open_fixed_tickets ?? 0,
    reviewers: raw.reviewers ?? [],
  };
}

function normalizeSummary(raw: Partial<InsightsTimeSummary>): InsightsTimeSummary {
  const p: Partial<InsightsTimeParts> = raw.parts ?? {};
  return {
    tickets: raw.tickets ?? 0,
    median_seconds: raw.median_seconds ?? null,
    working_tickets: raw.working_tickets ?? 0,
    median_working_seconds: raw.median_working_seconds ?? null,
    total_seconds: raw.total_seconds ?? 0,
    parts: {
      working_seconds: p.working_seconds ?? 0,
      queued_seconds: p.queued_seconds ?? 0,
      job_seconds: p.job_seconds ?? 0,
      waiting_seconds: p.waiting_seconds ?? 0,
      review_seconds: p.review_seconds ?? 0,
      unknown_seconds: p.unknown_seconds ?? 0,
    },
  };
}

function normalizeOverall(raw: Partial<InsightsTimeOverall>): InsightsTimeOverall {
  return { ...normalizeSummary(raw), mix: raw.mix ?? [], sizes: raw.sizes ?? [] };
}

const noUsage: UsageTotals = {
  input_tokens: 0,
  cache_read_tokens: 0,
  cache_write_tokens: 0,
  output_tokens: 0,
  reasoning_tokens: 0,
  cost_usd: null,
  unpriced_tokens: 0,
};

function normalizeCostSummary(raw: Partial<InsightsCostSummary>): InsightsCostSummary {
  return {
    tickets: raw.tickets ?? 0,
    priced_tickets: raw.priced_tickets ?? 0,
    unpriced_tickets: raw.unpriced_tickets ?? 0,
    partial_tickets: raw.partial_tickets ?? 0,
    unknown_tickets: raw.unknown_tickets ?? 0,
    median_usd: raw.median_usd ?? null,
    total_usd: raw.total_usd ?? 0,
    reviews_usd: raw.reviews_usd ?? 0,
    median_new_tokens: raw.median_new_tokens ?? null,
  };
}

function normalizeCost(raw: Partial<InsightsCost>): InsightsCost {
  return {
    min_group_tickets: raw.min_group_tickets ?? 5,
    prices_checked: raw.prices_checked ?? "",
    all: normalizeCostSummary(raw.all ?? {}),
    previous: normalizeCostSummary(raw.previous ?? {}),
    groups: (raw.groups ?? []).map((g) => ({
      ...normalizeCostSummary(g),
      model: g.model,
      size: g.size,
      previous: g.previous ? normalizeCostSummary(g.previous) : null,
    })),
    weeks: (raw.weeks ?? []).map((w) => ({
      ...normalizeCostSummary(w),
      since: w.since,
      sizes: w.sizes ?? [],
    })),
    agents: {
      ...noUsage,
      ...raw.agents,
      previous: raw.agents?.previous ? { ...noUsage, ...raw.agents.previous } : null,
      recorded_since: raw.agents?.recorded_since ?? null,
    },
  };
}

function normalizeTime(raw: Partial<InsightsTime>): InsightsTime {
  return {
    min_group_tickets: raw.min_group_tickets ?? 5,
    all: normalizeOverall(raw.all ?? {}),
    previous: normalizeOverall(raw.previous ?? {}),
    groups: (raw.groups ?? []).map((g) => ({
      ...normalizeSummary(g),
      board_id: g.board_id,
      board: g.board ?? "",
      model: g.model,
      size: g.size,
      previous: g.previous ? normalizeSummary(g.previous) : null,
    })),
    hidden_tickets: raw.hidden_tickets ?? 0,
    unsized_tickets: raw.unsized_tickets ?? 0,
    unknown_model_tickets: raw.unknown_model_tickets ?? 0,
    mixed_model_tickets: raw.mixed_model_tickets ?? 0,
    recorded_since: raw.recorded_since ?? [],
  };
}

function normalizeFrictionCounts(raw: Partial<InsightsFrictionCounts>): InsightsFrictionCounts {
  return {
    reports: raw.reports ?? 0,
    minutes: raw.minutes ?? 0,
    unestimated_reports: raw.unestimated_reports ?? 0,
    reports_per_hour: raw.reports_per_hour ?? null,
    minutes_per_hour: raw.minutes_per_hour ?? null,
  };
}

function normalizeFrictionPeriod(raw: Partial<InsightsFrictionPeriod>): InsightsFrictionPeriod {
  return {
    ...normalizeFrictionCounts(raw),
    since: raw.since ?? "",
    until: raw.until ?? "",
    worker_seconds: raw.worker_seconds ?? 0,
    worker_hours: raw.worker_hours ?? 0,
    recording: raw.recording ?? "complete",
  };
}

function normalizeFriction(raw: Partial<InsightsFriction>): InsightsFriction {
  return {
    min_worker_hours: raw.min_worker_hours ?? 10,
    recorded_since: raw.recorded_since ?? null,
    days: (raw.days ?? []).map((d) => ({
      ...normalizeFrictionCounts(d),
      day: d.day ?? "",
      worker_seconds: d.worker_seconds ?? 0,
      worker_hours: d.worker_hours ?? 0,
      recording: d.recording ?? "complete",
      categories: (d.categories ?? []).map((c) => ({
        ...normalizeFrictionCounts(c),
        category: c.category ?? "",
      })),
    })),
    fixes: (raw.fixes ?? []).map((f) => ({
      board_id: f.board_id ?? 0,
      board: f.board ?? "",
      ticket: f.ticket ?? "",
      title: f.title ?? "",
      landed_at: f.landed_at ?? "",
      status: f.status ?? "",
      before: normalizeFrictionPeriod(f.before ?? {}),
      after: normalizeFrictionPeriod(f.after ?? {}),
    })),
  };
}

function normalizeDecisionSite(raw: Partial<InsightsDecisionSite>): InsightsDecisionSite {
  return {
    call_site: raw.call_site ?? "",
    model: raw.model ?? "",
    calls: raw.calls ?? 0,
    answered: raw.answered ?? 0,
    timeouts: raw.timeouts ?? 0,
    errors: raw.errors ?? 0,
    applied: raw.applied ?? 0,
    hit_rate: raw.hit_rate ?? null,
    answered_rate: raw.answered_rate ?? null,
    latency_p95_ms: raw.latency_p95_ms ?? null,
    reviewed: raw.reviewed ?? 0,
    correct: raw.correct ?? 0,
    wrong: raw.wrong ?? 0,
    unsure: raw.unsure ?? 0,
    accuracy: raw.accuracy ?? null,
    questions: (raw.questions ?? []).map((q) => ({
      question_id: q.question_id ?? "",
      reviewed: q.reviewed ?? 0,
      correct: q.correct ?? 0,
      wrong: q.wrong ?? 0,
      unsure: q.unsure ?? 0,
      accuracy: q.accuracy ?? null,
    })),
  };
}

function normalizeDecision(raw: Partial<InsightsDecision>): InsightsDecision {
  return {
    scope: raw.scope ?? "server-wide",
    configured_model: raw.configured_model ?? "",
    min_reviewed: raw.min_reviewed ?? 10,
    calls: raw.calls ?? 0,
    answered: raw.answered ?? 0,
    timeouts: raw.timeouts ?? 0,
    errors: raw.errors ?? 0,
    applied: raw.applied ?? 0,
    hit_rate: raw.hit_rate ?? null,
    answered_rate: raw.answered_rate ?? null,
    latency_p95_ms: raw.latency_p95_ms ?? null,
    sites: (raw.sites ?? []).map(normalizeDecisionSite),
    other_models: (raw.other_models ?? []).map(normalizeDecisionSite),
  };
}

export function normalizeInsights(raw: unknown): InsightsReport {
  const r = (raw ?? {}) as Loose;
  const t = r.throughput ?? {};
  const e = r.efficiency ?? {};
  return {
    generated_at: r.generated_at ?? "",
    window: { hours: 0, since: "", until: "", ...r.window },
    throughput: {
      done_tickets: t.done_tickets ?? 0,
      done_tickets_per_day: t.done_tickets_per_day ?? {},
      done_breakdown: t.done_breakdown ?? [],
    },
    spend: { harnesses: r.spend?.harnesses ?? [] },
    quality: {
      ...normalizeCounts(r.quality ?? {}),
      director_reviews_since: r.quality?.director_reviews_since ?? null,
      models: (r.quality?.models ?? []).map((m) => ({
        ...normalizeCounts(m),
        model: m.model ?? "",
        attribution: m.attribution ?? "unknown",
        harnesses: m.harnesses ?? [],
      })),
    },
    efficiency: {
      landed_tickets: e.landed_tickets ?? 0,
      timeout_tickets: e.timeout_tickets ?? 0,
    },
    time: normalizeTime(r.time ?? {}),
    cost: normalizeCost(r.cost ?? {}),
    trends: {
      bucket: r.trends?.bucket ?? "",
      buckets: (r.trends?.buckets ?? []).map((b) => ({
        start: b.start,
        days: b.days ?? 0,
        done_tickets: b.done_tickets ?? 0,
      })),
    },
    friction: normalizeFriction(r.friction ?? {}),
    decision: normalizeDecision(r.decision ?? {}),
    kpis: r.kpis?.cards ? (r.kpis as InsightsKpis) : null,
  };
}
