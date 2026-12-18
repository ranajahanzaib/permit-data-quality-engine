# Architecture and implementation boundaries

## Implemented data path

```mermaid
flowchart LR
  Registry[Versioned source registry + mappings] --> CLI[Go discovery and bounded ingestion CLI]
  CLI --> Provider[Official Socrata / ArcGIS / CARTO / CKAN APIs]
  CLI --> Raw[(SeaweedFS S3-compatible local artifacts)]
  CLI -->|versioned process contract| Rust[Rust quality engine]
  Rust --> Canonical[(PostgreSQL + PostGIS canonical permits)]
  CLI --> Runs[(runs, checkpoints, raw metadata)]
  API[Go authenticated API] --> Canonical
  API --> Runs
  Web[Next.js workspaces] -->|server-side proxy| API
  Web -->|metadata only| Provider
  Canonical --> Analytics[Polars snapshot publisher]
  Analytics --> Parquet[(Immutable partitioned Parquet)]
  Analytics --> DuckDB[DuckDB summaries + manifest]
```

The Go CLI supports direct bounded ingestion and a PostgreSQL-backed worker mode. The API queues bounded per-source jobs; workers use `FOR UPDATE SKIP LOCKED`, source advisory locks held across each ingestion, leases, one-second heartbeats, stale-lease recovery, retry limits, cancellation requests, per-source schedules, and mode-scoped snapshot, full-refresh, and cursor-backfill checkpoints. Backfill streams use stable caller keys and resume their own cursor without changing the snapshot checkpoint. Full refreshes never infer deletion from missing rows. A worker transaction turns due schedules into bounded durable jobs, persists the next due time, and skips a source while another job is active. Schedules can be paused or resumed through the source inspector. `make worker` runs a worker on the host so source APIs remain reachable. The `make ingest` command remains available for direct bounded operations. The pipeline discovers metadata before each run, refuses a source without a stable discovered identity, writes each provider page to object storage, processes each row through the Rust service, and commits raw-artifact metadata, canonical upserts, and the page checkpoint in one PostgreSQL transaction. Object upload happens before the database transaction, so a failed transaction can leave an unreferenced object; run-scoped keys and SHA-256 metadata support the [storage reconciliation workflow](pipeline-storage.md). Stage history and per-source raw retention are also available. Source freshness is not inferred from permit application or issuance dates.

The Go API returns aggregate counts, cursor-paginated run summaries, privacy-limited permit summaries, quality-violation counts, human-reviewed duplicate candidates, per-record lineage, health/readiness checks, a basic Prometheus request counter, sync job enqueue/status/cancel/retry operations, persisted schedule management, and incident listing/lifecycle operations. The API requires a database-backed eight-hour session and enforces administrator, data engineer, quality reviewer, and read-only analyst roles. Login passwords come from environment variables and are derived with PBKDF2-HMAC-SHA256; opaque session tokens are stored only as SHA-256 digests. Cookie-authenticated writes require an allowed Origin, and login is rate limited. Operational mutations and duplicate decisions write audit events with the authenticated actor. Failed worker jobs open or reopen deduplicated incidents in the same transaction as the job state change. Browser proxy routes forward sessions while keeping database details server-side. Permit, candidate, and lineage summaries exclude original field values and raw source payloads. Public projections apply the configurable [privacy policy](privacy.md).

Raw responses are retained as the exact provider response bytes with a SHA-256 digest, byte length, source, run, and page number. Canonical records now point to the exact raw artifact page that produced their current values; existing single-page runs are backfilled without inferring a page for multi-page runs. Record lineage shows the source object key, digest, field mapping identifiers, quality findings, and processing/source runs while omitting original values and payload bytes. `connectors.DecodeRawPage` reconstructs the same provider-independent record shapes used by ingestion for Socrata, ArcGIS REST, CARTO, and CKAN, with bounded input, preserved JSON number precision, ArcGIS geometry, and strict envelope checks. Operators can queue a bounded replay from pipeline run history. The worker validates source ownership, verifies each stored length and SHA-256 before decoding, processes records under the current quality contract, and stores a new run linked to the original. Replay does not create raw artifact copies or mutate source checkpoints. The current endpoint and UI do not yet offer mapping selection, partial record selection, or replay diff review.

The Python analytics command reads consistent operational history, writes partitioned Zstandard Parquet, produces DuckDB summaries, hashes every Parquet artifact, and atomically publishes the snapshot directory with a manifest. A read-only DuckDB service provides bounded analytical queries through the authenticated Go API. See [analytical storage](analytical-storage.md). `make analytics` writes local snapshots under ignored `data/published/`. The Reports workspace exports the current quality snapshot as JSON or CSV and downloads published HTML, PDF, CSV and Parquet report bundles. The [report workflow](quality-reports.md) captures versioned aggregate snapshots in a read-only repeatable-read transaction.

## Connector behavior

| Provider    | Metadata                               | Record paging                                                     | Identity behavior                                                                                                  |
| ----------- | -------------------------------------- | ----------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------ |
| Socrata     | View metadata and column list          | Bounded SoQL offset pages                                         | Orders only when registry identity is reviewed; Seattle is refused for ingestion while identity remains unverified |
| ArcGIS REST | Layer metadata and fields              | Object-ID-ordered offset pages with transfer-limit awareness      | Requires advertised object ID field                                                                                |
| CARTO       | Fixed read-only `LIMIT 0` schema query | `cartodb_id` keyset pages; table identifier is strictly validated | Requires `cartodb_id` in every fetched row                                                                         |
| CKAN        | Package and DataStore resource schema  | DataStore offset pages                                            | Uses DataStore `_id` or a reviewed CSV identity                                                    |

All outbound connector HTTP uses timeouts, redirect rejection and bounded response bodies. The live metadata discovery command reached all six configured official sources. That confirms metadata reachability and schema extraction, not source legal review or ongoing availability.

## Local services

`compose.yaml` defines loopback-bound PostGIS, SeaweedFS S3, Rust quality engine, Go API, and Next.js services. `make dev` runs the built Next.js server on the host because this local Docker network cannot reach municipal APIs; `make ingest` also uses the host process. `make test`, `make build`, `make analytics`, and `make down` cover the implemented services.

## Current scope limits

Per-source interval scheduling, bounded full-refresh/cursor-backfill modes, and page-level replay are implemented. Source-aware incremental synchronization, advanced catch-up policy, Cloudflare R2 deployment configuration, full Prometheus/Grafana deployment, and a deterministic offline demo are outside the current implementation. Ingestion persists provider metadata snapshots and the registry compares parsed fields; browser-only source checks do not persist snapshots. The alert service evaluates source availability, staleness, schema, volume, completeness and confidence changes, and delivers queued notifications. See [incident alerting](incident-alerting.md). Duplicate discovery uses indexed candidate blocking and the quality engine’s probabilistic matcher. Reviewed merges preserve original records and can be reversed. Schema review gates publication until approved replay succeeds. See [entity resolution and schema review](entity-resolution.md). The map uses verified provider coordinates and server-side PostGIS aggregates, but reviewed municipality boundaries and jurisdiction checks are not configured. Category-specific aggregates use stored canonical categories; unmapped categories remain unclassified. Source onboarding and editing, global search, and interactive operational workflows are available in the web workbench. See [interactive workspaces](web-workspaces.md). Confidence is stored as a quality score, with versioned record and source snapshots and explicit rescoring. See [confidence methodology](confidence-methodology.md). No performance benchmark results are claimed.
