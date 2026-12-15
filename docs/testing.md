# Verification

## Local checks

- `make test` runs the existing service tests and builds the web application.
- After installing web dependencies with `pnpm install --frozen-lockfile` in `apps/web`, run `make test-contracts` to check the quality service against the canonical JSON schema.
- Start PostgreSQL and the object store with `docker compose up -d --wait postgres object-store`, then run `make test-integration`. The suite creates a disposable database and bucket and exercises ingestion, version history, schema changes, quarantine, checkpoint rollback, worker recovery, raw replay, rescoring and publication.
- Install Chromium with `cd apps/web && pnpm exec playwright install chromium`, then run `make test-browser`. The browser suite covers desktop, tablet and mobile workflows with deterministic API fixtures and accessibility checks.

The integration harness defaults to local Compose credentials. Override `TEST_DATABASE_URL` and the `TEST_S3_*` settings only for a disposable test environment. The database account needs permission to create databases and install PostGIS.

## Visual baselines

Visual snapshots run in CI using the pinned `mcr.microsoft.com/playwright:v1.66.0-noble` image. Run the same image and browser version when reviewing or updating baselines. Set `VISUAL_BASELINES=1` when running Playwright to enable screenshot comparisons. Use `pnpm exec playwright test visual.spec.ts --update-snapshots` from `apps/web` to update them in that environment. Review the generated images before committing them.

Live upstream source checks are separate from these deterministic suites. See [benchmarks](benchmarks.md) for performance measurements.
