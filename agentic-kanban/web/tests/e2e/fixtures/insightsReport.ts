// Made-up Insights reports for the page's specs and screenshots. None of the
// figures are from a real board.
const DAY = 86_400_000;
const NOW = Date.parse("2027-01-07T12:00:00Z");
const iso = (days: number) => new Date(NOW + days * DAY).toISOString();
const sum = (parts: Record<string, number>) => Object.values(parts).reduce((a, b) => a + b, 0);

type Card = {
  id: string;
  title: string;
  kind: string;
  unit: string;
  value: number | null;
  previous?: number | null;
  target?: number;
  verdict: "better" | "worse" | "steady" | "too_early";
  direction?: string;
  reason: string;
  sample: number;
  hits?: number;
  missing?: string;
  points?: (number | null)[];
};

const LOWER = new Set(["cost", "speed", "follow_up", "friction"]);

function card(c: Card) {
  const target = c.target ?? null;
  const enough = c.value !== null && c.sample >= 10 && c.kind !== "minutes";
  return {
    ...c,
    lower_is_better: LOWER.has(c.id),
    previous: c.previous ?? null,
    target,
    target_met:
      target === null || !enough ? null : LOWER.has(c.id) ? c.value! <= target : c.value! >= target,
    direction: c.direction ?? "",
    change: null,
    previous_sample: c.previous == null ? 0 : 38,
    sample_needed: 10,
    hits: c.hits ?? null,
    coverage: { known: 0, total: 0, previous_known: 0, previous_total: 0, note: c.missing ?? "" },
    points: (c.points ?? []).map((value, i, all) => ({
      start: iso(i - all.length + 1),
      value,
      sample: value === null ? 1 : 6,
    })),
  };
}

const COST = {
  id: "cost",
  title: "Getting cheaper?",
  kind: "usd",
  unit: "per done ticket",
};
const SPEED = {
  id: "speed",
  title: "Getting faster?",
  kind: "seconds",
  unit: "typical Doing to Done",
};
const FIRST = {
  id: "first_pass",
  title: "Right the first time?",
  kind: "rate",
  unit: "passed review first time",
};
const LATER = {
  id: "follow_up",
  title: "Does it stay right?",
  kind: "rate",
  unit: "needed a later fix",
};
const TOOLS = {
  id: "friction",
  title: "Tools in the way?",
  kind: "minutes_per_hour",
  unit: "lost per hour worked",
};

const time = (tickets: number, parts: Record<string, number>) => ({
  tickets,
  median_seconds: 2100,
  working_tickets: tickets,
  median_working_seconds: 900,
  total_seconds: sum(parts),
  parts,
  mix: [
    { model: "deepseek-v4.1-flash", tickets: Math.ceil(tickets * 0.6) },
    { model: "claude-sonnet-5-6", tickets: Math.floor(tickets * 0.4) },
  ],
  sizes: [
    { size: "S", tickets: Math.ceil(tickets * 0.7) },
    { size: "M", tickets: Math.floor(tickets * 0.3) },
  ],
});

const small = (model: string, tickets: number, median_seconds: number) => ({
  ...time(tickets, { working_seconds: 5000, review_seconds: 3000 }),
  board_id: 1,
  board: "demo-shop",
  model,
  size: "S",
  median_seconds,
  previous: time(0, {}),
});

const cost = (model: string, priced_tickets: number, median_usd: number) => ({
  model,
  size: "S",
  tickets: priced_tickets + 1,
  priced_tickets,
  unpriced_tickets: 0,
  partial_tickets: 1,
  unknown_tickets: 0,
  median_usd,
  total_usd: priced_tickets * median_usd,
  reviews_usd: 0.4,
  median_new_tokens: 90_000,
  previous: null,
});

const quality = (model: string, reviewed: number, first: number) => ({
  model,
  attribution: "observed",
  harnesses: ["claude"],
  landed_tickets: reviewed,
  reviewed_tickets: reviewed,
  not_reviewed_tickets: 0,
  first_pass_tickets: first,
  first_pass_rate: first / reviewed,
  send_backs: reviewed - first,
  follow_up_tickets: 0,
  follow_up_fixed_tickets: 0,
  follow_up_rate: null,
  reviewers: [],
});

