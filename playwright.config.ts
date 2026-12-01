import { defineConfig, devices } from "@playwright/test";

/**
 * @see https://playwright.dev/docs/test-configuration
 */
export default defineConfig({
  testDir: "./tests",
  globalSetup: "./tests/global-setup.ts",
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 4 : 0,
  timeout: 60000, // 60s
  reporter: [[process.env.CI ? "github" : "list"], ["html", { open: "never" }]],
  use: {
    baseURL: "http://127.0.0.1:7070",
    trace: "on-first-retry",
    video: "on-first-retry",
    screenshot: "only-on-failure",
    permissions: ["clipboard-write"],
    actionTimeout: 20000, // 20s for individual actions
    reducedMotion: "reduce", // skips animations and transitions
    // far from the server (tests/evcc.ts): the ui must show its time, not the browser's
    // TEMPORARY: PLAYWRIGHT_TIMEZONE override for the time zone test matrix.
    // Delete once the time zone work is merged, the fixed zone stays.
    timezoneId: process.env["PLAYWRIGHT_TIMEZONE"] || "Pacific/Auckland",
  },
  projects: [
    {
      name: "chromium",
      use: {
        ...devices["Desktop Chrome"],
        viewport: { width: 1400, height: 1400 },
      },
    },
  ],
});
