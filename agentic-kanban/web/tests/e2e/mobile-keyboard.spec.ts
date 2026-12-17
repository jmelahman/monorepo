import { expect, test } from "./fixtures/seed";
import { AppSettingsPage } from "./pages/AppSettingsPage";
import { PhonePage } from "./pages/PhonePage";
import { SoftKeyboard } from "./pages/SoftKeyboard";

// The session UI must shrink to the visual viewport so the soft keyboard
// never covers the bottom of the terminal (where the agent's prompt is).
// See REGRESSIONS.md: "Soft keyboard covers the terminal".

const KEYBOARD = 340;

test.describe("Mobile / soft keyboard", () => {
  test("phone ticket drill-in stays above the keyboard", async ({ page, seed }) => {
    const keyboard = new SoftKeyboard(page);
    await keyboard.install();
    const phone = new PhonePage(page);
    await phone.setViewport(375, 812);
    await phone.goto();
    await phone.openTickets();
    await phone.openTicket(seed.ticket.id);

    await keyboard.expectFills(phone.ticketPane);
    await keyboard.open(KEYBOARD);
    await keyboard.expectClears(phone.ticketPane, KEYBOARD);
    await keyboard.close();
    await keyboard.expectFills(phone.ticketPane);
  });

  test("a notification-opened ticket stays above the keyboard", async ({ page, seed }) => {
    const keyboard = new SoftKeyboard(page);
    await keyboard.install();
    const phone = new PhonePage(page);
    await phone.setViewport(375, 812);
    await phone.gotoTicketLink(seed.board.id, seed.ticket.id);
    await expect(phone.ticketPane).toBeVisible();

    await keyboard.expectFills(phone.ticketPane);
    await keyboard.open(KEYBOARD);
    await keyboard.expectClears(phone.ticketPane, KEYBOARD);
    await keyboard.close();
    await keyboard.expectFills(phone.ticketPane);
  });

  test("zooming in doesn't shrink the session view", async ({ page, seed }) => {
    const keyboard = new SoftKeyboard(page);
    await keyboard.install();
    const phone = new PhonePage(page);
    await phone.setViewport(375, 812);
    await phone.goto();
    await phone.openTickets();
    await phone.openTicket(seed.ticket.id);

    await keyboard.expectFills(phone.ticketPane);
    await keyboard.zoom(1.5);
    // Zoom reports a shorter visual viewport with nothing covering the page;
    // shrinking to it would leave a dead band the user can't scroll to.
    await keyboard.expectFills(phone.ticketPane);
  });

  test("dialogs stay above the keyboard", async ({ page }) => {
    const keyboard = new SoftKeyboard(page);
    await keyboard.install();
    const settings = new AppSettingsPage(page);
    await page.setViewportSize({ width: 375, height: 812 });
    await settings.open();

    await keyboard.open(KEYBOARD);
    await keyboard.expectClears(settings.dialog, KEYBOARD);
  });
});
