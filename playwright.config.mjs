import { defineConfig, devices } from "@playwright/test";

// Browser tests run against a real server on a freshly seeded database; see
// "Browser tests" in README.md. E2E_DATABASE_URL must name an empty database.
const port = process.env.E2E_PORT || "8931";

export default defineConfig({
  testDir: "e2e",
  timeout: 60_000,
  expect: { timeout: 10_000 },
  fullyParallel: false,
  workers: 1,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? [["list"], ["html", { open: "never" }]] : "list",
  use: {
    baseURL: `http://127.0.0.1:${port}`,
    trace: "retain-on-failure",
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"], viewport: { width: 1280, height: 800 } } }],
  webServer: {
    command: "scripts/e2e-server.sh",
    url: `http://127.0.0.1:${port}/api/v1/healthz`,
    env: { E2E_PORT: port },
    reuseExistingServer: !process.env.CI,
    stdout: "ignore",
    stderr: "pipe",
    timeout: 300_000,
  },
});
