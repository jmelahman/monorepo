import { test, expect } from "@playwright/test";
import { rm, writeFile } from "node:fs/promises";
import { join } from "node:path";
import { api } from "./fixtures/api";
import { createMonorepo } from "./fixtures/repo";
import { mountRootFromConfig } from "./fixtures/seed";
import { ProgressPage } from "./pages/ProgressPage";

// 8×2 (4:1) and 4×3 (4:3) PNGs; the frames follow the image's own shape.
const PNG = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAgAAAACCAIAAADq9gq6AAAAEUlEQVR42mMQ0QjAihhwSQAA1zIIwVYPUnIAAAAASUVORK5CYII=",
  "base64",
);
const TALL_PNG = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAQAAAADCAIAAAA7ljmRAAAAEElEQVR42mMQ0QiAIwacHAB9TwaRzJ8t5QAAAABJRU5ErkJggg==",
  "base64",
);

test("Progress cards fit their still, max scale keeps one column, and bulk deletion works", async ({
  page,
}, testInfo) => {
  const repo = await createMonorepo(mountRootFromConfig(testInfo), "project");
  const stamp = Date.now();
  const board = await api.createBoard({ name: `Progress ${stamp}`, repo_path: repo });
  try {
    const { slug } = await api.createFileTicket(board.id, "Progress stills");
    const pair = `Peak ${stamp}`;
    const single = `Sky ${stamp}`;
    for (const [caption, group] of [
      [pair, "v1"],
      [single, "solo"],
      [pair, "v2"],
    ]) {
      const path = join(repo, `${group}.png`);
      await writeFile(path, group === "solo" ? TALL_PNG : PNG);
      await api.attachStill(board.id, slug, path, caption, group);
    }

    const progress = new ProgressPage(page);
    await progress.open(board.id);
    const cardWidths: number[] = [];
    for (let step = 0; step < 5; step++) {
      await progress.expectScaleColumns(step, 5 - step);
      cardWidths.push(await progress.cardWidth(pair));
    }
    cardWidths.slice(1).forEach((width, i) => expect(width).toBeGreaterThan(cardWidths[i]));
    await progress.chooseScale(1);
    await progress.expectPairLayout(pair, "stacked", "overview");
    await progress.expectCardFitsContent(pair);
    await progress.chooseScale(0);
    await progress.expectPairLayout(pair, "columns", "overview");
    await progress.expectCardFitsContent(pair);
    const sidebar = await progress.cameraSidebarSize();
    await progress.chooseScale(4);
    await progress.expectPairLayout(pair, "stacked", "overview");
    await progress.expectGridColumns(1);
    await progress.expectCardFitsContent(pair);
    await progress.expectCardFitsContent(single);
    expect(await progress.cameraSidebarSize()).toEqual(sidebar);
    await progress.expectNoSelection();

    // The detail view has no scale slider or Select; a single still is fitted
    // to the room beside the ticket text rather than stretched full-width.
    await progress.openCamera(pair);
    await progress.expectDetailChromeHidden();
    await progress.showStacked();
    await progress.expectPairLayout(pair, "stacked", "compare");
    await progress.backToAll();

    await progress.startSelection();
    await progress.chooseStill(`Select ${pair} (v1)`);
    await progress.cancelWithEscape();
    await progress.expectNoSelection();

    await progress.startSelection();
    await progress.chooseStill(`Select ${pair} (v1)`);
    await progress.chooseStill(`Select ${pair} (v2)`);
    await progress.reviewDelete(2);
    expect(await api.progress(board.id)).toHaveLength(3);
    await progress.confirmDelete(2);
    await progress.expectNoSelection();
    await expect
      .poll(() => api.progress(board.id))
      .toEqual([
        {
          caption: single,
          group: "solo",
          index: 0,
          added: expect.any(String),
          slug,
          title: "Progress stills",
          width: 4,
          height: 3,
          hash: expect.stringMatching(/^[0-9a-f]{12}$/),
        },
      ]);
    await progress.openCamera(single);
    await progress.expectSingleFitted(single);
  } finally {
    await api.deleteBoard(board.id);
    await rm(repo, { recursive: true, force: true });
  }
});

test("Progress select mode: clicking a card body toggles its selection", async ({
  page,
}, testInfo) => {
  const repo = await createMonorepo(mountRootFromConfig(testInfo), "project");
  const stamp = Date.now();
  const board = await api.createBoard({ name: `Progress select ${stamp}`, repo_path: repo });
  try {
    const { slug } = await api.createFileTicket(board.id, "Progress stills");
    const pair = `Peak ${stamp}`;
    for (const [caption, group] of [
      [pair, "v1"],
      [pair, "v2"],
    ] as const) {
      const path = join(repo, `${group}.png`);
      await writeFile(path, PNG);
      await api.attachStill(board.id, slug, path, caption, group);
    }

    const progress = new ProgressPage(page);
    await progress.open(board.id);
    await progress.startSelection();

    // Clicking the latest preview's body (the image, not its checkbox)
    // selects it — and does not open the camera instead.
    await progress.clickStillBody(`${pair} (v2)`);
    await progress.expectDeleteCount(1);
    await progress.expectOverviewShown();

    // The checkbox still toggles exactly once, not once per element.
    await progress.clickStillCheckbox(`Select ${pair} (v2)`);
    await progress.expectNothingSelected();

    // Clicking the body again re-selects, then deselects.
    await progress.clickStillBody(`${pair} (v2)`);
    await progress.expectDeleteCount(1);
    await progress.clickStillBody(`${pair} (v2)`);
    await progress.expectNothingSelected();

    // Cancel brings the Select button back without deleting.
    await progress.cancelSelection();
    await progress.expectNoSelection();
    expect(await api.progress(board.id)).toHaveLength(2);
  } finally {
    await api.deleteBoard(board.id);
    await rm(repo, { recursive: true, force: true });
  }
});

test("a saved view that no longer exists opens Studio", async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem("app.view", "labs"));
  await page.goto("/");
  const tabs = page.getByRole("navigation", { name: "Views" }).getByRole("button");
  await expect(tabs).toHaveText(["Studio", "Progress", "Insights", "Research"]);
  await expect.poll(() => page.evaluate(() => localStorage.getItem("app.view"))).toBe("studio");
});
