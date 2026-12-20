import { expect, test } from "bun:test";
import { workerModelText } from "@/components/modelInsightsPresentation";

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
