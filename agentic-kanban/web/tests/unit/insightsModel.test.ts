import { expect, test } from "bun:test";
import { normalizeInsights } from "@/api/insights";
import {
  daily,
  harnessDonut,
  harnessQualityRows,
  kpis,
  layoutColumns,
  MIXED_COLOR,
  modelDonut,
  modelSplitAvailable,
  PALETTE,
  quota,
  reportIsEmpty,
  review,
  sortHarnessQualityRows,
  stages,
  toneStatus,
  UNKNOWN_COLOR,
  unattributedDone,
  versionControlRows,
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

test("version control rows match the shared fixture", () => {
  expect(versionControlRows(report)).toEqual(expected.version_control);
  expect(versionControlRows(normalizeInsights({}))).toEqual([]);
});

test("stages, review and quota match the shared fixture", () => {
  expect(stages(report)).toEqual(expected.stages);
  expect(review(report)).toEqual(expected.review);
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
  const qualityOnly = normalizeInsights({
    harness_quality: { harnesses: [{ harness: "opencode", landed_tickets: 0 }] },
  });
  expect(reportIsEmpty(qualityOnly)).toBe(false);
  const k = kpis(empty);
  expect(k.slice(1).map((x) => x.value)).toEqual(["—", "—", "—"]);
  expect(k.every((x) => x.tone === "neutral")).toBe(true);
  expect(review(empty)).toBeNull();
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

test("review splits timeouts from other errors and drops empty outcomes", () => {
  const r = normalizeInsights({
    quality_loop: {
      auto_review_rounds: 10,
      auto_review_lgtm: 6,
      auto_review_changes_needed: 0,
      auto_review_errors: 4,
      auto_review_timeouts: 4,
    },
  });
  expect(review(r)?.segments.map((s) => s.label)).toEqual(["LGTM", "Timed out"]);
});

test("quota rejects resets beyond a week and paces valid ones", () => {
  const r = normalizeInsights({
    generated_at: "2026-12-17T12:00:00Z",
    spend: {
      harnesses: [
        { id: "claude", label: "", weekly_percent: 10, weekly_resets_at: "2026-12-30T12:00:00Z" },
        { id: "codex", label: "", weekly_percent: 10, weekly_resets_at: "2026-12-24T00:00:00Z" },
      ],
    },
  });
  const q = quota(r);
  expect(q[0]?.text).toBe("10% used · pace unavailable");
  expect(q[1]?.text).toBe("10% used · ~7% elapsed (12h) · +3 pp");
  expect(q[1]?.ahead).toBe(false);
});

test("harness quality rows match the shared fixture", () => {
  expect(harnessQualityRows(report)).toEqual(
    expected.harness_quality as ReturnType<typeof harnessQualityRows>,
  );
  const empty = harnessQualityRows(normalizeInsights({}));
  expect(empty).toEqual([]);
});

test("harness quality sorting keeps unknown values last", () => {
  const rows = harnessQualityRows(report);
  const byLanded = sortHarnessQualityRows(rows, "landed", "desc");
  expect(byLanded.map((r) => r.landed)).toEqual([6, 4, 2, 2, 0]);
  const byFirstPass = sortHarnessQualityRows(rows, "first_pass", "asc");
  expect(byFirstPass[byFirstPass.length - 1]?.first_pass_rate).toBeNull();
  const flat = [...rows, { ...rows[0]!, id: "null-active", active_seconds: null }];
  const byActive = sortHarnessQualityRows(flat, "active", "asc");
  expect(byActive[0]?.active_seconds).not.toBeNull();
  expect(byActive[byActive.length - 1]?.id).toBe("null-active");
});

test("churn-by-size sorting follows the bucket totals shown in the column", () => {
  const base = harnessQualityRows(report)[0]!;
  const bucket = base.churn_by_size.small;
  const row = (id: string, reviewChurn: number, bucketChurn: number, bucketTickets: number) => ({
    ...base,
    id,
    review_churn: reviewChurn,
    churn_by_size: {
      small: { ...bucket, tickets: bucketTickets, review_churn: bucketChurn },
      medium: { ...bucket, tickets: 0, review_churn: 0 },
      large: { ...bucket, tickets: 0, review_churn: 0 },
    },
  });
  const rows = [row("overall-only", 100, 1, 1), row("bucket-heavy", 0, 4, 3)];
  const sorted = sortHarnessQualityRows(rows, "size_churn", "desc");
  expect(sorted.map((r) => r.id)).toEqual(["bucket-heavy", "overall-only"]);
});

test("harness quality sorting keeps each harness's model rows adjacent", () => {
  const rows = harnessQualityRows(report);
  const sorted = sortHarnessQualityRows(rows, "label", "desc");
  expect(sorted.map((r) => `${r.depth}:${r.harness}`)).toEqual([
    "0:opencode",
    "1:opencode",
    "0:codex",
    "1:codex",
    "0:claude",
  ]);
  for (let i = 0; i < sorted.length; i++) {
    if (sorted[i]?.depth === 1) {
      const parent = sorted[i - 1];
      expect(parent?.depth).toBe(0);
      expect(parent?.harness).toBe(sorted[i]?.harness);
    }
  }
});
