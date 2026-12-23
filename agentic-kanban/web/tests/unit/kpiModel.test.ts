import { describe, expect, test } from "bun:test";
import { type InsightsKpi, normalizeInsights } from "@/api/insights";
import {
  boldParts,
  comparedText,
  inTheWay,
  kpiNumber,
  kpiSpark,
  kpiWas,
  kpiWhy,
  models,
  quotaPace,
  timeUse,
} from "@/components/insights/kpiModel";
import {
  parseTarget,
  TARGET_FIELDS,
  targetsFrom,
  targetText,
} from "@/components/settings/insightsTargets";

const kpi = (over: Partial<InsightsKpi> = {}): InsightsKpi => ({
  id: "speed",
  title: "Getting faster?",
  kind: "seconds",
  unit: "typical Doing to Done",
  value: 1740,
  previous: 2280,
  target: null,
  target_met: null,
  verdict: "better",
  direction: "down",
  reason: "",
  sample: 40,
  previous_sample: 38,
  sample_needed: 10,
  hits: null,
  coverage: { note: "" },
  points: [],
  ...over,
});

const report = (over: Record<string, unknown> = {}, compared = true) =>
  normalizeInsights({
    window: { hours: 168 },
    generated_at: "2026-03-10T12:00:00Z",
    kpis: {
      headline: "",
      lines: [],
      note: "",
      period: { compared, done_tickets: 40, previous_done_tickets: compared ? 38 : 0 },
      cards: [],
    },
    ...over,
  });

describe("cards", () => {
  test("show the value, the earlier one and the target", () => {
    expect(kpiNumber(kpi())).toBe("29m");
    expect(kpiWas(kpi(), true)).toBe("Was 38m · no target yet");
    expect(kpiWas(kpi({ target: 2100, target_met: true }), true)).toBe("Was 38m · target met");
    expect(kpiWas(kpi({ target: 1200, target_met: false }), false)).toBe("Target not met");
    expect(kpiNumber(kpi({ value: null }))).toBe("–");
  });

  test("a rate over too few tickets is given as the count", () => {
    const few = kpi({ kind: "rate", value: 0.5, hits: 1, sample: 2 });
    expect(kpiNumber(few)).toBe("1 of 2");
    expect(kpiNumber({ ...few, hits: 6, sample: 12 })).toBe("50%");
  });

  test("no earlier value from too few tickets, or without a full earlier period", () => {
    expect(kpiWas(kpi({ previous_sample: 3 }), true)).toBe("No target yet");
    expect(kpiWas(kpi(), false)).toBe("No target yet");
  });

  test("a sum of minutes is never set against a target per hour worked", () => {
    const sum = kpi({
      kind: "minutes",
      value: 2520,
      previous: 5,
      target: 5,
      points: [{ start: "2026-03-09T00:00:00Z", value: 4, sample: 12 }],
    });
    expect(kpiNumber(sum)).toBe("42h");
    expect(kpiWas(sum, true)).toBe("");
    expect(kpiSpark(sum)?.target).toBeNull();
    expect(kpiSpark(sum)?.points[0]?.text).toBe("9 Mar: 4m from 12 work hours");
  });

  test("what is missing is told beside the reason", () => {
    const k = kpi({ reason: "Same sizes compared.", coverage: { note: "3 have no price." } });
    expect(kpiWhy(k)).toBe("Same sizes compared. 3 have no price.");
  });

  test("a day without enough is a gap in the line, and says so", () => {
    const spark = kpiSpark(
      kpi({
        target: 3000,
        points: [
          { start: "2026-03-08T00:00:00Z", value: 2400, sample: 1 },
          { start: "2026-03-09T00:00:00Z", value: null, sample: 0 },
        ],
      }),
    );
    expect(spark?.points.map((p) => p.text)).toEqual([
      "8 Mar: 40m from 1 ticket",
      "9 Mar: too little to show",
    ]);
    // The target line stays inside the chart.
    expect(spark?.max).toBeGreaterThan(3000);
    expect(kpiSpark(kpi())).toBeNull();
  });
});

test("the summary's figures and lead-ins are bold", () => {
  const bold = (s: string) =>
    boldParts(s)
      .filter((p) => p.bold)
      .map((p) => p.text);
  expect(bold("169 done, up from 126. 60% right the first time.")).toEqual(["169", "60%"]);
  expect(bold("In the way: waiting for review.")).toEqual(["In the way:"]);
  const line = "Too early to tell: cost and speed.";
  expect(
    boldParts(line)
      .map((p) => p.text)
      .join(""),
  ).toBe(line);
});

