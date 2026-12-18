import { test, expect } from "./fixtures";
import { readFile } from "node:fs/promises";

test("source onboarding and availability changes", async ({ app }) => {
  await app.getByRole("button", { name: "Data sources" }).click();
  await app.getByRole("button", { name: "Add source" }).click();
  await expect(app.locator(".wizard-steps li")).toHaveCount(9);
  await app.getByLabel("Source ID").fill("new-city");
  await app.getByLabel("Municipality", { exact: true }).fill("New City");
  await app.getByRole("button", { name: "2. Provider" }).click();
  await app.getByLabel("Dataset ID").fill("permits");
  await app.getByRole("button", { name: "3. Records endpoint" }).click();
  await app.getByLabel("Records URL").fill("https://example.org/rows");
  await app.getByRole("button", { name: "4. Metadata endpoint" }).click();
  await app.getByLabel("Metadata URL").fill("https://example.org/meta");
  await app.getByRole("button", { name: "5. Record key" }).click();
  await app.getByLabel("Record identity field").fill("id");
  await app.getByRole("button", { name: "6. Field mapping" }).click();
  await app.getByLabel("Source field", { exact: true }).fill("permit");
  await app.getByRole("button", { name: "9. Review" }).click();
  await app.getByRole("button", { name: "Save source" }).click();
  await expect(app.getByText("Source registered.")).toBeVisible();
  await app.getByLabel("Managed source").selectOption("new-city");
  await app.getByRole("button", { name: "Disable source" }).click();
  await expect(app.getByText("Source disabled.")).toBeVisible();
  await app.getByRole("button", { name: "Edit source" }).click();
  await expect(app.getByLabel("Municipality", { exact: true })).toHaveValue("New City");
});

test("inspect stage graph, timeline and logs", async ({ app }) => {
  await app.getByRole("button", { name: "Pipeline runs" }).click();
  await app.getByRole("button", { name: /Inspect/ }).click();
  await expect(app.getByRole("heading", { name: "Stage execution graph" })).toBeVisible();
  await app.getByRole("button", { name: /normalize.*succeeded/ }).click();
  await expect(app.getByRole("heading", { name: "normalize" })).toBeVisible();
  await expect(app.getByRole("heading", { name: "Gantt timeline" })).toBeVisible();
  await app.getByText(/normalize · succeeded/).click();
  await expect(app.locator(".log-list pre")).toBeVisible();
});

test("save a view, compare fields and export parquet", async ({ app }) => {
  await app.getByRole("button", { name: "Permit explorer" }).click();
  await app.getByLabel("View name").fill("City permits");
  await app.getByRole("button", { name: "Save view" }).click();
  await app.getByLabel("Saved view").selectOption("City permits");
  await app.getByRole("button", { name: "Compare" }).click();
  await expect(app.getByRole("heading", { name: "Split-pane field diff" })).toBeVisible();
  await expect(app.getByText("P-099")).toBeVisible();
  const downloadPromise = app.waitForEvent("download");
  await app.getByRole("button", { name: "Export Parquet" }).click();
  const download = await downloadPromise;
  expect(download.suggestedFilename()).toBe("permit-summaries.parquet");
  const bytes = await readFile((await download.path())!);
  expect(bytes.subarray(0, 4).toString()).toBe("PAR1");
  expect(bytes.subarray(-4).toString()).toBe("PAR1");
});

test("quality charts and isolated rule and weight previews", async ({ app }) => {
  await app.getByRole("button", { name: "Data quality" }).click();
  await expect(app.getByRole("heading", { name: "Completeness heatmap and trends" })).toBeVisible();
  await app.getByRole("button", { name: /test-city.*permit_number/ }).click();
  await expect(app.getByText(/1 of 1 populated/)).toBeVisible();
  await app.getByRole("button", { name: "Run preview" }).click();
  await expect(app.getByText("Preview score 90 / 100")).toBeVisible();
  await app.getByRole("button", { name: "Confidence analysis" }).click();
  await app.getByRole("button", { name: "Run preview" }).click();
  await expect(app.getByText("Preview score 90 / 100")).toBeVisible();
});

test("lineage graph and spatial layer controls", async ({ app }) => {
  await app.getByRole("button", { name: "Permit explorer" }).click();
  await app.getByRole("button", { name: /Trace/ }).click();
  await expect(app.getByRole("heading", { name: "Directed lineage graph" })).toBeVisible();
  await app.getByRole("button", { name: "permit: Source field" }).click();
  await expect(app.getByText("permit · Source field")).toBeVisible();
  await app.getByRole("button", { name: "Geographic coverage" }).click();
  await app.getByLabel("Spatial layer").selectOption("cells");
  await expect(app.getByText(/Deck cells show approximate footprints/)).toBeVisible();
});
