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
  trends: { bucket: string; buckets: InsightsTrendBucket[] };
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
    trends: {
      bucket: r.trends?.bucket ?? "",
      buckets: (r.trends?.buckets ?? []).map((b) => ({
        start: b.start,
        days: b.days ?? 0,
        done_tickets: b.done_tickets ?? 0,
      })),
    },
  };
}
