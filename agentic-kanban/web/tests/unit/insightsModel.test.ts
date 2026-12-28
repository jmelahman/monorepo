import { expect, test } from "bun:test";
import { normalizeInsights } from "@/api/insights";
import {
  COST_COLUMNS,
  COST_WEEK_COLUMNS,
  costTable,
  daily,
  DECISION_COLUMNS,
  decisionTable,
  FRICTION_DAY_COLUMNS,
  FRICTION_FIX_COLUMNS,
  frictionTable,
  harnessDonut,
  kpis,
  layoutColumns,
  MIXED_COLOR,
  modelDonut,
  modelSplitAvailable,
  noLandedText,
  PALETTE,
  QUALITY_COLUMNS,
  qualityTable,
  quota,
  quotaNote,
  reportIsEmpty,
  TIME_COLUMNS,
  timeNotes,
  timeShares,
  timeTable,
  toneStatus,
  UNKNOWN_COLOR,
  unattributedDone,
} from "@/components/insights/insightsModel";
// Shared with the native client's view-model tests.
import fixture from "../../../native/linux/tests/fixtures/insights-redesign.json";

const report = normalizeInsights(fixture.response);
const expected = fixture.expected;

test("palette matches the shared fixture", () => {
  expect(PALETTE).toEqual(expected.palette);
  expect(MIXED_COLOR).toBe(expected.mixed_color);
  expect(UNKNOWN_COLOR).toBe(expected.unknown_color);
});

test("KPIs match the shared fixture, with tone text beside color", () => {
  expect(kpis(report).map((k) => ({ ...k, status: toneStatus(k.tone) }))).toEqual(expected.kpis);
});

test("donuts order by count then ID with Mixed last and leave out unattributed Done", () => {
  expect(harnessDonut(report)).toEqual(expected.harness_donut);
  expect(unattributedDone(report)).toBe(expected.unattributed);
  expect(modelSplitAvailable(report)).toBe(expected.model_split_available);
  expect(modelDonut(report).slices.map((s) => s.id)).toEqual(expected.model_donut_ids);
});

test("daily columns plus unattributed Done reconcile to Done, including zero and partial days", () => {
  const d = daily(report);
  expect(d).toEqual(expected.daily as typeof d);
  expect(d.columns.reduce((a, c) => a + c.total, 0) + unattributedDone(report)).toBe(
    report.throughput.done_tickets,
  );
});

test("time shares and groups match the shared fixture", () => {
  expect(timeShares(report)).toEqual(expected.time.shares);
  expect(timeNotes(report)).toEqual(expected.time.notes);
  expect(TIME_COLUMNS.map(([label]) => label)).toEqual(
    expected.time.columns as (typeof TIME_COLUMNS)[number][0][],
  );
  const table = timeTable(report);
  expect(table?.rows.map((r) => r.cells)).toEqual(expected.time.rows);
  expect(table?.note).toBe(expected.time.note);
  expect(timeShares(normalizeInsights({}))).toEqual([]);
  expect(timeTable(normalizeInsights({}))).toBeNull();
});

test("cost matches the shared fixture", () => {
  const table = costTable(report);
  const plain = (rows: { small: boolean; cells: string[] }[] = []) =>
    rows.map(({ small, cells }) => ({ small, cells }));
  expect({
    columns: COST_COLUMNS.map(([label]) => label),
    rows: plain(table?.rows),
    week_columns: COST_WEEK_COLUMNS.map(([label]) => label),
    week_rows: plain(table?.weekRows),
    notes: table?.notes ?? [],
  }).toEqual(expected.cost as never);
  expect(costTable(normalizeInsights({}))).toBeNull();
});

test("quota matches the shared fixture", () => {
  expect(quota(report)).toEqual(expected.quota);
});

test("layouts match the shared fixture at both widths", () => {
  for (const l of expected.layouts) {
    expect(layoutColumns(l.width)).toEqual({ kpi: l.kpi_columns, chart: l.chart_columns });
  }
});

test("an empty report shows dashes and neutral tones", () => {
  const empty = normalizeInsights({});
  expect(reportIsEmpty(empty)).toBe(true);
  const k = kpis(empty);
  expect(k.slice(1).map((x) => x.value)).toEqual(["—", "—", "—"]);
  expect(k.every((x) => x.tone === "neutral")).toBe(true);
  expect(qualityTable(empty)).toBeNull();
  expect(daily(empty).columns).toEqual([]);
  expect(modelSplitAvailable(empty)).toBe(false);
});

