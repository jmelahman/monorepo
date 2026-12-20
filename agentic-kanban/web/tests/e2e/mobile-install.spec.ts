import { test, expect } from "./fixtures/seed";
import { AppSettingsPage } from "./pages/AppSettingsPage";
import { PhonePage } from "./pages/PhonePage";

// Installable app + Web Push. Actually subscribing needs a real push service
// (headless Chromium has none), so these cover what the browser needs to
// offer install and how a notification link lands.

test.describe("Mobile / install and notifications", () => {
  test("serves a manifest, its icons and an active service worker", async ({ page }) => {
    const settings = new AppSettingsPage(page);
    await settings.open();
    await settings.expectInstallable();
    await settings.expectServiceWorkerActive();
  });

  test("a notification's link opens that ticket's session", async ({ page, seed }) => {
    const phone = new PhonePage(page);
    await phone.setViewport(375, 812);
    await phone.gotoTicketLink(seed.board.id, seed.ticket.id);

    await expect(phone.ticketPane).toBeVisible();
    await expect(phone.ticketPane).toContainText(seed.ticket.title);
    // The parameters are consumed, so a reload doesn't reopen the ticket.
    await expect(page).toHaveURL(/\/$/);
  });
});
