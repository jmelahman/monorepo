import { expect, type Locator, type Page } from "@playwright/test";
import { API_VERSION_HEADER, WEB_API_VERSION } from "../../../src/api/apiVersion";

// The Insights page: a tab on the desktop, a screen of its own on the phone.
export class InsightsPage {
  readonly heading: Locator;
  readonly cards: Locator;
  readonly details: Locator;
  readonly changeTargets: Locator;
  readonly meaning: Locator;

  constructor(readonly page: Page) {
    this.heading = page.getByRole("heading", { name: "Insights", exact: true });
    this.cards = page.locator("[data-kpi]");
    this.details = page.locator("details", { hasText: "full tables" });
    this.changeTargets = page.getByRole("button", { name: "Change the targets" });
    this.meaning = page.getByRole("link", { name: "What these numbers mean" });
  }

  // answerWith serves a made-up report in place of the server's own.
  async answerWith(report: unknown) {
    await this.page.route(/\/api\/insights\?/, (route) =>
      route.fulfill({ json: report, headers: { [API_VERSION_HEADER]: String(WEB_API_VERSION) } }),
    );
  }

  async openFromTopBar() {
    await this.page.getByRole("button", { name: "Insights", exact: true }).click();
    await expect(this.heading).toBeVisible();
  }

  card(id: string): Locator {
    return this.page.locator(`[data-kpi="${id}"]`);
  }

  chart(id: string): Locator {
    return this.card(id).getByRole("img");
  }

  section(title: string): Locator {
    return this.page.locator("section", {
      has: this.page.getByRole("heading", { name: title, exact: true }),
    });
  }

  // expectNoSideScroll checks nothing is wider than the page.
  async expectNoSideScroll() {
    await expect
      .poll(() =>
        this.heading.evaluate((el) => {
          const box = el.closest(".overflow-auto")!;
          return box.scrollWidth - box.clientWidth;
        }),
      )
      .toBe(0);
  }
}
