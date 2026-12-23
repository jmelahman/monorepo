import { type InsightsTargets, normalizeInsights } from "./insights";
import { request } from "./http";

// UsageTokens breaks down OpenCode's token usage over a rolling window.
type UsageTokens = {
  input: number;
  output: number;
  reasoning: number;
  cache_read: number;
  cache_write: number;
  total: number;
};

// PlanUsage is a harness's locally-read plan usage (Claude limits, OpenCode
// cost/tokens). Numeric fields are optional so zero is distinguishable from
// "not available".
export type PlanUsage = {
  source: string;
  last_seen_at?: string;
  stale?: boolean;
  weekly_percent?: number;
  weekly_resets_at?: string;
  weekly_reset_text?: string;
  weekly_as_of?: string;
  weekly_source?: string;
  weekly_stale?: boolean;
  session_percent?: number;
  session_resets_at?: string;
  session_reset_text?: string;
  session_as_of?: string;
  session_source?: string;
  session_stale?: boolean;
  monthly_percent?: number;
  monthly_resets_at?: string;
  monthly_reset_text?: string;
  monthly_as_of?: string;
  monthly_source?: string;
  monthly_stale?: boolean;
  quota_percent?: number;
  quota_resets_at?: string;
  quota_reset_text?: string;
  quota_as_of?: string;
  quota_source?: string;
  quota_stale?: boolean;
  window_days?: number;
  cost_usd?: number;
  tokens?: UsageTokens;
};

export type HarnessUsage = {
  id: string;
  label: string;
  used: number;
  limit?: number;
  plan?: PlanUsage;
};

export type UsageWorker = {
  session_id: number;
  board_id: number;
  project: string;
  ticket_id: number;
  slug: string;
  title: string;
  harness: string;
  activity: string;
  column?: string;
  idle_seconds?: number;
  running_seconds?: number;
  last_output_at?: string;
};

// UsageResponse is GET /api/usage: per-harness workers vs caps and local plan
// usage, plus the running workers behind the counts.
export type UsageResponse = {
  generated_at: string;
  harnesses: HarnessUsage[];
  workers: UsageWorker[];
};

export const usageApi = {
  insights: async (boardIds: number[], hours: number, signal?: AbortSignal) =>
    normalizeInsights(
      await request<unknown>(`/api/insights?hours=${hours}&board_ids=${boardIds.join(",")}`, {
        signal,
      }),
    ),
  insightsTargets: async () =>
    (await request<{ targets: InsightsTargets }>("/api/insights/targets")).targets,
  setInsightsTargets: async (patch: Partial<InsightsTargets>) =>
    (
      await request<{ targets: InsightsTargets }>("/api/insights/targets", {
        method: "PATCH",
        body: JSON.stringify({ targets: patch }),
      })
    ).targets,
  usage: () => request<UsageResponse>("/api/usage"),
};
