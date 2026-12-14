import { defineConfig, devices } from "@playwright/test";

// ADR 0007: Chromium only. Each test starts its own fh (see e2e/fh.ts), so
// tests need no web server here and can run in parallel.
// ADR 0012: the "visual" project holds the local pixel tests. It runs only
// through make e2e-visual on a Mac; make e2e and CI run "chromium" alone.
export default defineConfig({
  testDir: "e2e",
  forbidOnly: !!process.env.CI,
  reporter: process.env.CI ? [["list"], ["github"]] : "list",
  use: { trace: "retain-on-failure" },
  // A test waits for an event, not for a time (CODING_STANDARDS). Each
  // expect waits on a change in the page, so its timeout only guards against
  // a hang: 60 s, the Go tests' waitBudget (internal/app/fh_test.go).
  // Playwright's 5 s default failed six tests at load averages of 165 to 284
  // (#360). No test sets its own longer timeout. The test timeout is five
  // budgets: a test runs several server waits one after another, plus fh's
  // start and stop, and one slow step can still use its whole budget and be
  // reported as that expect, not as the test timeout.
  timeout: 300_000,
  // Baselines are per contributor and gitignored, so no OS or browser suffix.
  snapshotPathTemplate: "{testDir}/__visual__/{arg}{ext}",
  // At most 100 different pixels, not the Spec's 1 %: an accent colour change
  // touches about 0.3 % of a screen and must fail, and three unchanged runs on
  // one Mac differed in 0 pixels (#169).
  expect: {
    timeout: 60_000,
    toHaveScreenshot: { maxDiffPixels: 100, animations: "disabled" },
  },
  projects: [
    {
      name: "chromium",
      testIgnore: /visual\.spec\.ts/,
      use: { ...devices["Desktop Chrome"] },
    },
    {
      name: "visual",
      testMatch: /visual\.spec\.ts/,
      use: { ...devices["Desktop Chrome"], viewport: { width: 1280, height: 800 } },
    },
  ],
});
