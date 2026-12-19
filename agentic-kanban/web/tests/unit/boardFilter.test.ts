import { describe, expect, test } from "bun:test";
import {
  activeFilterCount,
  collectBoardFilterOptions,
  filterSummaryLabel,
  reporterKind,
  reporterMatches,
  specificReporterOptions,
  ticketMatchesFilters,
  ticketMatchesSearch,
} from "@/components/studio/boardFilter";

describe("board filters", () => {
  test("classifies user vs agent and staff reporters", () => {
    expect(reporterKind("user")).toBe("user");
    expect(reporterKind("jamison")).toBe("user");
    expect(reporterKind("director")).toBe("agent");
    expect(reporterKind("staff")).toBe("agent");
    expect(reporterKind("worker")).toBe("agent");
    expect(reporterKind("auto-review")).toBe("agent");
    expect(reporterKind("scout", ["scout"])).toBe("agent");
  });

  test("matches reporter filters", () => {
    expect(reporterMatches("user", "all")).toBe(true);
    expect(reporterMatches("director", "")).toBe(true);
    expect(reporterMatches("user", "user")).toBe(true);
    expect(reporterMatches("director", "user")).toBe(false);
    expect(reporterMatches("director", "agent")).toBe(true);
    expect(reporterMatches("staff", "agent")).toBe(true);
    expect(reporterMatches("worker", "agent")).toBe(true);
    expect(reporterMatches("scout", "agent", ["scout"])).toBe(true);
    expect(reporterMatches("scout", "scout")).toBe(true);
    expect(reporterMatches("worker", "director")).toBe(false);
  });

  test("matches label and reporter together", () => {
    const ticket = { labels: ["bug", "performance"], reporter: "scout" };
    expect(ticketMatchesFilters(ticket, { label: "all", reporter: "all" })).toBe(true);
    expect(ticketMatchesFilters(ticket, { label: "bug", reporter: "agent" }, ["scout"])).toBe(true);
    expect(ticketMatchesFilters(ticket, { label: "BUG", reporter: "agent" }, ["scout"])).toBe(true);
    expect(ticketMatchesFilters(ticket, { label: "feature", reporter: "all" })).toBe(false);
    expect(ticketMatchesFilters(ticket, { label: "all", reporter: "user" }, ["scout"])).toBe(false);
  });

  test("searches title, body, slug and full ID, ignoring case and outer whitespace", () => {
    const ticket = {
      id: 1014,
      title: "Résumé card",
      body: "Refresh the Queue",
      slug: "board-task",
    };
    for (const query of [" RÉSUMÉ ", "the QUEUE", "BOARD-TASK", "#1014", "1014", "", "   "]) {
      expect(ticketMatchesSearch(ticket, query)).toBe(true);
    }
    for (const query of ["#101", "014", "#1015", "missing"]) {
      expect(ticketMatchesSearch(ticket, query)).toBe(false);
    }
  });

  test("drops pseudo reporter filters from dynamic options", () => {
    expect(specificReporterOptions(["director", "user", "agent", "Agents", "scout"])).toEqual([
      "director",
      "scout",
    ]);
  });

  test("collects distinct sorted options", () => {
    expect(
      collectBoardFilterOptions([
        { labels: ["bug", "feature"], reporter: "director" },
        { labels: ["BUG"], reporter: "user" },
      ]),
    ).toEqual({ labels: ["bug", "BUG", "feature"], reporters: ["director", "user"] });
  });

  test("summarizes the composite filter button", () => {
    expect(activeFilterCount(["all", "all", "all"])).toBe(0);
    expect(activeFilterCount(["12", "all", ""])).toBe(1);
    expect(activeFilterCount(["12", "bug", "agent"])).toBe(3);
    expect(filterSummaryLabel(0)).toBe("Filters");
    expect(filterSummaryLabel(2)).toBe("Filters · 2");
  });
});
