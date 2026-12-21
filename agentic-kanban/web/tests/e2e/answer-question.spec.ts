import { test as base, expect, type Page } from "@playwright/test";
import { rm } from "node:fs/promises";
import { api, type Board } from "./fixtures/api";
import { askUser, createDirectorRepo, standInDirector } from "./fixtures/director";
import { mountRootFromConfig } from "./fixtures/seed";
import { PhoneDirector, StudioPage } from "./pages/StudioPage";

// Answering a director's question, on desktop and phone: one send per answer,
// the typed text survives a failure, and the answer is confirmed in place.

const test = base.extend<{ directorBoard: { board: Board; repo: string } }>({
  directorBoard: async ({}, use, testInfo) => {
    const repo = await createDirectorRepo(mountRootFromConfig(testInfo));
    const board = await api.createBoard({
      name: `e2e-answer-${Date.now()}-${testInfo.workerIndex}`,
      repo_path: repo,
    });
    await use({ board, repo });
    await api.deleteBoard(board.id).catch(() => {});
    await rm(repo, { recursive: true, force: true }).catch(() => {});
  },
});

// Counts the answers the browser posts. With fail set, the server never sees
// them and the browser gets a 500.
async function watchAnswers(page: Page, opts: { fail?: boolean; delivered?: boolean } = {}) {
  const sent: string[] = [];
  await page.route("**/api/boards/*/files/*/answer", async (route) => {
    sent.push((route.request().postDataJSON() as { text: string }).text);
    if (opts.fail) return route.fulfill({ status: 500, json: { error: "boom" } });
    const response = await route.fetch();
    const json = (await response.json()) as object;
    return route.fulfill({
      response,
      json: opts.delivered === undefined ? json : { ...json, director_notified: opts.delivered },
    });
  });
  return sent;
}

// A question on a ticket the app can open. The in-memory server runs no file
// sync, so the database row that gives a ticket its id is made here.
async function askOnOpenableTicket(
  board: Board,
  repo: string,
  slug: string,
  question: string,
  options: string[],
) {
  await api.createTicket(board.id, { title: slug });
  await askUser(repo, slug, question, options);
}

async function twoQuestions(repo: string) {
  await askUser(repo, "pick-a-colour", "Red or blue?", ["Red", "Blue"]);
  await askUser(repo, "pick-a-size", "Small or large?", ["Small", "Large"]);
}

test.describe("Answering on desktop", () => {
  test("stays on the answered question until Next question", async ({
    page,
    directorBoard: { board, repo },
  }) => {
    await standInDirector(page, board.id);
    await watchAnswers(page, { delivered: true });
    await askUser(repo, "pick-a-colour", "Red or blue?", ["Red", "Blue"]);
    await askOnOpenableTicket(board, repo, "pick-a-size", "Small or large?", ["Small", "Large"]);
    const studio = new StudioPage(page);
    await studio.goto(board.id);
    const director = studio.director;

    await director.waitingOnYou.getByRole("button", { name: "Red" }).click();
    await expect(director.answered.root).toContainText("You answered: Red");
    await expect(director.answered.root).toContainText("pick-a-colour");
    await expect(director.answered.root).not.toContainText("not told");
    await expect(studio.ticketPane.root).toHaveCount(0);

    await director.answered.next.click();
    await expect(director.answered.root).toHaveCount(0);
    await expect(studio.ticketPane.root).toContainText("pick-a-size");
  });

  test("a double-click sends once and leaves the next question open", async ({
    page,
    directorBoard: { board, repo },
  }) => {
    await standInDirector(page, board.id);
    const sent = await watchAnswers(page);
    await twoQuestions(repo);
    const studio = new StudioPage(page);
    await studio.goto(board.id);

    await studio.director.waitingOnYou.getByRole("button", { name: "Red" }).dblclick();
    await expect(studio.director.answered.root).toBeVisible();
    await expect(studio.director.question("pick-a-size")).toBeVisible();
    await expect(page.getByRole("alert")).toHaveCount(0);
    expect(sent).toEqual(["Red"]);
  });

  test("a failed send keeps the text and shows one plain message", async ({
    page,
    directorBoard: { board, repo },
  }) => {
    await standInDirector(page, board.id);
    await watchAnswers(page, { fail: true });
    await askUser(repo, "free-text-note", "What should the tagline be?", []);
    const studio = new StudioPage(page);
    await studio.goto(board.id);

    const field = studio.director.waitingOnYou.getByRole("textbox", {
      name: "Answer: free-text-note",
    });
    // The director's terminal takes focus as it attaches, which can swallow a
    // fill made at the same moment.
    await expect(async () => {
      await field.fill("Ship it");
      await expect(field).toHaveValue("Ship it", { timeout: 1000 });
    }).toPass();
    await studio.director.waitingOnYou.getByRole("button", { name: "Answer" }).click();
    await expect(page.getByRole("alert")).toContainText("Your answer was not sent");
    await expect(page.getByRole("alert")).toHaveCount(1);
    await expect(field).toHaveValue("Ship it");
  });

  test("says when the answer was saved but the director was not told", async ({
    page,
    directorBoard: { board, repo },
  }) => {
    // The stand-in only fools the browser: the server has no director to tell.
    await standInDirector(page, board.id);
    await askUser(repo, "pick-a-colour", "Red or blue?", ["Red", "Blue"]);
    const studio = new StudioPage(page);
    await studio.goto(board.id);

    await studio.director.waitingOnYou.getByRole("button", { name: "Red" }).click();
    await expect(studio.director.answered.root).toContainText(
      "Saved, but the director was not told",
    );
  });
});

