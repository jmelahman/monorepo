import { expect, test } from "bun:test";
import type { ModelComparison } from "@/api/modelInsights";
import {
  comparisonGroups,
  distributionText,
  elapsed,
  workerModelText,
} from "@/components/modelInsightsPresentation";

test("worker distinguishes pending, missing, delayed and mixed observations", () => {
  expect(workerModelText(undefined, "requested", true)).toBe(
    "Requested: requested · Observed: Loading…",
  );
  expect(workerModelText()).toBe("Requested: Unavailable · Observed: Unavailable");
  const base = { harness: "codex", requested_model: "requested", observed_models: [] };
  expect(workerModelText(base)).toBe("Requested: requested · Observed: Not observed");
  expect(workerModelText({ ...base, observed_models: ["runtime"] })).toBe(
    "Requested: requested · Observed: runtime",
  );
  expect(workerModelText({ ...base, observed_models: ["a", "b"] })).toContain(
    "Observed: a, b (mixed)",
  );
});

test("missing and zero distributions render differently", () => {
  expect(distributionText({ n: 0 })).toBe("— / — (n=0)");
  expect(distributionText({ n: 2, median: 0, p90: 60 })).toBe("0s / 1m (n=2)");
  expect(elapsed(undefined)).toBe("—");
});

test("category selection preserves separate boards, mixed rows and server order", () => {
  const groups = [
    { board_id: 1, task_category: "bug", observed_model: "b" },
    { board_id: 1, task_category: "bug", mixed_model: true },
    { board_id: 2, task_category: "bug", observed_model: "a" },
    { board_id: 1, task_category: "feature", observed_model: "a" },
  ] as ModelComparison[];
  expect(comparisonGroups([], "bug")).toEqual([]);
  expect(comparisonGroups(groups, "bug")).toEqual(groups.slice(0, 3));
  expect(comparisonGroups(groups, "")).toEqual(groups);
});
