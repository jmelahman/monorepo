export type WorkerModels = {
  harness: string;
  requested_model?: string;
  observed_models: string[];
};

export type Distribution = { n: number; median?: number; p90?: number };

export type ComparisonTicket = {
  slug: string;
  first_dispatch_at?: string;
  landed_at: string;
  turnaround_seconds?: number;
  active_seconds?: number;
  waiting_seconds?: number;
  review_rounds?: number;
  changes_requested: boolean;
  reviewer_timeout: boolean;
  requested_models?: string[];
  observed_models?: string[];
  turns: number;
  turns_without_model: number;
  turns_with_tokens: number;
  total_tokens?: number;
};

export type ModelComparison = {
  board_id: number;
  task_category: string;
  harness?: string;
  observed_model?: string;
  mixed_model?: boolean;
  mixed_harness?: boolean;
  small_sample: boolean;
  sample_size: number;
  incomplete_model_tickets: number;
  incomplete_token_tickets: number;
  missing_turn_evidence_tickets: number;
  reviewed_tickets: number;
  reviewer_timeouts: number;
  changes_requested: number;
  tokens_per_landed_ticket?: number;
  token_tickets: number;
  turnaround_seconds: Distribution;
  active_seconds: Distribution;
  waiting_seconds: Distribution;
  review_rounds: Distribution;
  tickets: ComparisonTicket[];
};

export type ModelInsightsReport = {
  window: { since: string; until: string };
  model_efficiency?: {
    landed_tickets: number;
    tickets_with_turn_evidence: number;
    mixed_model_tickets: number;
    unfinished_tickets: number;
    comparisons?: ModelComparison[];
  };
};
