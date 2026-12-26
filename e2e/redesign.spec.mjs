import { expect, test } from "@playwright/test";
import { authFile, dense, empty, mainScrollTop, markPage, pageWasKept, scrollMainTo } from "./helpers.mjs";

// The reader's paths between the sprint board, its chart, Insights, search
// and issues. Each way back has to return the reader to where they were:
// the same URL with its filters, the same scroll position and the same
// pinned chart point.

const issueURL = /\/demo\/issues\/DEMOLOAD-\d+$/;

async function pinChartPoint(chart, stepsBack) {
  const plot = chart.locator("[data-insight-plot]");
  await plot.focus();
  for (let i = 0; i < stepsBack; i++) await plot.press("ArrowLeft");
  await plot.press("Enter");
  await expect(chart).toHaveAttribute("data-insight-pin", /^\d+$/);
  return chart.getAttribute("data-insight-pin");
}

// The pinned tooltip's links open the issues behind each count; take the
// first one with a non-zero count.
const tooltipLink = (chart) => chart.locator("[data-insight-tooltip] a[href]").first();

// Script errors and CSP refusals fail the test that caused them.
let pageErrors = [];
test.beforeEach(async ({ page }) => {
  pageErrors = [];
  page.on("pageerror", (error) => pageErrors.push(error.message));
  page.on("console", (message) => {
    if (message.type() === "error") pageErrors.push(message.text());
  });
});
test.afterEach(() => {
  expect(pageErrors).toEqual([]);
});

// Another browser, signed in as the same person, sets the status of the
// issue at href.
async function setStatusElsewhere(browser, href, status) {
  const other = await browser.newContext({ storageState: authFile });
  const page = await other.newPage();
  await page.goto(href);
  await page.getByRole("button", { name: /^Change status/ }).click();
  await page.getByRole("option", { name: status }).click();
  await expect(page.getByRole("button", { name: `Change status: ${status}` })).toBeVisible();
  await other.close();
}

// Another browser turns sprints on or off for the project at path.
async function setSprintsElsewhere(browser, path, enabled) {
  const other = await browser.newContext({ storageState: authFile });
  const page = await other.newPage();
  await page.goto(`${path}/members`);
  const form = page.locator("form[data-project-sprint-mode]");
  await form.getByRole("checkbox", { name: /Enable sprints/ }).setChecked(enabled);
  await form.getByRole("button", { name: "Save sprints" }).click();
  await expect(page.locator(`form[data-project-sprint-mode="${enabled ? "enabled" : "disabled"}"]`)).toBeVisible();
  await other.close();
}

const waitForLiveRefresh = (page, after = 0) =>
  page.waitForFunction((n) => Number(document.body.dataset.liveRefreshes || 0) > n, after);

// Opens the dense project's board and picks a card for another browser to
// change: one still open is finished, and if none is, a finished one is
// reopened, so reruns against the same database never run out.
async function openBoard(page) {
  // The board fetches itself once its socket is subscribed. Wait until that
  // refresh is in the page, so another browser's change comes after it and
  // nothing below acts on markup about to be replaced.
  await page.goto(`${dense}/sprint`);
  await waitForLiveRefresh(page);
  const summary = page.locator("[data-sprint-progress-summary]");
  const done = async () => Number((await summary.textContent()).match(/^(\d+) of/)[1]);
  const cards = page.locator("[data-live-refresh] article");
  const open = cards.filter({ hasText: /To do|In progress/ });
  const reopen = (await open.count()) === 0;
  const card = reopen ? cards.filter({ hasText: "Done" }).first() : open.first();
  const href = await card.locator("a[href]").first().getAttribute("href");
  return { done, href, status: reopen ? "To do" : "Done", change: reopen ? -1 : 1 };
}