test("the period says what it is compared with", () => {
  expect(comparedText(report())).toBe("compared with the 7 days before");
  expect(comparedText(report({}, false))).toBe("nothing earlier to compare with");
  // A server older than the KPIs sends none.
  expect(normalizeInsights({}).kpis).toBeNull();
  expect(comparedText(normalizeInsights({}))).toBe("");
});

describe("where the time goes", () => {
  const summary = (tickets: number, parts: Record<string, number>) => ({
    tickets,
    total_seconds: Object.values(parts).reduce((a, b) => a + b, 0),
    parts: {
      queued_seconds: 0,
      job_seconds: 0,
      waiting_seconds: 0,
      review_seconds: 0,
      working_seconds: 0,
      unknown_seconds: 0,
      ...parts,
    },
  });
  const now = summary(40, { review_seconds: 40, queued_seconds: 30, working_seconds: 30 });
  const before = summary(38, { review_seconds: 45, working_seconds: 55 });

  test("names the biggest wait and the one that grew", () => {
    const t = timeUse(report({ time: { all: now, previous: before } }));
    expect(t?.take).toBe(
      "The biggest recorded wait is for review. Waiting in the job queue grew from nothing to 30%.",
    );
    expect(t?.rows.map((r) => r.label)).toEqual(["Last 7 days", "7 days before"]);
    expect(t?.fine).toBe("");
  });

  test("claims no growth when it may only be better recording", () => {
    const patchy = summary(38, { review_seconds: 30, working_seconds: 10, unknown_seconds: 60 });
    const t = timeUse(report({ time: { all: now, previous: patchy } }));
    expect(t?.take).toBe("The biggest recorded wait is for review.");
  });

  test("without a full earlier period, shows only this one", () => {
    const few = summary(3, { review_seconds: 50, unknown_seconds: 50 });
    const t = timeUse(report({ time: { all: few, previous: before } }, false));
    expect(t?.rows).toHaveLength(1);
    expect(t?.take).toBe("The biggest recorded wait is for review.");
    expect(t?.fine).toBe(
      "From 3 tickets. More than half of the time isn't recorded, so the other parts are at least this large. The earlier period appears here once there is a full one.",
    );
    expect(timeUse(report())).toBeNull();
  });
});

describe("models compared", () => {
  const quality = (rows: [string, number, number][]) => ({
    models: rows.map(([model, reviewed, first]) => ({
      model,
      attribution: "observed",
      reviewed_tickets: reviewed,
      first_pass_tickets: first,
    })),
  });

  test("leaves out tiny samples and marks small ones", () => {
    const m = models(
      report({
        quality: quality([
          ["a", 40, 20],
          ["b", 8, 7],
          ["c", 4, 4],
        ]),
        time: {
          groups: [
            { board_id: 1, board: "shop", model: "a", size: "S", median_seconds: 600, tickets: 20 },
            { board_id: 2, board: "docs", model: "b", size: "S", median_seconds: 60, tickets: 2 },
            { board_id: 1, board: "shop", model: "a", size: "L", median_seconds: 9e4, tickets: 9 },
          ],
        },
        cost: { groups: [{ model: "a", size: "S", median_usd: 1.5, priced_tickets: 18 }] },
      }),
    );
    expect(m?.rows.map((r) => [r.model, r.firstPass.text, r.firstPass.few])).toEqual([
      ["a", "50%", false],
      ["b", "88%", true],
    ]);
    // Times come from one board, so b's time on another isn't set against a's.
    expect(m?.rows.map((r) => r.time?.text ?? null)).toEqual(["10m", null]);
    expect(m?.board).toBe("shop");
    expect(m?.rows[0]?.cost?.text).toBe("$1.50");
    expect(m?.take).toStartWith("No clear winner yet: b ");
    expect(m?.fine).toContain("Left out: 1 model with fewer than 5 reviewed tickets.");
  });

  test("names a winner only with enough tickets and a clear lead", () => {
    const take = (rows: [string, number, number][]) =>
      models(report({ quality: quality(rows) }))?.take;
    expect(
      take([
        ["a", 40, 36],
        ["b", 40, 20],
      ]),
    ).toBe("a is right the first time most often.");
    expect(
      take([
        ["a", 40, 21],
        ["b", 40, 20],
      ]),
    ).toStartWith("No clear winner:");
    expect(take([["a", 4, 4]])).toBeUndefined();
  });
});

