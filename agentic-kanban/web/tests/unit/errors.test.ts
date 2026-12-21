import { expect, test } from "bun:test";
import { ApiError, isPreparing } from "../../src/api/errors";

test("only a 503 that says preparing counts as preparing", () => {
  const body = '{"error":"Insights report is being prepared","status":"preparing"}';
  expect(isPreparing(new ApiError(503, "x", body))).toBe(true);
  expect(isPreparing(new ApiError(500, "x", body))).toBe(false);
  expect(isPreparing(new ApiError(503, "x", '{"error":"down"}'))).toBe(false);
  expect(isPreparing(new ApiError(503, "x", "<html>Bad gateway</html>"))).toBe(false);
  expect(isPreparing(new Error("x"))).toBe(false);
});
