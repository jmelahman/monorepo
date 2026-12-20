// InsightsReport is the part of GET /api/insights the Insights page reads.
// normalizeInsights fills what older servers omit so the page can derive
// its numbers without null checks.
export type InsightsDoneBreakdownRow = {
  day_utc: string;
  harness: string;
  observed_model: string;
  count: number;
};

export type InsightsHarnessSpend = {
  id: string;
  label: string;
  weekly_percent?: number | null;
  weekly_resets_at?: string | null;
};

export type InsightsTrendBucket = { start: string; days: number; done_tickets: number };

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
    ready_to_done_tickets: number;
    median_ready_to_done_seconds?: number | null;
    done_breakdown: InsightsDoneBreakdownRow[];
  };
  spend: { harnesses: InsightsHarnessSpend[] };
  quality_loop: {
    auto_review_rounds: number;
    auto_review_lgtm: number;
    auto_review_changes_needed: number;
    auto_review_errors: number;
  };
  efficiency: {
    landed_tickets: number;
    timeout_tickets: number;
    first_pass_lgtm_tickets: number;
    median_ready_to_doing_seconds?: number | null;
    ready_to_doing_tickets: number;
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

export function normalizeInsights(raw: unknown): InsightsReport {
  const r = (raw ?? {}) as Loose;
  const t = r.throughput ?? {};
  const q = r.quality_loop ?? {};
  const e = r.efficiency ?? {};
  return {
    generated_at: r.generated_at ?? "",
    window: { hours: 0, since: "", until: "", ...r.window },
    throughput: {
      done_tickets: t.done_tickets ?? 0,
      done_tickets_per_day: t.done_tickets_per_day ?? {},
      ready_to_done_tickets: t.ready_to_done_tickets ?? 0,
      median_ready_to_done_seconds: t.median_ready_to_done_seconds ?? null,
      done_breakdown: t.done_breakdown ?? [],
    },
    spend: { harnesses: r.spend?.harnesses ?? [] },
    quality_loop: {
      auto_review_rounds: q.auto_review_rounds ?? 0,
      auto_review_lgtm: q.auto_review_lgtm ?? 0,
      auto_review_changes_needed: q.auto_review_changes_needed ?? 0,
      auto_review_errors: q.auto_review_errors ?? 0,
    },
    efficiency: {
      landed_tickets: e.landed_tickets ?? 0,
      timeout_tickets: e.timeout_tickets ?? 0,
      first_pass_lgtm_tickets: e.first_pass_lgtm_tickets ?? 0,
      median_ready_to_doing_seconds: e.median_ready_to_doing_seconds ?? null,
      ready_to_doing_tickets: e.ready_to_doing_tickets ?? 0,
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
