# Pipeline stages and raw storage lifecycle

Apply migration 0009 with `make migrate` before running the updated API or workers.

## Stage history

Ingestion records discovery, page fetch, upload and page processing/commit stages. Raw replay records page reads and processing. Each invocation stores its status, sequence, start and finish, duration, record counts and throughput. Processing counts reflect committed records. Failed stages retain an error class without raw payloads. Worker lease recovery marks unfinished stages failed or cancelled. A direct CLI process killed without a worker lease can leave a stage marked running.

Use the authenticated `GET /v1/runs/{runID}/stages` endpoint to read stage history. Runs created before migration 0009 have no stage history.

## Storage inventory

Run `make storage` to inventory current objects in the configured bucket. The response includes object and byte totals, managed references and orphans, unmanaged objects, per-source usage and configured retention days. Set `SOURCE_ID` to restrict the listing to a source. The default scan limit is 10,000 objects. If `nextAfter` is present, pass it as `STORAGE_AFTER` to continue. Totals are per page of the inventory. Versioned bucket history and delete markers are not included in these totals.

## Reconciliation

`make storage STORAGE_ACTION=reconcile` previews unreferenced managed objects older than the grace period. The default grace period is 24 hours. Set `STORAGE_GRACE_HOURS` to change it, with a minimum of one hour. Review all pages, then run the same command with `STORAGE_APPLY=true` to delete eligible objects. Continue with `STORAGE_AFTER` when provided.

Only keys matching the ingestion page layout and a registered source are eligible. The command takes the same source lock as ingestion and rechecks database references before deletion. Busy sources are skipped and can be revisited on the next pass. Unmanaged keys are never deleted. Deletion intent and completion are recorded in `raw_object_lifecycle_actions`. Interrupted deletions are resumed on the next applied run.

## Retention

Retention is disabled by default. Set an approved policy per source with:

```sh
make storage STORAGE_ACTION=policy SOURCE_ID=example STORAGE_DAYS=90 STORAGE_APPLY=true
make storage STORAGE_ACTION=retain SOURCE_ID=example
make storage STORAGE_ACTION=retain SOURCE_ID=example STORAGE_APPLY=true
```

A policy of zero days disables future retention for that source. Policy changes are audited. Retention uses artifact creation time and deletes eligible raw objects. It keeps artifact keys, hashes, lineage links and deletion timestamps in PostgreSQL. Replays requiring a removed page are refused. A deletion already requested is completed on the next applied retention pass even if the policy has since changed.

Schedule applied reconciliation and retention commands using the deployment's job scheduler after reviewing the policy and permissions. Use bounded runs and monitor errors and pending actions. Deletions require object-store delete access. On versioned stores, deleting the current object may create a delete marker; configure approved noncurrent-version lifecycle rules separately. Backups, canonical records, analytical snapshots and database metadata have separate retention requirements.

The SQL checks can be run against a migrated local database with `make test-storage-sql`.

For the Go lifecycle integration test, point `TEST_DATABASE_URL` at a migrated test database and set `TEST_S3_ENDPOINT`, `TEST_S3_ACCESS_KEY` and `TEST_S3_SECRET_KEY` for an isolated test object store. Set `TEST_S3_USE_SSL=true` when needed. Run `go test ./internal/pipeline -run TestStorageLifecycleIntegration -count=1` from `services/ingestion`. The test creates and removes a uniquely named bucket and source.
