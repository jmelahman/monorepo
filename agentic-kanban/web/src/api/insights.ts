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

export type InsightsHarnessChurnBucket = {
  tickets: number;
  review_churn: number;
  churned_tickets: number;
  first_pass_tickets: number;
  first_pass_rate?: number | null;
};

export type InsightsHarnessChurnBySize = {
  small: InsightsHarnessChurnBucket;
  medium: InsightsHarnessChurnBucket;
  large: InsightsHarnessChurnBucket;
};

export type InsightsHarnessQualityRow = {
  harness: string;
  observed_model?: string;
  small_sample: boolean;
  landed_tickets: number;
  abandoned_tickets: number;
  reopened_tickets: number;
  review_churn: number;
  churned_tickets: number;
  first_pass_tickets: number;
  first_pass_rate?: number | null;
  post_land_defects: number | null;
  post_land_defect_rate?: number | null;
  time_to_land_tickets: number;
  median_time_to_land_seconds?: number | null;
  active_time_tickets: number;
  median_active_seconds?: number | null;
  token_tickets: number;
  token_coverage?: number | null;
  total_tokens?: number | null;
  tokens_per_landed_ticket?: number | null;
  diff_size_tickets: number;
  median_diff_lines?: number | null;
  median_diff_files?: number | null;
  churn_by_size: InsightsHarnessChurnBySize;
  models?: InsightsHarnessQualityRow[];
};

export type InsightsHarnessQuality = {
  harnesses: InsightsHarnessQualityRow[];
};

export type InsightsVersionControlRow = {
  harness: string;
  observed_model?: string;
  small_sample: boolean;
  landed_commits: number;
  landed_tickets: number;
  files_touched: number;
  lines_added: number;
  lines_removed: number;
  test_lines_added: number;
  test_lines_removed: number;
  non_test_lines_added: number;
  non_test_lines_removed: number;
  rework_added_lines: number;
  reworked_lines: number;
  rework_rate?: number | null;
  follow_up_fix_tickets: number;
  follow_up_fix_rate?: number | null;
  change_size_tickets: number;
  median_change_lines?: number | null;
  median_change_files?: number | null;
  models?: InsightsVersionControlRow[];
};

export type InsightsVersionControl = {
  harnesses: InsightsVersionControlRow[];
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
  quality_loop: {
    auto_review_rounds: number;
    auto_review_lgtm: number;
    auto_review_changes_needed: number;
    auto_review_errors: number;
    auto_review_timeouts: number;
  };
  efficiency: {
    landed_tickets: number;
    timeout_tickets: number;
    first_pass_lgtm_tickets: number;
    median_doing_to_review_seconds?: number | null;
    doing_to_review_tickets: number;
    median_review_to_done_seconds?: number | null;
    review_to_done_tickets: number;
  };
  trends: { bucket: string; buckets: InsightsTrendBucket[] };
  harness_quality: InsightsHarnessQuality;
  version_control: InsightsVersionControl;
};

type Loose = { [K in keyof InsightsReport]?: Partial<InsightsReport[K]> } & {
  generated_at?: string;
};

function normalizeBucket(
  raw?: Partial<InsightsHarnessChurnBucket> | null,
): InsightsHarnessChurnBucket {
  return {
    tickets: raw?.tickets ?? 0,
    review_churn: raw?.review_churn ?? 0,
    churned_tickets: raw?.churned_tickets ?? 0,
    first_pass_tickets: raw?.first_pass_tickets ?? 0,
    first_pass_rate: raw?.first_pass_rate ?? null,
  };
}