describe("what got in the way", () => {
  test("ranks causes, counts untimed reports and splits the fixes", () => {
    const fix = (ticket: string, before: number, after: number, status = "too_early") => ({
      ticket,
      title: ticket,
      board_id: 1,
      status,
      before: { reports: before },
      after: { reports: after },
    });
    const w = inTheWay(
      report({
        friction: {
          days: [
            {
              reports: 9,
              unestimated_reports: 3,
              minutes: 300,
              categories: [
                { category: "tooling", minutes: 100 },
                { category: "environment", minutes: 180 },
                { category: "spec", minutes: 20 },
                { category: "review", minutes: 0 },
              ],
            },
          ],
          fixes: [
            fix("q1", 9, 0),
            fix("bad", 2, 4),
            fix("q2", 6, 0),
            fix("q3", 1, 0, "no_recurrence"),
          ],
        },
      }),
    );
    expect(w?.take).toBe(
      "Machine setup and tools cost the most: nearly all of the 5 hours reported lost.",
    );
    expect(w?.causes.map((c) => [c.name, c.text])).toEqual([
      ["Machine and setup", "3h"],
      ["Tools", "1h 40m"],
      ["Unclear tickets", "20m"],
    ]);
    expect(w?.causesFine).toBe("3 of 9 reports gave no time, so the real loss is higher.");
    expect(w?.fixes.map((f) => [f.title, f.stopped])).toEqual([
      ["bad", false],
      ["q1", true],
      ["q2", true],
    ]);
    expect(w?.fixesFine).toBe(
      "1 more fix landed and is quiet so far. 2 of the quiet ones have seen too little recorded work to be sure.",
    );
    expect(inTheWay(report())).toBeNull();
  });
});

test("quota says how it will last, and turns hot when well ahead", () => {
  const day = 86_400_000;
  const at = (days: number) =>
    new Date(Date.parse("2026-03-10T12:00:00Z") + days * day).toISOString();
  const rows = quotaPace(
    report({
      spend: {
        harnesses: [
          { id: "claude", label: "Claude", weekly_percent: 40, weekly_resets_at: at(3.5) },
          { id: "codex", label: "Codex", weekly_percent: 93, weekly_resets_at: at(3.5) },
          { id: "opencode", label: "OpenCode", weekly_percent: 60, weekly_resets_at: at(-1) },
          { id: "other", label: "Other", weekly_percent: null },
        ],
      },
    }),
  );
  expect(rows.map((q) => [q.text, q.hot])).toEqual([
    ["Lasts the week at this pace", false],
    ["Nearly used up", true],
    ["The week has started again since", false],
  ]);
});

describe("targets", () => {
  const field = (id: string) => TARGET_FIELDS.find((f) => f.id === id)!;
  const none = { cost: null, speed: null, first_pass: null, follow_up: null, friction: null };

  test("are typed in plain units", () => {
    expect(parseTarget(field("speed"), "35")).toBe(2100);
    expect(parseTarget(field("first_pass"), "70")).toBe(0.7);
    expect(targetText(field("first_pass"), 0.7)).toBe("70");
    expect(targetText(field("speed"), null)).toBe("");
    expect(parseTarget(field("cost"), " ")).toBeNull();
  });

  test("refuse what the server would", () => {
    for (const [id, text] of [
      ["cost", "0"],
      ["speed", "0"],
      ["first_pass", "101"],
      ["friction", "61"],
      ["cost", "-1"],
      ["cost", "a"],
    ]) {
      expect(parseTarget(field(id!), text!)).toBeUndefined();
    }
    expect(parseTarget(field("follow_up"), "0")).toBe(0);
  });

  test("start from the current values, without touching those set", () => {
    const cards = [
      kpi({ id: "cost", kind: "usd", value: 1.437 }),
      kpi({ id: "speed", value: 1750 }),
      kpi({ id: "first_pass", kind: "rate", value: 0.604, sample: 4 }),
      kpi({ id: "friction", kind: "minutes", value: 2520 }),
    ];
    expect(targetsFrom(cards, { ...none, speed: 60 })).toEqual({ cost: 1.44 });
  });
});