const fix = (ticket: string, title: string, before: number, after: number) => ({
  board_id: 1,
  board: "demo-shop",
  ticket,
  title,
  landed_at: iso(-2),
  status: after > 0 ? "recurred" : "too_early",
  before: { reports: before, worker_hours: 12, recording: "complete" },
  after: { reports: after, worker_hours: 4, recording: "complete" },
});

const cause = (category: string, reports: number, minutes: number) => ({
  category,
  reports,
  minutes,
  unestimated_reports: 0,
});

const harness = (id: string, label: string, used: number, resets: number, seen: number) => ({
  id,
  label,
  percent_only: true,
  weekly_percent: used,
  weekly_resets_at: iso(resets),
  last_seen_at: iso(-seen / 24),
});

const base = {
  generated_at: iso(0),
  window: { hours: 168, since: iso(-7), until: iso(0), scope: "boards", board_ids: [1] },
  spend: {
    scope: "machine-wide",
    window_days: 7,
    harnesses: [
      harness("opencode", "OpenCode", 100, 5.2, 16),
      harness("codex", "Codex", 72, 2, 3),
      harness("claude", "Claude Code", 44, 2.9, 4),
    ],
  },
};

/** Two full weeks, with every verdict among the cards. */
export const busyReport = {
  ...base,
  throughput: {
    done_tickets: 142,
    done_per_hour: 0.8,
    done_tickets_per_day: Object.fromEntries(
      [18, 21, 16, 20, 24, 22, 21].map((n, i) => [iso(i - 6).slice(0, 10), n]),
    ),
    done_breakdown: [18, 21, 16, 20, 24, 22, 21].flatMap((n, i) => [
      {
        day_utc: iso(i - 6).slice(0, 10),
        harness: "claude",
        observed_model: "sonnet",
        count: n - 7,
      },
      { day_utc: iso(i - 6).slice(0, 10), harness: "opencode", observed_model: "flash", count: 7 },
    ]),
  },
  efficiency: { landed_tickets: 142, timeout_tickets: 6, exceptions: [] },
  quality: {
    landed_tickets: 142,
    reviewed_tickets: 116,
    first_pass_tickets: 71,
    first_pass_rate: 71 / 116,
    models: [
      quality("deepseek-v4.1-flash", 52, 27),
      quality("claude-sonnet-5-6", 41, 32),
      quality("gemini-helium-high", 15, 6),
      quality("claude-opus-5-6", 8, 6),
      quality("gpt-6-luna", 2, 1),
    ],
  },
  time: {
    min_group_tickets: 5,
    all: time(142, {
      working_seconds: 31,
      review_seconds: 27,
      queued_seconds: 21,
      job_seconds: 11,
      waiting_seconds: 3,
      unknown_seconds: 7,
    }),
    previous: time(118, {
      working_seconds: 42,
      review_seconds: 33,
      queued_seconds: 3,
      job_seconds: 10,
      waiting_seconds: 2,
      unknown_seconds: 10,
    }),
    groups: [
      small("deepseek-v4.1-flash", 24, 1440),
      small("claude-sonnet-5-6", 14, 1860),
      small("gemini-helium-high", 11, 1380),
    ],
  },
  cost: {
    min_group_tickets: 5,
    all: { tickets: 142, priced_tickets: 135, median_usd: 1.9, total_usd: 310, reviews_usd: 22 },
    previous: { tickets: 118, priced_tickets: 110, median_usd: 2.4, total_usd: 330 },
    groups: [
      cost("deepseek-v4.1-flash", 23, 0.31),
      cost("claude-sonnet-5-6", 13, 1.62),
      cost("gemini-helium-high", 7, 0.84),
    ],
  },
  friction: {
    min_worker_hours: 10,
    recorded_since: iso(-15),
    days: [
      {
        day: iso(-1).slice(0, 10),
        worker_seconds: 504_000,
        worker_hours: 140,
        recording: "complete",
        reports: 96,
        minutes: 850,
        unestimated_reports: 21,
        categories: [
          cause("environment", 31, 352),
          cause("tooling", 27, 261),
          cause("flaky", 18, 142),
          cause("tests", 11, 58),
          cause("spec", 6, 25),
          cause("permissions", 3, 12),
        ],
      },
    ],
    fixes: [
      fix("queue-short-jobs", "Short jobs no longer wait behind long ones", 5, 2),
      fix("go-test-load", "Go tests pass when the machine is busy", 9, 0),
      fix("browser-clean", "Browser tests pass on a clean checkout", 6, 0),
      fix("fresh-deps", "New worktrees start with their packages", 4, 0),
    ],
  },
  kpis: {
    headline: "Mixed: cheaper and faster, but fewer tickets are right the first time.",
    lines: [
      "142 done, up from 118. 61% right the first time, down from 74%.",
      "In the way: waiting for review and OpenCode's weekly quota is used up.",
    ],
    note: "",
    period: { compared: true, done_tickets: 142, previous_done_tickets: 118 },
    cards: [
      card({
        ...COST,
        value: 1.9,
        previous: 2.4,
        target: 2.4,
        verdict: "better",
        direction: "down",
        sample: 135,
        reason: "Same sizes compared.",
        missing:
          "At list prices, which is not what you pay. Left out: 7 of 142 tickets whose cost is not fully known.",
        points: [2.6, 2.5, 2.4, 2.5, 2.2, 2.0, 1.9],
      }),
      card({
        ...SPEED,
        value: 1740,
        previous: 2280,
        target: 2100,
        verdict: "better",
        direction: "down",
        sample: 142,
        reason: "Same sizes compared. Different models did the work.",
        points: [2400, 2220, 2340, 2040, 1980, 1800, 1680],
      }),
      card({
        ...FIRST,
        value: 0.61,
        previous: 0.74,
        target: 0.7,
        verdict: "worse",
        direction: "down",
        sample: 116,
        hits: 71,
        reason: "Same sizes compared.",
        points: [0.75, 0.73, 0.7, null, 0.62, 0.6, 0.58],
      }),
      card({
        ...LATER,
        value: 0.12,
        previous: 0.13,
        verdict: "steady",
        direction: "flat",
        sample: 118,
        hits: 14,
        reason: "Tickets that landed in the 7 days before this period.",
        points: [0.13, 0.12, 0.14, 0.12, 0.13, 0.11, 0.12],
      }),
      card({
        ...TOOLS,
        value: 6,
        previous: 4,
        target: 5,
        verdict: "worse",
        direction: "up",
        sample: 140,
        reason: "Mostly machine and setup.",
        missing: "21 of the 96 reports gave no time.",
        points: [4, 4, 3, 5, 6, 6, 7],
      }),
    ],
  },
};