function normalizeQualityRow(raw: Partial<InsightsHarnessQualityRow>): InsightsHarnessQualityRow {
  const size = raw.churn_by_size ?? ({} as Partial<InsightsHarnessChurnBySize>);
  return {
    harness: raw.harness ?? "",
    observed_model: raw.observed_model ?? "",
    small_sample: raw.small_sample ?? false,
    landed_tickets: raw.landed_tickets ?? 0,
    abandoned_tickets: raw.abandoned_tickets ?? 0,
    reopened_tickets: raw.reopened_tickets ?? 0,
    review_churn: raw.review_churn ?? 0,
    churned_tickets: raw.churned_tickets ?? 0,
    first_pass_tickets: raw.first_pass_tickets ?? 0,
    first_pass_rate: raw.first_pass_rate ?? null,
    post_land_defects: raw.post_land_defects ?? null,
    post_land_defect_rate: raw.post_land_defect_rate ?? null,
    time_to_land_tickets: raw.time_to_land_tickets ?? 0,
    median_time_to_land_seconds: raw.median_time_to_land_seconds ?? null,
    active_time_tickets: raw.active_time_tickets ?? 0,
    median_active_seconds: raw.median_active_seconds ?? null,
    token_tickets: raw.token_tickets ?? 0,
    token_coverage: raw.token_coverage ?? null,
    total_tokens: raw.total_tokens ?? null,
    tokens_per_landed_ticket: raw.tokens_per_landed_ticket ?? null,
    diff_size_tickets: raw.diff_size_tickets ?? 0,
    median_diff_lines: raw.median_diff_lines ?? null,
    median_diff_files: raw.median_diff_files ?? null,
    churn_by_size: {
      small: normalizeBucket(size.small),
      medium: normalizeBucket(size.medium),
      large: normalizeBucket(size.large),
    },
    models: (raw.models ?? []).map(normalizeQualityRow),
  };
}

function normalizeVersionControlRow(
  raw: Partial<InsightsVersionControlRow>,
): InsightsVersionControlRow {
  return {
    harness: raw.harness ?? "",
    observed_model: raw.observed_model ?? "",
    small_sample: raw.small_sample ?? false,
    landed_commits: raw.landed_commits ?? 0,
    landed_tickets: raw.landed_tickets ?? 0,
    files_touched: raw.files_touched ?? 0,
    lines_added: raw.lines_added ?? 0,
    lines_removed: raw.lines_removed ?? 0,
    test_lines_added: raw.test_lines_added ?? 0,
    test_lines_removed: raw.test_lines_removed ?? 0,
    non_test_lines_added: raw.non_test_lines_added ?? 0,
    non_test_lines_removed: raw.non_test_lines_removed ?? 0,
    rework_added_lines: raw.rework_added_lines ?? 0,
    reworked_lines: raw.reworked_lines ?? 0,
    rework_rate: raw.rework_rate ?? null,
    follow_up_fix_tickets: raw.follow_up_fix_tickets ?? 0,
    follow_up_fix_rate: raw.follow_up_fix_rate ?? null,
    change_size_tickets: raw.change_size_tickets ?? 0,
    median_change_lines: raw.median_change_lines ?? null,
    median_change_files: raw.median_change_files ?? null,
    models: (raw.models ?? []).map(normalizeVersionControlRow),
  };
}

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
      doing_to_done_tickets: t.doing_to_done_tickets ?? 0,
      median_doing_to_done_seconds: t.median_doing_to_done_seconds ?? null,
      done_breakdown: t.done_breakdown ?? [],
    },
    spend: { harnesses: r.spend?.harnesses ?? [] },
    quality_loop: {
      auto_review_rounds: q.auto_review_rounds ?? 0,
      auto_review_lgtm: q.auto_review_lgtm ?? 0,
      auto_review_changes_needed: q.auto_review_changes_needed ?? 0,
      auto_review_errors: q.auto_review_errors ?? 0,
      auto_review_timeouts: q.auto_review_timeouts ?? 0,
    },
    efficiency: {
      landed_tickets: e.landed_tickets ?? 0,
      timeout_tickets: e.timeout_tickets ?? 0,
      first_pass_lgtm_tickets: e.first_pass_lgtm_tickets ?? 0,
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
    harness_quality: {
      harnesses: (r.harness_quality?.harnesses ?? []).map(normalizeQualityRow),
    },
    version_control: {
      harnesses: (r.version_control?.harnesses ?? []).map(normalizeVersionControlRow),
    },
  };
}