test("small samples stay neutral", () => {
  const r = normalizeInsights({ efficiency: { landed_tickets: 9, timeout_tickets: 9 } });
  expect(kpis(r)[3]?.tone).toBe("neutral");
  r.efficiency.landed_tickets = 10;
  expect(kpis(r)[3]?.tone).toBe("bad");
});

test("90d weekly buckets sum breakdown days", () => {
  const r = normalizeInsights({
    window: { since: "2026-09-18T12:00:00Z" },
    throughput: {
      done_tickets: 5,
      done_breakdown: [
        { day_utc: "2026-09-18", harness: "claude", observed_model: "a", count: 1 },
        { day_utc: "2026-09-20", harness: "codex", observed_model: "b", count: 2 },
        { day_utc: "2026-09-26", harness: "claude", observed_model: "a", count: 2 },
      ],
    },
    trends: {
      bucket: "week",
      buckets: [
        { start: "2026-09-18", days: 7, done_tickets: 3 },
        { start: "2026-09-25", days: 2, done_tickets: 2 },
      ],
    },
  });
  const d = daily(r);
  expect(d.bucket).toBe("week");
  expect(d.columns[0]?.segments).toEqual([
    ["claude", 1],
    ["codex", 2],
  ]);
  expect(d.columns[1]?.segments).toEqual([["claude", 2]]);
  expect(d.columns.every((c) => c.partial)).toBe(true);
});

test("quota rejects resets beyond a week, paces plainly, and marks old readings", () => {
  const r = normalizeInsights({
    generated_at: "2026-12-17T12:00:00Z",
    spend: {
      harnesses: [
        { id: "claude", label: "", weekly_percent: 10, weekly_resets_at: "2026-12-30T12:00:00Z" },
        {
          id: "codex",
          label: "",
          weekly_percent: 10,
          weekly_resets_at: "2026-12-24T00:00:00Z",
          last_seen_at: "2026-12-17T11:45:00Z",
        },
        {
          id: "opencode",
          label: "",
          weekly_percent: 50,
          weekly_resets_at: "2026-12-24T00:00:00Z",
          last_seen_at: "2026-12-17T10:30:00Z",
        },
      ],
    },
  });
  const q = quota(r);
  expect(q[0]?.text).toBe("10% used · pace unavailable");
  expect(q[0]?.stale).toBe(false);
  expect(q[1]?.text).toBe("10% used · 7% elapsed · 3 points ahead");
  expect(q[1]?.ahead).toBe(false);
  expect(q[1]?.stale).toBe(false);
  expect(q[2]?.text).toBe("50% used · 7% elapsed · 43 points ahead · as of 1h 30m ago");
  expect(q[2]?.ahead).toBe(true);
  expect(q[2]?.stale).toBe(true);
  expect(quotaNote(q.slice(0, 2))).toBe("machine-wide · tick = week elapsed");
  expect(quotaNote(q)).toBe("machine-wide · old readings marked · tick = week elapsed");
});

test("the quality table matches the shared fixture", () => {
  expect(QUALITY_COLUMNS.map(([label]) => label)).toEqual(
    expected.quality.columns as (typeof QUALITY_COLUMNS)[number][0][],
  );
  const { rows, note } = expected.quality;
  expect(qualityTable(report)).toEqual({ rows, note });
});

test("no landed tickets reads as a plain sentence", () => {
  const text = (hours: number) => noLandedText(normalizeInsights({ window: { hours } }));
  expect(text(168)).toBe("No tickets landed in 7 days.");
  expect(text(24)).toBe("No tickets landed in 24 hours.");
  expect(text(1)).toBe("No tickets landed in 1 hour.");
});

test("friction tables match the shared fixture", () => {
  expect(FRICTION_DAY_COLUMNS.map(([label]) => label)).toEqual(
    expected.friction.day_columns as (typeof FRICTION_DAY_COLUMNS)[number][0][],
  );
  expect(FRICTION_FIX_COLUMNS.map(([label]) => label)).toEqual(
    expected.friction.fix_columns as (typeof FRICTION_FIX_COLUMNS)[number][0][],
  );
  const table = frictionTable(report);
  expect(table?.dayRows.map((r) => r.cells)).toEqual(expected.friction.day_rows);
  expect(table?.fixRows.map((r) => r.cells)).toEqual(expected.friction.fix_rows);
  expect(table?.note).toBe(expected.friction.note);
  expect(frictionTable(normalizeInsights({}))).toBeNull();
});

