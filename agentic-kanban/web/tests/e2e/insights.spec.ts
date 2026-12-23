import { api } from "./fixtures/api";
import { busyReport, tooEarlyReport } from "./fixtures/insightsReport";
import { expect, test } from "./fixtures/seed";
import { AppSettingsPage } from "./pages/AppSettingsPage";
import { InsightsPage } from "./pages/InsightsPage";
import { PhonePage } from "./pages/PhonePage";
import { StudioPage } from "./pages/StudioPage";

test.describe("Insights", () => {
  test("opens with the five numbers and keeps the old tables closed", async ({
    page,
    seed: _seed,
  }) => {
    const insights = new InsightsPage(page);
    await insights.answerWith(busyReport);
    await new StudioPage(page).goto();
    await insights.openFromTopBar();

    await expect(page.getByRole("heading", { name: busyReport.kpis.headline })).toBeVisible();
    await expect(insights.cards).toHaveCount(5);
    // The verdict is in words, not only a colour.
    await expect(insights.card("cost")).toContainText("Better");
    await expect(insights.card("cost")).toContainText("Was $2.40 · target met");
    await expect(insights.card("first_pass")).toContainText("Worse");
    await expect(insights.card("follow_up")).toContainText("Steady");
    await expect(insights.section("Models compared")).toContainText("claude-sonnet-5-6");
    await expect(insights.meaning).toHaveAttribute("href", /guide\/insights-kpis$/);

    const table = page.getByText("Quality by model");
    await expect(table).toBeHidden();
    await insights.details.locator("summary").press("Enter");
    await expect(table).toBeVisible();
  });

  test("the arrow keys read a card's chart day by day", async ({ page, seed: _seed }) => {
    const insights = new InsightsPage(page);
    await insights.answerWith(busyReport);
    await new StudioPage(page).goto();
    await insights.openFromTopBar();

    await insights.chart("speed").focus();
    await expect(insights.card("speed")).toContainText("7 Jan: 28m from 6 tickets");
    await insights.chart("speed").press("ArrowLeft");
    await expect(insights.card("speed")).toContainText("6 Jan: 30m from 6 tickets");
  });

  test("claims neither better nor worse when it is too early", async ({ page, seed: _seed }) => {
    const insights = new InsightsPage(page);
    await insights.answerWith(tooEarlyReport);
    await new StudioPage(page).goto();
    await insights.openFromTopBar();

    await expect(insights.cards).toHaveCount(5);
    await expect(insights.cards.filter({ hasText: "Too early to tell" })).toHaveCount(5);
    await expect(insights.cards.filter({ hasText: /Better|Worse|Was / })).toHaveCount(0);
    await expect(insights.card("first_pass")).toContainText("1 of 2");
  });

  // The server's own report of a board with nothing done.
  test("an empty board says so instead of breaking", async ({ page, seed: _seed }) => {
    const insights = new InsightsPage(page);
    await new StudioPage(page).goto();
    await insights.openFromTopBar();

    await expect(insights.cards).toHaveCount(5);
    await expect(insights.cards.filter({ hasText: "Too early to tell" })).toHaveCount(5);
    await expect(insights.section("What got in the way")).toContainText("Nothing reported.");
  });

  test("fits the phone and is a tap from the director", async ({ page, seed: _seed }) => {
    const phone = new PhonePage(page);
    const insights = new InsightsPage(page);
    await insights.answerWith(busyReport);
    await phone.setViewport(390, 844);
    await phone.goto();
    await expect(page.getByRole("button", { name: "Tickets", exact: true })).toBeVisible();
    await insights.openFromTopBar();
    await expect(insights.cards).toHaveCount(5);
    await insights.expectNoSideScroll();
    await phone.backToDirector();
    await expect(page.getByRole("button", { name: "Tickets", exact: true })).toBeVisible();
  });
});

// Targets are server-wide, so each test clears what it set.
test.describe("Insights targets", () => {
  test.afterEach(() =>
    api.setInsightsTargets({
      cost: null,
      speed: null,
      first_pass: null,
      follow_up: null,
      friction: null,
    }),
  );

  test("are set from the page, kept over a reload and removed again", async ({
    page,
    seed: _seed,
  }) => {
    const studio = new StudioPage(page);
    const insights = new InsightsPage(page);
    const { insights: targets } = new AppSettingsPage(page);
    await studio.goto();
    await insights.openFromTopBar();
    await insights.changeTargets.click();
    await expect(targets.root).toBeVisible();

    await targets.setTarget("Typical time from Doing to Done", "35");
    await targets.setTarget("Passed review the first time", "70");
    await expect
      .poll(() => api.insightsTargets())
      .toMatchObject({ speed: 2100, first_pass: 0.7, cost: null });

    await page.reload();
    await insights.changeTargets.click();
    await expect(targets.target("Passed review the first time")).toHaveValue("70");
    await targets.setTarget("Passed review the first time", "170");
    await expect(targets.root).toContainText("Enter a number from 0 to 100");
    await targets.setTarget("Passed review the first time", "");
    await expect.poll(async () => (await api.insightsTargets()).first_pass).toBeNull();
  });

  test("the empty ones start from the last 7 days", async ({ page, seed: _seed }) => {
    const insights = new InsightsPage(page);
    const { insights: targets } = new AppSettingsPage(page);
    await insights.answerWith(busyReport);
    await new StudioPage(page).goto();
    await insights.openFromTopBar();
    await insights.changeTargets.click();
    await targets.setTarget("Cost of a done ticket", "1.50");
    await targets.fillIn.click();
    await expect
      .poll(() => api.insightsTargets())
      .toEqual({ cost: 1.5, speed: 1740, first_pass: 0.61, follow_up: 0.12, friction: 6 });
  });
});