/** The busy board from before there was enough to compare: no card may judge. */
export const tooEarlyReport = {
  ...busyReport,
  kpis: {
    headline: "Too early to tell: there is no full earlier period yet.",
    lines: ["142 done. 61% right the first time."],
    note: "Records start on 2 Jan. A 7-day comparison is ready on 16 Jan.",
    period: { compared: false, done_tickets: 142, previous_done_tickets: 12 },
    cards: [
      card({
        ...COST,
        value: null,
        verdict: "too_early",
        sample: 0,
        reason: "0 of the 10 tickets with a known cost needed.",
        missing: "At list prices, which is not what you pay.",
      }),
      card({
        ...SPEED,
        value: 1740,
        target: 2100,
        verdict: "too_early",
        sample: 142,
        reason: "Earlier tickets have no size, so the two periods can't be compared fairly.",
        points: [2400, null, 1680],
      }),
      card({
        ...FIRST,
        value: 0.5,
        target: 0.7,
        verdict: "too_early",
        sample: 2,
        hits: 1,
        reason: "2 of the 10 reviewed tickets needed.",
      }),
      card({
        ...LATER,
        value: null,
        verdict: "too_early",
        sample: 0,
        reason: "A ticket counts once it is 7 days old. The first ones are on 9 Jan.",
      }),
      card({
        ...TOOLS,
        kind: "minutes",
        unit: "lost, as reported",
        value: 850,
        verdict: "too_early",
        sample: 4,
        reason: "Work hours are recorded only since today.",
        missing: "21 of the 96 reports gave no time.",
      }),
    ],
  },
};