test("header search, then an issue, then Back", async ({ page }) => {
  const list = `${dense}/all?priority=P1`;
  await page.goto(list);
  // The filtered list: every row is a P1 issue.
  const rows = page.locator('#main a[href^="/demo/issues/DEMOLOAD-"]');
  const listed = async () => ({
    count: await rows.count(),
    first: await rows.first().getAttribute("href"),
    priorities: [...new Set(await rows.locator("[aria-label^='Priority ']").allTextContents())],
  });
  await expect(rows.first()).toBeVisible();
  const shown = await listed();
  expect(shown.count).toBeGreaterThan(10);
  expect(shown.priorities).toEqual(["P1"]);
  await scrollMainTo(page, 400);
  const before = await mainScrollTop(page);

  // Scrolled down, the header's search button is out of view; the shortcut
  // opens the same palette without moving the page.
  await page.keyboard.press("ControlOrMeta+k");
  const palette = page.locator("dialog[data-finder-palette]");
  await expect(palette).toBeVisible();
  expect(await mainScrollTop(page)).toBe(before);
  await palette.locator("[data-finder-input]").fill("paginate reports");
  const hit = palette.locator("[data-finder-option]:not([data-finder-all])", { hasText: "Paginate reports" }).first();
  await expect(hit).toBeVisible();
  await hit.click();
  await expect(page).toHaveURL(issueURL);
  await expect(page.locator("#main h1, #main h2").filter({ hasText: "Paginate reports" }).first()).toBeVisible();

  await page.goBack();
  await expect(page).toHaveURL(list);
  await expect.poll(listed).toEqual(shown);
  await expect.poll(() => mainScrollTop(page)).toBeGreaterThan(before - 5);
  expect(await mainScrollTop(page)).toBeLessThan(before + 5);
});

test("the sprint chart, then a drill-down, then Back", async ({ page }) => {
  const board = `${dense}/sprint`;
  await page.goto(board);
  const chart = page.locator("#sprint-progress-chart");
  await expect(chart).toBeVisible();
  const pin = await pinChartPoint(chart, 3);

  const link = tooltipLink(chart);
  await expect(link).toBeVisible();
  await link.click();
  await expect(page).toHaveURL(/\/insights\/issues\?/);
  await expect(page.locator("#main").getByRole("link", { name: /DEMOLOAD-\d+/ }).first()).toBeVisible();

  await page.goBack();
  await expect(page).toHaveURL(board);
  await expect(page.locator("details[data-sprint-progress]")).toHaveAttribute("open", "");
  await expect(page.locator("#sprint-progress-chart")).toHaveAttribute("data-insight-pin", pin);
  await expect(page.locator("#sprint-progress-chart [data-insight-tooltip] a[href]").first()).toBeVisible();
});

test("Insights, then an issue, then Back", async ({ page }) => {
  const insights = `${dense}/insights?range=2w`;
  await page.goto(insights);
  const chart = page.locator("#insight-flow");
  await chart.scrollIntoViewIfNeeded();
  const before = await mainScrollTop(page);
  const pin = await pinChartPoint(chart, 2);

  await tooltipLink(chart).click();
  await expect(page).toHaveURL(/\/insights\/issues\?/);
  const drill = page.url();
  const issue = page.locator("#main").getByRole("link", { name: /DEMOLOAD-\d+/ }).first();
  await issue.click();
  await expect(page).toHaveURL(issueURL);

  await page.goBack();
  await expect(page).toHaveURL(drill);
  await page.goBack();
  await expect(page).toHaveURL(insights);
  await expect(page.locator("#insight-flow")).toHaveAttribute("data-insight-pin", pin);
  await expect.poll(() => mainScrollTop(page)).toBeGreaterThan(before - 5);
  expect(await mainScrollTop(page)).toBeLessThan(before + 5);
});

test("a change in another browser updates the sprint chart's counts", async ({ page, browser }) => {
  const { done, href, status, change } = await openBoard(page);
  await markPage(page);
  const before = await done();

  await setStatusElsewhere(browser, href, status);

  await expect.poll(done).toBe(before + change);
  await expect(page.locator(`[data-live-refresh] a[href="${href}"]`).first()).toContainText(status);
  expect(await pageWasKept(page)).toBe(true);
  await expect(page).toHaveURL(`${dense}/sprint`);
});

test("a live change waits while the reader has the board's filters open", async ({ page, browser }) => {
  const { done, href, status, change } = await openBoard(page);
  const before = await done();
  const controls = page.locator("[data-live-refresh] details[data-issue-list-controls]");
  await controls.locator(":scope > summary").click();
  await expect(controls).toHaveAttribute("open", "");

  await setStatusElsewhere(browser, href, status);
  // Long enough for the event and a few retries.
  await page.waitForTimeout(2500);
  expect(await done()).toBe(before);
  await expect(controls).toHaveAttribute("open", "");

  await controls.locator(":scope > summary").click();
  await expect.poll(done).toBe(before + change);
});

