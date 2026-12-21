import { expect, type Locator, type Page } from "@playwright/test";

// Page objects for the phone layout: PhoneStudio home (composer), the phone
// ticket list, the full-screen ticket pane, and the New ticket modal.
export class PhonePage {
  readonly ticketsButton: Locator;
  readonly newTicketButton: Locator;
  readonly newTicketModal: PhoneNewTicketModal;
  readonly ticketPane: Locator;
  readonly closeTicketButton: Locator;
  readonly backToDirectorButton: Locator;

  constructor(readonly page: Page) {
    this.ticketsButton = page.getByRole("button", { name: "Tickets", exact: true });
    this.newTicketButton = page.getByRole("button", { name: "New ticket", exact: true });
    this.newTicketModal = new PhoneNewTicketModal(page);
    this.ticketPane = page.locator("[data-session-view]");
    this.closeTicketButton = this.ticketPane.getByRole("button", { name: "Close ticket" });
    this.backToDirectorButton = page.getByRole("button", { name: "Back to director" });
  }

  async setViewport(w: number, h: number) {
    await this.page.setViewportSize({ width: w, height: h });
  }

  async goto() {
    await this.page.goto("/");
    await expect(this.ticketsButton).toBeVisible();
  }

  // Land on the link a tapped notification opens when no window exists.
  async gotoTicketLink(boardId: number, ticketId: number) {
    await this.page.goto(`/?board=${boardId}&ticket=${ticketId}`);
  }

  async openTickets() {
    await this.ticketsButton.click();
    await expect(this.newTicketButton).toBeVisible();
  }

  async backToDirector() {
    await this.backToDirectorButton.click();
    await expect(this.ticketsButton).toBeVisible();
  }

  ticketRow(ticketId: number): Locator {
    return this.page.locator(`[data-studio-ticket="${ticketId}"]`);
  }

  async openTicket(ticketId: number) {
    const row = this.ticketRow(ticketId);
    await expect(row).toBeVisible();
    await row.click();
    await expect(this.ticketPane).toBeVisible();
  }

  async closeTicket() {
    await this.closeTicketButton.click();
    await expect(this.ticketPane).toHaveCount(0);
  }
}

export class PhoneNewTicketModal {
  readonly root: Locator;
  readonly titleInput: Locator;
  readonly descriptionInput: Locator;
  readonly submit: Locator;

  constructor(readonly page: Page) {
    this.root = page.getByRole("dialog", { name: "New ticket" });
    this.titleInput = this.root.getByRole("textbox", { name: "Title" });
    this.descriptionInput = this.root.getByRole("textbox", { name: "Description" });
    this.submit = this.root.getByRole("button", { name: /^create/i });
  }

  async expectOpen() {
    await expect(this.titleInput).toBeFocused();
    await expect(this.descriptionInput).toBeVisible();
    await expect(this.root.locator("input, select, textarea")).toHaveCount(2);
  }

  async expectClosed() {
    await expect(this.root).toBeHidden();
  }

  async create(title: string) {
    await this.titleInput.fill(title);
    await this.submit.click();
    await this.expectClosed();
  }
}
