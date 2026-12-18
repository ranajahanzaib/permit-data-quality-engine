import { test as base, expect, type Page } from "@playwright/test";

const now = "2026-01-15T12:00:00Z";
const source = {
  id: "test-city", municipality: "Test City", region: "Illinois", country: "US",
  title: "Building permits", provider: "Socrata", datasetId: "permits",
  datasetUrl: "https://example.org/permits", endpoint: "https://example.org/rows",
  metadataEndpoint: "https://example.org/meta", license: "Public",
  coverage: "City", historicalCoverage: "2020 onward", frequency: "Daily",
  identityField: "id", incrementalField: "", notes: "Fixture",
};
const permit = { sourceId: source.id, sourceRecordId: "record-1", municipalityId: "test-city",
  permitNumber: "P-100", confidence: 85, violationCount: 1, lastSeenAt: now };
const run = { id: "123e4567-e89b-12d3-a456-426614174000", sourceId: source.id,
  state: "succeeded", mode: "snapshot", replayOfRunId: null, startedAt: now, finishedAt: now,
  pagesFetched: 1, recordsFetched: 1, recordsProcessed: 1, recordsQuarantined: 0 };
const totals = { recordCount: 1, scoredRecordCount: 1, unscoredRecordCount: 0,
  lowConfidenceCount: 0, averageConfidence: 85, lastSeenAt: now };
const schema = { id: 1, sourceId: source.id, municipality: source.municipality,
  provider: source.provider, runId: run.id, observedAt: now, sha256: "abc",
  fields: [{ name: "id", type: "text" }], fieldDetailAvailable: true };
const user = { username: "operator", role: "administrator", expiresAt: now };

