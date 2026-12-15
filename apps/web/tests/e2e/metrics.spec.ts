import { test, expect } from "@playwright/test";

test("web metrics expose process measurements", async ({ request }) => {
  const response = await request.get("/api/metrics");
  expect(response.ok()).toBeTruthy();
  expect(await response.text()).toContain("process_cpu_user_seconds_total");
});
