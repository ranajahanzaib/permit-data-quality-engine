import { defineConfig, devices } from "@playwright/test";
import path from "node:path";

export default defineConfig({
  testDir: "./tests/e2e",
  fullyParallel: true,
  workers: process.env.CI ? 2 : 2,
  retries: process.env.CI ? 1 : 0,
  reporter: "list",
  use: { baseURL: process.env.E2E_BASE_URL || "http://127.0.0.1:3107", trace: "retain-on-failure", locale: "en-US", timezoneId: "UTC" },
  projects: [
    { name: "desktop", use: { ...devices["Desktop Chrome"], viewport: { width: 1440, height: 900 } } },
    { name: "tablet", use: { ...devices["Desktop Chrome"], viewport: { width: 820, height: 1180 }, isMobile: false, hasTouch: true } },
    { name: "mobile", use: { ...devices["iPhone 13"], defaultBrowserType: "chromium" } },
  ],
  webServer: process.env.E2E_BASE_URL ? undefined : {
    command: "node node_modules/next/dist/bin/next start -H 127.0.0.1 --port 3107",
    url: "http://127.0.0.1:3107",
    reuseExistingServer: false,
    timeout: 240_000,
    env: { PERMITSIGNAL_ROOT: path.resolve("../.."), NEXT_TELEMETRY_DISABLED: "1" },
  },
});