async function installApi(page: Page) {
  let signedIn = false;
  let incidentStatus = "open";
  let scheduleEnabled = false;
  let jobState = "queued";
  let registry: Record<string, unknown>[] = [{ id: source.id, municipality: source.municipality, provider: source.provider,
    datasetId: source.datasetId, endpoint: source.endpoint, metadataEndpoint: source.metadataEndpoint,
    identityField: source.identityField, enabled: true }];
  await page.route("**/api/**", async route => {
    const req = route.request(), url = new URL(req.url()), p = url.pathname;
    const method = req.method();
    let body: unknown = {}, status = 200;
    if (p === "/api/auth/me") { body = signedIn ? user : { error: "Sign in required" }; status = signedIn ? 200 : 401; }
    else if (p === "/api/auth/login") {
      const credentials = req.postDataJSON();
      signedIn = credentials.username === "operator" && credentials.password === "fixture-password";
      body = signedIn ? user : { error: "Invalid credentials" }; status = signedIn ? 200 : 401;
    } else if (p === "/api/auth/logout") { signedIn = false; }
    else if (p === "/api/workspaces/sources") {
      if (method === "POST") { const item = req.postDataJSON(); registry.push(item); body = item; status = 201; }
      else body = { items: registry };
    } else if (p.startsWith("/api/workspaces/sources/") && method === "PATCH") {
      const id = p.split("/").pop(); const patch = req.postDataJSON();
      registry = registry.map(s => s.id === id ? { ...s, ...patch } : s); body = registry.find(s => s.id === id);
    } else if (p.endsWith("/stages") || p.endsWith("/logs")) {
      body = { items: [{ stage: "normalize", sequence: 1, status: "succeeded", startedAt: now, finishedAt: now,
        durationMs: 25, records: 1, processed: 1, quarantined: 0, at: now, message: "normalize stage succeeded" }] };
    } else if (p.startsWith("/api/workspaces/permits/") && p.endsWith("/versions")) {
      body = { items: [{ id: 1, observedAt: now, fields: { permit_number: "P-099" }, contentFingerprint: "old" }] };
    } else if (p.startsWith("/api/workspaces/permits/")) {
      body = { ...permit, record: { fields: { permit_number: "P-100" } }, confidence: { score: 85 } };
    } else if (p === "/api/workspaces/quality/completeness") {
      body = { items: [{ sourceId: source.id, field: "permit_number", observedAt: now, populated: 1, total: 1, ratio: 1 }] };
    } else if (p === "/api/workspaces/quality/trends") {
      body = { items: [{ day: "2026-01-15", runs: 1, succeeded: 1, partial: 0, failed: 0, recordsQuarantined: 0 }] };
    } else if (p === "/api/workspaces/quality/violations") {
      body = { items: [{ sourceId: source.id, sourceRecordId: "record-1", permitNumber: "P-100",
        violation: { rule_id: "date.format", severity: "error", explanation: "Invalid date" } }] };
    } else if (p === "/api/workspaces/quality/preview") {
      body = { violations: [], confidence: { score: 90, provenance: 100, completeness: 80, validation: 100 } };
    } else if (p === "/api/sources") body = { sources: [source] };
    else if (p === "/api/sources/test-city/check") body = { sourceId: source.id, provider: source.provider,
      status: "reachable", observedAt: now, latencyMs: 12, rows: 1, fieldCount: 2, fields: ["id", "permit"] };
    else if (p === "/api/operations/overview") body = { sourceCount: 1, canonicalRecordCount: 1, runCount: 1,
      succeededRunCount: 1, partialRunCount: 0, failedRunCount: 0, averageConfidence: 85, latestRunAt: now, observedAt: now };
    else if (p === "/api/operations/runs") body = { items: [run] };
    else if (p === "/api/operations/permits") body = { items: url.searchParams.get("q") && ! "P-100".includes(url.searchParams.get("q")!) ? [] : [permit] };
    else if (p.startsWith("/api/operations/lineage/")) body = {
      record: { ...permit, contentFingerprint: "sha256:abc", mappingVersion: "1", contractVersion: "1",
        fieldLineage: { permit_number: { sourceField: "permit", transformationId: "trim", mappingVersion: "1" } },
        violations: [], confidence: { score: 85, methodologyVersion: "1" } },
      rawArtifact: null, processingRun: run, sourceRun: run,
    };
    else if (p.endsWith("/schedule")) {
      if (method === "PUT") scheduleEnabled = req.postDataJSON().enabled;
      body = { sourceId: source.id, configured: scheduleEnabled, enabled: scheduleEnabled, intervalSeconds: 86400,
        maxPages: 1, pageSize: 100, nextRunAt: now, lastJobId: null, updatedAt: now };
    } else if (p.endsWith("/sync")) { jobState = "queued"; body = { id: 7, sourceId: source.id, state: jobState, attempts: 0, requestedAt: now }; }
    else if (p === "/api/operations/jobs/7" || p.endsWith("/cancel")) {
      if (p.endsWith("/cancel")) jobState = "cancelled";
      body = { id: 7, sourceId: source.id, state: jobState, attempts: 1, requestedAt: now, cancelRequestedAt: null };
    } else if (p === "/api/operations/quality") body = { violationsBySeverity: { warning: 1 }, observedAt: now };
    else if (p === "/api/operations/schemas") body = { items: [schema] };
    else if (p.endsWith("/diff")) body = { latest: schema, previous: null, changes: [], risk: "no_baseline", comparisonAvailable: false };
    else if (p === "/api/operations/duplicates") body = { items: [] };
    else if (p === "/api/operations/incidents" || p.startsWith("/api/operations/incidents/")) {
      if (method === "PATCH") incidentStatus = req.postDataJSON().status || incidentStatus;
      const item = { id: 1, sourceId: source.id, municipality: source.municipality, kind: "stale_source",
        severity: "warning", status: incidentStatus, title: "Stale source", details: {}, openedAt: now, updatedAt: now, assignedTo: null, resolvedAt: null };
      body = method === "PATCH" ? item : { items: url.searchParams.get("status") === incidentStatus || url.searchParams.get("status") === "all" ? [item] : [] };
    } else if (p === "/api/operations/reports/quality") body = { report: "quality", generatedAt: now, scope: "all",
      totals, sources: [{ ...totals, sourceId: source.id, municipalityId: "test-city" }],
      violationsBySeverity: { warning: 1 }, runsByState: { succeeded: 1 } };
    else if (p === "/api/operations/reports/snapshots") body = { items: [] };
    else if (p === "/api/operations/geography") {
      const coverage = { recordCount: 0, geocodedCount: 0, missingCoordinateCount: 0, partialCoordinateCount: 0,
        invalidCoordinateCount: 0, lowConfidenceGeocodedCount: 0, spatialValidationFailureCount: 0, averageConfidence: null };
      body = { observedAt: now, summary: coverage, sources: [], points: [], pointCount: 0, pointsReturned: 0,
        truncated: false, aggregated: false, aggregationMode: "none", jurisdictionAssessment: "unavailable", boundaryNote: "No boundaries" };
    } else if (p === "/api/operations/permits/export") {
      await route.fulfill({ status: 200, contentType: "text/csv", body: "permit_number\nP-100\n",
        headers: { "Content-Disposition": 'attachment; filename="permits.csv"' } }); return;
    } else { status = 404; body = { error: "Unknown fixture endpoint" }; }
    await route.fulfill({ status, json: body });
  });
  // External map tiles and fonts are unnecessary for deterministic tests.
  await page.route(/^https:\/\/(?!127\.0\.0\.1)/, route => route.abort());
}

export const test = base.extend<{ app: Page }>({
  app: async ({ page }, use) => {
    await installApi(page);
    await page.goto("/");
    await page.getByLabel("Username").fill("operator");
    await page.getByLabel("Password").fill("fixture-password");
    await page.getByRole("button", { name: "Sign in securely" }).click();
    await expect(page.getByRole("heading", { name: "Data reliability overview" })).toBeVisible();
    await use(page);
  },
});
export { expect };
