import { test as setup } from "@playwright/test";
import { authFile, logIn } from "./helpers.mjs";

// Signs in once for the whole run and saves the session to authFile.
setup("sign in", async ({ page }) => {
  await logIn(page);
  await page.context().storageState({ path: authFile });
});
