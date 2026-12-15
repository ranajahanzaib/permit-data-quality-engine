import { test, expect } from "./fixtures";
import AxeBuilder from "@axe-core/playwright";

test("sign in rejects invalid credentials and sign out clears the workspace", async ({ app }) => {
  await app.getByRole("button", { name: "Sign out" }).click();
  await expect(app.getByRole("heading", { name: "Sign in" })).toBeVisible();
  await app.getByLabel("Username").fill("operator");
  await app.getByLabel("Password").fill("wrong");
  await app.getByRole("button", { name: "Sign in securely" }).click();
  await expect(app.getByText("Invalid credentials")).toBeVisible();
});

test("source inspection, filtering, synchronization and scheduling", async ({ app }) => {
  await app.getByRole("button", { name: "Data sources" }).click();
  await app.getByPlaceholder("Search municipality or dataset…").fill("no match");
  await expect(app.getByText("No sources match these filters.")).toBeVisible();
  await app.getByPlaceholder("Search municipality or dataset…").fill("Test City");
  await app.getByRole("button", { name: "Card view" }).click();
  await app.getByRole("button", { name: "Source details" }).click();
  await expect(app.getByRole("heading", { name: "Building permits" })).toBeVisible();
  await app.getByRole("button", { name: /Queue sync/ }).click();
  await expect(app.getByText("QUEUED", { exact: true })).toBeVisible();
  await app.getByRole("button", { name: "Cancel job" }).click();
  await app.getByRole("button", { name: "Save and activate" }).click();
  await expect(app.getByRole("button", { name: "Update active schedule" })).toBeVisible();
  await app.getByRole("button", { name: "Close source inspector" }).click();
  await expect(app.getByRole("heading", { name: "Data sources" })).toBeVisible();
});

test("permit search, trace, quality, schemas, incidents and reports", async ({ app }) => {
  await app.getByRole("button", { name: "Pipeline runs" }).click();
  await expect(app.getByRole("heading", { name: "Ingestion run history" })).toBeVisible();
  await expect(app.getByRole("cell", { name: "succeeded" })).toBeVisible();
  await app.getByRole("button", { name: "Permit explorer" }).click();
  const search = app.getByPlaceholder("Search permit number, municipality, or source…");
  await search.fill("missing");
  await expect(app.getByText("No stored rows.")).toBeVisible();
  await search.fill("P-100");
  await expect(app.getByRole("cell", { name: "P-100" })).toBeVisible();
  await expect(app.getByRole("link", { name: /Export matching CSV/ }))
    .toHaveAttribute("href", "/api/operations/permits/export?q=P-100");
  await app.getByRole("button", { name: /Trace/ }).click();
  await expect(app.getByRole("heading", { name: "P-100" })).toBeVisible();
  await expect(app.getByText("Canonical field provenance")).toBeVisible();
  await app.getByRole("button", { name: "Schema registry" }).click();
  await expect(app.getByRole("heading", { name: "1 stored snapshots" })).toBeVisible();
  await app.getByRole("button", { name: "Data quality" }).click();
  await expect(app.getByText("STORED VIOLATIONS")).toBeVisible();
  await app.getByRole("button", { name: "Confidence analysis" }).click();
  await expect(app.getByRole("heading", { name: "Canonical record confidence" })).toBeVisible();
  await app.getByRole("button", { name: "Duplicate review" }).click();
  await expect(app.getByRole("heading", { name: "No pending candidates" })).toBeVisible();
  await app.getByRole("button", { name: "Incidents" }).click();
  const acknowledged = app.waitForResponse(r => r.request().method() === "PATCH" && r.url().includes("/incidents/"));
  await app.getByRole("button", { name: "Acknowledge", exact: true }).click();
  expect((await acknowledged).ok()).toBeTruthy();
  await app.getByRole("button", { name: "acknowledged", exact: true }).click();
  const resolved = app.waitForResponse(r => r.request().method() === "PATCH" && r.url().includes("/incidents/"));
  await app.getByRole("button", { name: "Resolve", exact: true }).click();
  expect((await resolved).ok()).toBeTruthy();
  await app.getByRole("button", { name: "resolved", exact: true }).click();
  await expect(app.getByRole("button", { name: "Reopen" })).toBeVisible();
  await app.getByRole("button", { name: "Reports" }).click();
  await expect(app.getByRole("heading", { name: "Data quality report" })).toBeVisible();
  await expect(app.getByText("No report snapshots have been published.", { exact: false })).toBeVisible();
  const reportDownload = app.waitForEvent("download");
  await app.getByRole("button", { name: /Export JSON/ }).click();
  expect((await reportDownload).suggestedFilename()).toBe("permitsignal-quality-snapshot.json");
  await app.getByRole("button", { name: "Geographic coverage" }).click();
  await expect(app.getByRole("heading", { name: "Geographic coverage", exact: true }).last()).toBeVisible();
});

test("responsive layout and accessibility", async ({ app }, info) => {
  await expect(app.getByRole("navigation").first()).toBeVisible();
  const dimensions = await app.evaluate(() => {
    const sidebar = document.querySelector(".sidebar")!.getBoundingClientRect();
    const content = document.querySelector(".content")!.getBoundingClientRect();
    return { sidebar: sidebar.width, contentLeft: content.left, viewport: innerWidth };
  });
  expect(dimensions.sidebar).toBe(info.project.name === "mobile" ? 59 : info.project.name === "tablet" ? 220 : 244);
  expect(dimensions.contentLeft).toBe(dimensions.sidebar);
  const results = await new AxeBuilder({ page: app })
    .withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"]).analyze();
  expect(results.violations.map(v => ({ id: v.id, nodes: v.nodes.map(n => n.target) }))).toEqual([]);
});
