import { expect, test } from "@playwright/test";
import { dense, empty } from "./helpers.mjs";

// The project views on the busiest and the emptiest seeded project, at a
// phone's width and a laptop's, in light and dark. Nothing may spill
// sideways out of the page or its main column, and nothing may error. With
// E2E_SCREENSHOTS set to a folder, each view is saved there as well, for a
// person to look over.

const views = [
  ["dense-board", `${dense}/sprint`],
  ["dense-planned", `${dense}/planned`],
  ["dense-all", `${dense}/all`],
  ["dense-insights", `${dense}/insights`],
  ["dense-drill-down", `${dense}/insights/issues?status=done`],
  ["empty-board", `${empty}/sprint`],
  ["empty-all", `${empty}/all`],
  ["empty-insights", `${empty}/insights`],
];
const sizes = [
  { name: "phone", viewport: { width: 390, height: 844 } },
  { name: "laptop", viewport: { width: 1280, height: 800 } },
];
const screenshots = process.env.E2E_SCREENSHOTS;

for (const colorScheme of ["light", "dark"]) {
  for (const size of sizes) {
    test.describe(`${size.name}, ${colorScheme}`, () => {
      test.use({ colorScheme, viewport: size.viewport });

      test("project views fit and load cleanly", async ({ page }) => {
        const errors = [];
        page.on("pageerror", (error) => errors.push(error.message));
        page.on("console", (message) => {
          if (message.type() === "error") errors.push(message.text());
        });
        for (const [name, path] of views) {
          await test.step(name, async () => {
            await page.goto(path);
            await expect(page.locator("#main h1").first()).toBeVisible();
            if (screenshots) {
              await page.screenshot({ path: `${screenshots}/${size.name}-${colorScheme}-${name}.png` });
            }
            const overflow = await page.evaluate(() => {
              const main = document.querySelector("[data-main-scroll]");
              return {
                page: document.documentElement.scrollWidth - window.innerWidth,
                main: main ? main.scrollWidth - main.clientWidth : 0,
              };
            });
            expect(overflow, `${name} spills sideways`).toEqual({ page: 0, main: 0 });
          });
        }
        expect(errors).toEqual([]);
      });
    });
  }
}

// The header search sits at the top right on wide screens. A page that opens
// with its title and actions starts below it, so the actions stay at the
// right edge; a breadcrumb sits beside it instead.
test.describe("header search room", () => {
  const box = (locator) => locator.evaluate((el) => {
    const r = el.getBoundingClientRect();
    return { left: r.left, right: r.right, top: r.top, bottom: r.bottom };
  });

  for (const width of [768, 1024, 1280]) {
    test(`title actions keep the right edge at ${width} px`, async ({ page }) => {
      await page.setViewportSize({ width, height: 800 });
      await page.goto("/projects");
      const search = await box(page.locator("[data-finder-trigger]"));
      const header = await box(page.locator("#main > section > header").first());
      const action = await box(page.getByRole("link", { name: "New project" }));
      expect(Math.abs(action.right - header.right), "actions end at the header's right edge").toBeLessThanOrEqual(1);
      expect(Math.abs(search.right - header.right), "search lines up with the header's right edge").toBeLessThanOrEqual(1);
      expect(header.top, "the header starts below the search").toBeGreaterThanOrEqual(search.bottom + 8);

      await page.goto(`${dense}/sprint`);
      const crumbs = await box(page.getByRole("navigation", { name: "Breadcrumb" }));
      const sprintSearch = await box(page.locator("[data-finder-trigger]"));
      expect(crumbs.top, "the breadcrumb sits beside the search").toBeLessThan(sprintSearch.bottom);
      expect(crumbs.right, "the breadcrumb stays clear of the search").toBeLessThanOrEqual(sprintSearch.left);
    });
  }
});
