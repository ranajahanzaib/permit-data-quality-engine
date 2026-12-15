import { test, expect } from "./fixtures";

test("overview visual baseline", async ({ app }) => {
  test.skip(process.env.VISUAL_BASELINES !== "1", "Run in the pinned browser container");
  await app.evaluate(() => document.fonts.ready);
  await expect(app).toHaveScreenshot("overview.png", { animations: "disabled" });
});
