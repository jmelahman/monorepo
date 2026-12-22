import { test as base, expect, type Page } from "@playwright/test";
import { cp, readFile, rm } from "node:fs/promises";
import { join } from "node:path";
import { api, type Board } from "./fixtures/api";
import { askUser, createDirectorRepo, standInDirector } from "./fixtures/director";
import { mountRootFromConfig } from "./fixtures/seed";
import { PhoneDirector, StudioPage, TicketPane } from "./pages/StudioPage";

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

// A question on a ticket the app can open: the database row that gives a ticket
// its id is made here rather than waiting for file sync to adopt one.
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

async function ticketOnDisk(repo: string, slug: string) {
  const raw = await readFile(join(repo, ".board", "tickets", `${slug}.json`), "utf8");
  return JSON.parse(raw) as {
    needs_user?: unknown;
    history?: { kind: string; actor: string; from?: string }[];
  };
}

async function expectDismissed(repo: string, slug: string, question: string) {
  await expect.poll(async () => (await ticketOnDisk(repo, slug)).needs_user).toBeUndefined();
  expect((await ticketOnDisk(repo, slug)).history?.at(-1)).toMatchObject({
    kind: "dismissed",
    actor: "user",
    from: question,
  });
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
    await field.fill("Ship it");
    await expect(field).toHaveValue("Ship it");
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

test.describe("Dismissing a question", () => {
  test("from the inbox closes it without an answer", async ({
    page,
    directorBoard: { board, repo },
  }) => {
    await standInDirector(page, board.id);
    const sent = await watchAnswers(page);
    await twoQuestions(repo);
    const studio = new StudioPage(page);
    await studio.goto(board.id);
    const director = studio.director;

    await director.card("Red or blue?").getByRole("button", { name: "Dismiss" }).click();
    await expect(director.card("Red or blue?")).toHaveCount(0);
    await expect(director.card("Small or large?")).toBeVisible();
    await expect(director.answered.root).toHaveCount(0);
    await expectDismissed(repo, "pick-a-colour", "Red or blue?");
    expect(sent).toEqual([]);
  });

  test("from the ticket", async ({ page, directorBoard: { board, repo } }) => {
    await standInDirector(page, board.id);
    await askOnOpenableTicket(board, repo, "pick-a-colour", "Red or blue?", ["Red", "Blue"]);
    const studio = new StudioPage(page);
    await studio.goto(board.id);

    await studio.director.waitingOnYou.getByRole("button", { name: "pick-a-colour" }).click();
    await studio.ticketPane.question.getByRole("button", { name: "Dismiss" }).click();
    await expect(studio.ticketPane.question).toHaveCount(0);
    await expect(studio.director.card("Red or blue?")).toHaveCount(0);
    await expectDismissed(repo, "pick-a-colour", "Red or blue?");
  });

  test("on a phone", async ({ page, directorBoard: { board, repo } }) => {
    await standInDirector(page, board.id);
    await askUser(repo, "free-text-note", "What should the tagline be?", []);
    const phone = new PhoneDirector(page);
    await phone.goto(board.id);

    await phone.option("Dismiss").click();
    await expect(phone.answerField("free-text-note")).toHaveCount(0);
    await expect(phone.answered.root).toHaveCount(0);
    await expectDismissed(repo, "free-text-note", "What should the tagline be?");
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

// A monorepo (a root board, which runs the director and is not shown on the
// board, over one project board) and a second repo the director doesn't watch.
// Every board asks under the same ticket slug.
const everyBoard = test.extend<{
  boards: { root: Board; other: Board; rootDir: string; otherRepo: string };
}>({
  boards: async ({}, use, testInfo) => {
    const parent = mountRootFromConfig(testInfo);
    const repo = await createDirectorRepo(parent);
    const otherRepo = await createDirectorRepo(parent);
    const sub = join(repo, "sub");
    await cp(join(repo, ".board"), join(sub, ".board"), { recursive: true });
    const name = `e2e-every-${Date.now()}-${testInfo.workerIndex}`;
    const root = await api.createBoard({ name, repo_path: repo });
    const project = await api.createBoard({
      name: `${name}-sub`,
      repo_path: repo,
      project_dir: "sub",
    });
    const other = await api.createBoard({ name: `${name}-other`, repo_path: otherRepo });
    await use({ root, other, rootDir: repo, otherRepo });
    for (const b of [other, project, root]) await api.deleteBoard(b.id).catch(() => {});
    for (const dir of [repo, otherRepo]) {
      await rm(dir, { recursive: true, force: true }).catch(() => {});
    }
  },
});

async function answerOnDisk(repo: string, slug: string): Promise<string | undefined> {
  const raw = await readFile(join(repo, ".board", "tickets", `${slug}.json`), "utf8");
  return (JSON.parse(raw) as { needs_user?: { answer?: string } }).needs_user?.answer;
}

everyBoard.describe("Questions from every board", () => {
  everyBoard.beforeEach(async ({ page, boards: { root, other, rootDir, otherRepo } }) => {
    await standInDirector(page, root.id);
    await askOnOpenableTicket(root, rootDir, "pick-one", "On the root?", ["Yes", "No"]);
    await askOnOpenableTicket(other, otherRepo, "pick-one", "On the other repo?", ["Yes", "No"]);
  });

  const cases = [
    { where: "a root board", question: "On the root?" },
    { where: "a second repo's board", question: "On the other repo?" },
  ];

  for (const { where, question } of cases) {
    everyBoard(`answers ${where} from the inbox`, async ({ page, boards }) => {
      const studio = new StudioPage(page);
      await studio.goto(boards.root.id);
      const card = studio.director.card(question);
      const boardName = (where === "a root board" ? boards.root : boards.other).name;
      await expect(card.locator("[data-question-board]")).toHaveText(boardName);

      await card.getByRole("button", { name: "No" }).click();
      await expect(studio.director.answered.root).toContainText("You answered: No");
      await expect(studio.director.answered.root.locator("[data-question-board]")).toHaveText(
        boardName,
      );
      await expect(studio.director.card(question)).toHaveCount(0);

      const onRoot = where === "a root board";
      await expect
        .poll(() => answerOnDisk(boards.rootDir, "pick-one"))
        .toBe(onRoot ? "No" : undefined);
      await expect
        .poll(() => answerOnDisk(boards.otherRepo, "pick-one"))
        .toBe(onRoot ? undefined : "No");
    });

    everyBoard(`answers ${where} from the ticket`, async ({ page, boards }) => {
      const studio = new StudioPage(page);
      await studio.goto(boards.root.id);

      await studio.director.card(question).getByRole("button", { name: "pick-one" }).click();
      await expect(studio.ticketPane.question).toContainText(question);
      const boardName = (where === "a root board" ? boards.root : boards.other).name;
      const onTicket = studio.ticketPane.question.locator("[data-question-board]");
      await expect(onTicket).toHaveText(boardName);
      await studio.ticketPane.question.getByRole("button", { name: "Yes" }).click();
      await expect(studio.ticketPane.answered.root).toContainText("You answered: Yes");
      await expect(studio.director.card(question)).toHaveCount(0);

      await studio.ticketPane.answered.next.click();
      await expect(studio.ticketPane.question).toHaveCount(0);
      const [mine, theirs] =
        where === "a root board"
          ? [boards.rootDir, boards.otherRepo]
          : [boards.otherRepo, boards.rootDir];
      expect(await answerOnDisk(mine, "pick-one")).toBe("Yes");
      expect(await answerOnDisk(theirs, "pick-one")).toBeUndefined();
    });
  }

  everyBoard("answers from the ticket on a phone", async ({ page, boards }) => {
    const phone = new PhoneDirector(page);
    await phone.goto(boards.root.id);

    // Both were asked in turn; the older one, on the root board, is up first.
    await expect(phone.root.locator("[data-question-board]")).toHaveText(boards.root.name);
    await phone.ticketLink("pick-one").click();
    const ticket = new TicketPane(page);
    await ticket.question.getByRole("button", { name: "Yes" }).click();
    await expect(ticket.answered.root).toContainText("You answered: Yes");
    await expect.poll(() => answerOnDisk(boards.rootDir, "pick-one")).toBe("Yes");
    expect(await answerOnDisk(boards.otherRepo, "pick-one")).toBeUndefined();
  });
});
