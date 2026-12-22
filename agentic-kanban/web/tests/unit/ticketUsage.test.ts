import { describe, expect, test } from "bun:test";
import type { TicketUsage, UsageTotals } from "@/api/client";
import { costText, usageNotes, usageRows } from "@/components/studio/ticketUsage";

const totals = (over: Partial<UsageTotals> = {}): UsageTotals => ({
  input_tokens: 0,
  cache_read_tokens: 0,
  cache_write_tokens: 0,
  output_tokens: 0,
  reasoning_tokens: 0,
  cost_usd: null,
  unpriced_tokens: 0,
  ...over,
});

const usage = (over: Partial<TicketUsage> = {}): TicketUsage => ({
  known: "full",
  note: "",
  attempts: 2,
  running: false,
  backfilled: false,
  total: totals(),
  work: { ...totals(), models: [] },
  reviews: { ...totals(), models: [] },
  prices_checked: "2026-12-22",
  ...over,
});

// The Linux app has the same cases in native/linux/src/api/ticket_usage.rs.
describe("ticket usage", () => {
  test("rows keep reviews apart and never price a model without a price", () => {
    const opus = totals({ input_tokens: 1500, cache_read_tokens: 2_000_000, cost_usd: 6.2 });
    const free = totals({ output_tokens: 40, unpriced_tokens: 40 });
    const rows = usageRows(
      usage({
        total: totals({
          input_tokens: 1500,
          output_tokens: 40,
          cost_usd: 6.2,
          unpriced_tokens: 40,
        }),
        work: { ...opus, models: [{ model: "claude-opus-5-6", ...opus }] },
        reviews: { ...free, models: [{ model: "", ...free }] },
      }),
    );
    expect(rows.map((r) => [r.label, r.total, r.cost])).toEqual([
      ["Whole ticket", true, "at least $6.20"],
      ["Work", true, "$6.20"],
      ["claude-opus-5-6", false, "$6.20"],
      ["Automatic reviews", true, "no list price"],
      ["unknown model", false, "no list price"],
    ]);
    expect(rows[2]!.tokens).toEqual(["1.5k", "2.0M", "0", "0"]);
  });

  test("a partly known ticket costs at least its figure", () => {
    const t = totals({ cost_usd: 0.004 });
    expect(costText(t, false)).toBe("$0.0040");
    const u = usage({ known: "partial", note: "Partly known.", total: t });
    expect(usageRows(u)[0]!.cost).toBe("at least $0.0040");
    expect(usageNotes(u)[0]).toBe("Partly known.");
    expect(usageNotes(u).at(-1)).toContain("not what you pay");
  });

  test("an unknown ticket has no figures", () => {
    const u = usage({ known: "unknown", note: "The logs are gone." });
    expect(usageRows(u)).toEqual([]);
    expect(usageNotes(u)).toEqual(["The logs are gone."]);
  });
});
