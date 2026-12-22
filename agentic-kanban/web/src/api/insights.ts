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
    doing_to_done_tickets: number;
    median_doing_to_done_seconds?: number | null;
    done_breakdown: InsightsDoneBreakdownRow[];
  };
  spend: { harnesses: InsightsHarnessSpend[] };
  quality: InsightsQuality;
  efficiency: {
    landed_tickets: number;
    timeout_tickets: number;
    median_doing_to_review_seconds?: number | null;
    doing_to_review_tickets: number;
    median_review_to_done_seconds?: number | null;
    review_to_done_tickets: number;
  };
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
      doing_to_done_tickets: t.doing_to_done_tickets ?? 0,
      median_doing_to_done_seconds: t.median_doing_to_done_seconds ?? null,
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
      median_doing_to_review_seconds: e.median_doing_to_review_seconds ?? null,
      doing_to_review_tickets: e.doing_to_review_tickets ?? 0,
      median_review_to_done_seconds: e.median_review_to_done_seconds ?? null,
      review_to_done_tickets: e.review_to_done_tickets ?? 0,
    },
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
