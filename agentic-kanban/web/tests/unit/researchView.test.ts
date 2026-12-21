import { describe, expect, test } from "bun:test";
import { sortReportsNewestFirst } from "@/components/ResearchView";

describe("Research report ordering", () => {
  test("lists reports newest first with slug tie-break", () => {
    const reports = [
      { slug: "b", title: "B", updated_at: "2026-12-10T10:00:00Z" },
      { slug: "old", title: "Old", updated_at: "2026-12-01T10:00:00Z" },
      { slug: "a", title: "A", updated_at: "2026-12-18T10:00:00Z" },
      { slug: "c", title: "C", updated_at: "2026-12-10T10:00:00Z" },
    ];
    expect(sortReportsNewestFirst(reports).map((r) => r.slug)).toEqual(["a", "b", "c", "old"]);
    expect(reports.map((r) => r.slug)).toEqual(["b", "old", "a", "c"]);
  });
});
