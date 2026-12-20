import { expect, test } from "@playwright/test";
import { dense, empty, logIn } from "./helpers.mjs";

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
        await logIn(page);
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
