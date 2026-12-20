import { expect } from "@playwright/test";
import { fileURLToPath } from "node:url";

// The account and projects scripts/e2e-server.sh seeds.
export const user = { username: "demo", password: "correct-horse-battery" };
export const dense = "/demo/projects/DEMOLOAD";
export const empty = "/demo/projects/DEMONONE";
// The signed-in session e2e/auth.setup.mjs saves for every test to start from.
export const authFile = fileURLToPath(new URL("../playwright/.auth/demo.json", import.meta.url));

export async function logIn(page) {
  await page.goto("/login");
  // The password form opens by itself where passkeys aren't supported,
  // so open it rather than toggle it.
  await page.locator("details[data-password-login]").evaluate((el) => {
    el.open = true;
  });
  await page.locator("#username").fill(user.username);
  await page.locator("#password").fill(user.password);
  await page.getByRole("button", { name: "Log in", exact: true }).click();
  await expect(page.locator("body[data-authenticated='true']")).toBeAttached();
}

// The page scrolls inside the main column, not the window.
export const scroller = (page) => page.locator("[data-main-scroll]");

export async function scrollMainTo(page, top) {
  await scroller(page).evaluate((el, y) => {
    el.scrollTop = y;
  }, top);
  // Let the scroll position settle before navigating away from it.
  await expect.poll(() => scroller(page).evaluate((el) => el.scrollTop)).toBeGreaterThan(top - 2);
}

export const mainScrollTop = (page) => scroller(page).evaluate((el) => el.scrollTop);

// A marker on window survives htmx swaps and history restores, but not a
// full page load, so it shows a change arrived without a reload.
export const markPage = (page) => page.evaluate(() => {
  window.__e2eMarker = true;
});
export const pageWasKept = (page) => page.evaluate(() => window.__e2eMarker === true);