test.describe("Answering on a phone", () => {
  test("a question without options takes a typed answer", async ({
    page,
    directorBoard: { board, repo },
  }) => {
    await standInDirector(page, board.id);
    const sent = await watchAnswers(page);
    await askUser(repo, "free-text-note", "What should the tagline be?", []);
    const phone = new PhoneDirector(page);
    await phone.goto(board.id);

    await phone.answer("free-text-note", "Ship it");
    await expect(phone.answered.root).toContainText("You answered: Ship it");
    expect(sent).toEqual(["Ship it"]);
  });

  test("Other answers a question that has options", async ({
    page,
    directorBoard: { board, repo },
  }) => {
    await standInDirector(page, board.id);
    const sent = await watchAnswers(page);
    await askUser(repo, "pick-a-colour", "Red or blue?", ["Red", "Blue"]);
    const phone = new PhoneDirector(page);
    await phone.goto(board.id);

    await phone.other.click();
    await phone.answer("pick-a-colour", "Green");
    await expect(phone.answered.root).toContainText("You answered: Green");
    expect(sent).toEqual(["Green"]);
  });

  test("the ticket title opens the ticket", async ({ page, directorBoard: { board, repo } }) => {
    await standInDirector(page, board.id);
    await askOnOpenableTicket(board, repo, "pick-a-colour", "Red or blue?", ["Red", "Blue"]);
    const phone = new PhoneDirector(page);
    await phone.goto(board.id);

    await phone.option("Red").click();
    await expect(phone.answered.root).toContainText("You answered: Red");
    await phone.ticketLink("pick-a-colour").click();
    await expect(page.locator("[data-session-view]")).toContainText("pick-a-colour");
  });

  test("the confirmation leaves the director's replies on screen", async ({
    page,
    directorBoard: { board, repo },
  }) => {
    const director = await standInDirector(page, board.id);
    await twoQuestions(repo);
    const phone = new PhoneDirector(page);
    await phone.goto(board.id);

    await phone.option("Red").click();
    await expect(phone.answered.root).toContainText("You answered: Red");
    director.reply("Painting it red.");
    await phone.expectMessage("Painting it red.");
    await expect(phone.option("Small")).toHaveCount(0);

    await phone.answered.next.click();
    await expect(phone.option("Small")).toBeVisible();
  });

  test("put-off questions are counted and can be brought back", async ({
    page,
    directorBoard: { board, repo },
  }) => {
    const director = await standInDirector(page, board.id);
    await twoQuestions(repo);
    const phone = new PhoneDirector(page);
    await phone.goto(board.id);

    await phone.later.click();
    await phone.expectMessage("I will ask again later.");
    await phone.expectMessage("Watching the board.");
    await phone.expectMessage("1 put off");
    await phone.later.click();
    await phone.expectMessage("2 put off");

    director.reply("Carrying on.");
    await phone.expectMessage("Carrying on.");
    await expect(phone.root.getByText("I will ask again later.")).toHaveCount(0);

    await phone.showPutOff.click();
    await expect(phone.root.getByText("put off")).toHaveCount(0);
    await expect(phone.option("Later")).toBeVisible();

    await phone.later.click();
    await phone.expectMessage("I will ask again later.");
    await phone.composer.fill("hello");
    await phone.send();
    await expect(phone.root.getByText("I will ask again later.")).toHaveCount(0);
  });

  test("a double-tap sends once and a failure keeps the text", async ({
    page,
    directorBoard: { board, repo },
  }) => {
    await standInDirector(page, board.id);
    const sent = await watchAnswers(page, { fail: true });
    await askUser(repo, "free-text-note", "What should the tagline be?", []);
    const phone = new PhoneDirector(page);
    await phone.goto(board.id);

    await phone.answerField("free-text-note").fill("Ship it");
    await phone.option("Answer").dblclick();
    await expect(page.getByRole("alert")).toContainText("Your answer was not sent");
    await expect(page.getByRole("alert")).toHaveCount(1);
    await expect(phone.answerField("free-text-note")).toHaveValue("Ship it");
    expect(sent).toEqual(["Ship it"]);
  });
});
