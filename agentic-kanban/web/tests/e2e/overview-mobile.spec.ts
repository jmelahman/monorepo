import { test, expect } from "./fixtures/seed";
import { PhonePage } from "./pages/PhonePage";

// Phone ticket list: PhoneStudio stays the phone's home screen with its
// composer; Tickets opens a clean list that drills into the same full-screen
// ticket pane as desktop.

test.describe("Phone / ticket list", () => {
  test("home keeps the director composer and opens the ticket list", async ({ page, seed }) => {
    const phone = new PhonePage(page);
    await phone.setViewport(375, 812);
    await phone.goto();

    const composer = page.getByRole("textbox", { name: "Talk to the director" });
    await expect(composer).toBeVisible();
    await composer.fill("keep this draft");
    await phone.openTickets();
    await expect(phone.ticketRow(seed.ticket.id)).toBeVisible();

    await phone.backToDirector();
    await expect(composer).toBeVisible();
    await expect(composer).toHaveValue("keep this draft");
  });

  test("new ticket button creates a ticket and opens its full-screen ticket pane", async ({
    page,
    seed,
  }) => {
    const phone = new PhonePage(page);
    await phone.setViewport(375, 812);
    await phone.goto();
    await phone.openTickets();
    await expect(phone.ticketRow(seed.ticket.id)).toBeVisible();

    await phone.newTicketButton.click();
    await phone.newTicketModal.expectOpen();
    await phone.newTicketModal.create("from mobile list");

    await expect(phone.ticketPane).toBeVisible();
    await expect(phone.ticketPane).toContainText("from mobile list");
    await phone.closeTicket();
    await expect(phone.newTicketButton).toBeVisible();
    await expect(page.getByRole("button", { name: "from mobile list" })).toBeVisible();
  });

  test("tapping a ticket opens its full-screen ticket pane and close returns to the list", async ({
    page,
    seed,
  }) => {
    const phone = new PhonePage(page);
    await phone.setViewport(375, 812);
    await phone.goto();
    await phone.openTickets();

    await phone.openTicket(seed.ticket.id);
    await expect(phone.ticketPane).toContainText(seed.ticket.title);
    await expect(phone.ticketRow(seed.ticket.id)).toHaveCount(0);

    await phone.closeTicket();
    await expect(phone.ticketRow(seed.ticket.id)).toBeVisible();
  });
});