// The board's view no longer exists once sprints are off, so the page moves
// to the project's list in full rather than swapping that list into the
// board's place under the old header.
test("turning sprints off in another browser moves an open board to All", async ({ page, browser }) => {
  await page.goto(`${empty}/sprint`);
  await waitForLiveRefresh(page);
  await markPage(page);
  try {
    await setSprintsElsewhere(browser, empty, false);
    await expect(page).toHaveURL(new RegExp(`${empty}/all`));
    expect(await pageWasKept(page)).toBe(false);
    await expect(page.locator("[data-live-refresh]")).toHaveAttribute("data-refresh-url", new RegExp(`^${empty}/all/panel`));
  } finally {
    await setSprintsElsewhere(browser, empty, true);
  }
});

// Every issue in an order a status change leaves alone, so a changed row
// stays where it was.
const allByCreated = `${dense}/all?sort=created&status=todo&status=in_progress&status=done`;

// Another browser comments on the issue at href.
async function commentElsewhere(browser, href, text) {
  const other = await browser.newContext({ storageState: authFile });
  const page = await other.newPage();
  await page.goto(href);
  await page.locator('[data-modal-open="issue-comment-create"]').click();
  const box = page.getByPlaceholder("Write a comment");
  await box.fill(text);
  await box.press("ControlOrMeta+Enter");
  await expect(page.locator("article", { hasText: text })).toBeVisible();
  await other.close();
}

test("an open issue page shows another browser's comment and status", async ({ page, browser }) => {
  const { href, status } = await openBoard(page);
  await page.goto(href);
  await waitForLiveRefresh(page);
  await markPage(page);

  const text = `Live comment ${Date.now()}`;
  await commentElsewhere(browser, href, text);
  await expect(page.locator("article", { hasText: text })).toBeVisible();

  await setStatusElsewhere(browser, href, status);
  await expect(page.getByRole("button", { name: `Change status: ${status}` })).toBeVisible();
  expect(await pageWasKept(page)).toBe(true);
});

test("a comment being written survives another browser's change", async ({ page, browser }) => {
  const { href } = await openBoard(page);
  await page.goto(href);
  await waitForLiveRefresh(page);
  await page.locator('[data-modal-open="issue-comment-create"]').click();
  const box = page.getByPlaceholder("Write a comment");
  await box.fill("Half a thought");

  const text = `Meanwhile ${Date.now()}`;
  await commentElsewhere(browser, href, text);
  // Long enough for the event and a retry.
  await page.waitForTimeout(1500);
  await expect(box).toHaveValue("Half a thought");
  await expect(page.locator("article", { hasText: text })).toHaveCount(0);

  await page.locator("#issue-comment-create").getByText("Cancel", { exact: true }).click();
  await expect(page.locator("article", { hasText: text })).toBeVisible();
});

test("the All list follows another browser, but not while scrolled into further pages", async ({ page, browser }) => {
  await page.goto(allByCreated);
  await waitForLiveRefresh(page);
  await markPage(page);
  const rows = page.locator("[data-live-first-page] > a");
  const row = rows.filter({ hasText: /To do|Done/ }).first();
  const href = await row.getAttribute("href");
  const next = /Done/.test(await row.textContent()) ? "To do" : "Done";
  const target = page.locator(`[data-live-first-page] > a[href="${href}"]`);

  const firstPage = await rows.count();
  await page.locator("[data-live-first-page]").evaluate((list) => list.lastElementChild.scrollIntoView());
  await expect.poll(() => rows.count()).toBeGreaterThan(firstPage);
  const loaded = await rows.count();
  const before = await mainScrollTop(page);
  await setStatusElsewhere(browser, href, next);
  await page.waitForTimeout(1500);
  expect(await rows.count()).toBeGreaterThanOrEqual(loaded);
  expect(await mainScrollTop(page)).toBe(before);
  await expect(target).not.toContainText(next);

  await page.locator("[data-main-scroll]").evaluate((el) => { el.scrollTop = 0; });
  await expect(target).toContainText(next);
  expect(await pageWasKept(page)).toBe(true);
});

test("Back from an issue changed there shows the change in the list", async ({ page }) => {
  await page.goto(allByCreated);
  await waitForLiveRefresh(page);
  const row = page.locator("[data-live-first-page] > a").filter({ hasText: /To do|Done/ }).first();
  const href = await row.getAttribute("href");
  const next = /Done/.test(await row.textContent()) ? "To do" : "Done";
  await row.click();
  await expect(page).toHaveURL(issueURL);
  await page.getByRole("button", { name: /^Change status/ }).click();
  await page.getByRole("option", { name: next }).click();
  await expect(page.getByRole("button", { name: `Change status: ${next}` })).toBeVisible();
  await page.goBack();
  await expect(page).toHaveURL(allByCreated);
  await expect(page.locator(`[data-live-first-page] > a[href="${href}"]`)).toContainText(next);
});