test("decisionTable handles empty, few reviewed, enough reviewed, and model separation", () => {
  expect(DECISION_COLUMNS.map(([label]) => label)).toEqual([
    "Use",
    "Calls",
    "In time",
    "p95 time",
    "Accuracy",
  ]);
  expect(decisionTable(normalizeInsights({}))).toBeNull();

  const r = normalizeInsights({
    decision: {
      scope: "server-wide",
      configured_model: "kev-4b",
      min_reviewed: 10,
      calls: 46,
      answered: 44,
      timeouts: 2,
      errors: 2,
      sites: [
        {
          call_site: "finished_triage",
          model: "kev-4b",
          calls: 36,
          answered: 34,
          timeouts: 2,
          errors: 2,
          answered_rate: 34 / 36,
          latency_p95_ms: 1850,
          reviewed: 34,
          correct: 28,
          wrong: 6,
          accuracy: 28 / 34,
        },
        {
          call_site: "error_pretriage",
          model: "kev-4b",
          calls: 6,
          answered: 6,
          answered_rate: 1,
          latency_p95_ms: 420,
          reviewed: 4,
          correct: 3,
          wrong: 1,
          accuracy: 0.75,
        },
        {
          call_site: "checkin_worker_state",
          model: "kev-4b",
          calls: 4,
          answered: 4,
          answered_rate: 1,
          latency_p95_ms: 1200,
          reviewed: 0,
        },
      ],
      other_models: [
        {
          call_site: "finished_triage",
          model: "kev-0.8b",
          calls: 12,
          answered: 12,
          reviewed: 12,
          correct: 6,
          wrong: 6,
          accuracy: 0.5,
        },
      ],
    },
  });

  expect(reportIsEmpty(r)).toBe(false);
  const table = decisionTable(r);
  expect(table).not.toBeNull();
  expect(table?.take).toBe("kev-4b · server-wide");
  expect(table?.rows).toEqual([
    {
      key: "finished_triage/kev-4b",
      small: false,
      cells: ["Finished work", "36", "94%", "1.9s", "82% of 34 reviewed"],
    },
    {
      key: "error_pretriage/kev-4b",
      small: true,
      cells: ["Error alerts", "6", "100%", "420ms", "too few reviewed (4)"],
    },
    {
      key: "checkin_worker_state/kev-4b",
      small: true,
      cells: ["Long-running check-ins", "4", "100%", "1.2s", "too few reviewed"],
    },
  ]);
  expect(table?.note).toContain("Earlier models are kept separate");
  expect(table?.note).toContain("Timeouts and errors are excluded from accuracy.");

  const withUnknown = normalizeInsights({
    decision: {
      scope: "server-wide",
      min_reviewed: 10,
      calls: 13,
      answered: 12,
      timeouts: 1,
      errors: 1,
      sites: [
        {
          call_site: "finished_triage",
          model: "kev-4b",
          calls: 12,
          answered: 12,
          answered_rate: 1,
          latency_p95_ms: 900,
          reviewed: 12,
          correct: 10,
          wrong: 2,
          accuracy: 10 / 12,
        },
      ],
      other_models: [
        {
          call_site: "finished_triage",
          model: "unknown model",
          calls: 1,
          answered: 0,
          timeouts: 1,
          errors: 1,
          answered_rate: 0,
          latency_p95_ms: 30000,
          reviewed: 0,
        },
      ],
    },
  });
  const uTable = decisionTable(withUnknown);
  expect(uTable?.take).toBe("kev-4b · server-wide");
  expect(uTable?.rows).toEqual([
    {
      key: "finished_triage/kev-4b",
      small: false,
      cells: ["Finished work", "12", "100%", "900ms", "83% of 12 reviewed"],
    },
    {
      key: "finished_triage/unknown model",
      small: true,
      cells: ["Finished work (unknown model)", "1", "0%", "30.0s", "too few reviewed"],
    },
  ]);
  expect(uTable?.note).toContain("Timeouts and errors are excluded from accuracy.");
  expect(uTable?.note).not.toContain("Earlier models are kept separate");
});
