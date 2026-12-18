# PermitSignal

**Trust every record.** PermitSignal is an operational workbench for municipal building permit data reliability.

![PermitSignal Data Reliability Overview](docs/screenshots/overview.png)

## What it solves

Municipal building permit datasets are published across heterogeneous open-data platforms (Socrata, ArcGIS REST, CARTO, and CKAN) with differing schemas, coordinate conventions, and update cadences. PermitSignal provides a single operational pipeline and workbench to check upstream availability, ingest bounded snapshots with raw artifact provenance, normalize and validate records through a deterministic quality engine, score record confidence, and inspect spatial and field-level reliability.

## Workbench gallery

### Geographic coverage & spatial aggregates

Low-zoom views use bounded PostGIS spatial aggregates (`135 / 136` verified locations in the Chicago sample) rendered with MapLibre GL JS over OpenStreetMap tiles.

![PermitSignal Geographic Coverage](docs/screenshots/geographic-coverage.png)

### Permit explorer & privacy-limited summaries

Browse stored canonical permit summaries, filter by permit number, municipality, or source, and stream matching privacy-limited summaries to CSV without loading the full dataset into browser memory.

![PermitSignal Permit Explorer](docs/screenshots/permit-explorer.png)

### Record lineage & raw capture provenance

Trace any canonical record back to its raw S3-compatible object key, byte length, SHA-256 digest, field-level transformations, and stored validation findings without exposing raw municipal payloads.

![PermitSignal Data Lineage](docs/screenshots/data-lineage.png)

### Data quality & validation findings

Inspect stored rule violations by severity across canonical records.

![PermitSignal Data Quality](docs/screenshots/data-quality.png)

## Current capabilities

PermitSignal includes six municipal source definitions, live metadata checks for Socrata, ArcGIS REST, CARTO, and CKAN, bounded Go ingestion and worker workflows, a Rust normalization/validation/confidence engine, PostgreSQL with PostGIS, an authenticated Go operations API, and a Python/Polars/DuckDB analytical publisher.

- **Authenticated operations API**: Enforces four roles (`administrator`, `data_engineer`, `quality_reviewer`, `read_only_analyst`), database-backed opaque sessions, mutation-origin checks, and audit events.
- **Operational API contracts**: Documents the session-authenticated endpoints in [OpenAPI](docs/operational-api-openapi.yaml) and provides a generated TypeScript client in [packages/api-client](packages/api-client/README.md), including live event streaming.
- **Bounded ingestion & replay**: Stores raw provider pages in local S3-compatible storage (SeaweedFS), normalizes records, persists quality findings and field provenance, tracks runs, and advances per-source checkpoints transactionally. Operators can replay stored pages with length and SHA-256 verification.
- **Operational web workbench**: Provides source onboarding and management, interactive run inspection, saved permit views and CSV/Parquet exports, quality and confidence previews, duplicate review, directed lineage, incidents, reports, and spatial layers. See [interactive workspaces](docs/web-workspaces.md).
- **Analytical publishing**: Exports consistent snapshots from PostgreSQL into partitioned Zstandard Parquet and DuckDB summaries with SHA-256 manifests.

Local Compose startup, migrations, bounded Chicago ingestion and replay, API-queued worker execution, cancellation, live 6-source metadata checks, and Parquet publication have been exercised. The local database contains a small bounded Chicago sample; it does not represent broad coverage across the six configured datasets.

## Scope and limitations

Municipal boundary checks are unavailable because reviewed boundary datasets are not configured. No source-specific incremental cursor has been verified. Deployment to Cloudflare R2, an offline demonstration dataset, and deployment to additional environments require separate configuration. Duplicate merges and reversals are available through the operational API. Confidence is a versioned data-quality score, not a calibrated probability. Record and source score history and explicit rescoring are documented in the [confidence methodology](docs/confidence-methodology.md). Incident policies and notification delivery are documented in [incident alerting](docs/incident-alerting.md). See [architecture](docs/architecture.md), [source terms and data handling](docs/data-sources.md), [geographic coverage](docs/geographic-coverage.md), and [security status](docs/security.md).

## Run locally

Requires Docker Compose, Node.js/pnpm, Go, Rust, and `uv` for the full local stack. Package versions are resolved by package managers and lockfiles are committed.

```sh
cp .env.example .env
make setup
make dev
make migrate
make seed
```

`make dev` starts PostGIS, SeaweedFS S3, the Rust service, and the Go API in Compose, builds the web app, and runs its production server on the host so read-only source checks can use the host's network. It prints the selected local URL, starting at port 3000 and choosing another available port when needed. Direct `docker compose up` also includes the web container, but host-run Next.js is the supported route for live upstream checks.

Sign in with one of the four accounts configured by the `PERMITSIGNAL_*_PASSWORD` variables in `.env`; the checked-in values are local examples only. Replace them and enable secure cookies before any deployment.

### Ingestion, worker, analytics, and tests

In one shell, run `make worker` to start the PostgreSQL-leased worker on the host; in another, use the source inspector to choose a bounded snapshot, full refresh, or cursor backfill.

- **Direct bounded snapshot**:
  ```sh
  make ingest SOURCE_ID=chicago-building-permits MAX_PAGES=1 PAGE_SIZE=100
  ```
- **Isolated full traversal**:
  ```sh
  MODE=full_refresh make ingest SOURCE_ID=chicago-building-permits
  ```
- **Resumable provider-cursor backfill**:
  ```sh
  MODE=backfill START_CURSOR=100 BACKFILL_KEY=historical-1 make ingest SOURCE_ID=chicago-building-permits
  ```

The backfill key is stable across retries; an omitted key is deterministically derived from cursor and bounds. A full refresh never infers deletion from missing rows. Host execution preserves municipal network access while PostGIS, S3 storage, API, and Rust engine remain local. A source without a verified stable record identity is refused.

- **Publish local Parquet & DuckDB snapshot**: `make analytics`
- **Run Go, Python, Rust tests & Next.js build**: `make test`
- **Build all services**: `make build`

## Documentation

- [Architecture](docs/architecture.md) and [connector development](docs/connector-development.md)
- [Canonical schema](docs/canonical-schema.md) and [data lineage](docs/data-lineage.md)
- [Analytical storage](docs/analytical-storage.md), [verification](docs/testing.md), [benchmarks](docs/benchmarks.md) and [monitoring](docs/monitoring.md)
- [Quality report snapshots](docs/quality-reports.md)
- [Pipeline stages and raw storage lifecycle](docs/pipeline-storage.md)
- [Connector resilience and dead letters](docs/connector-resilience.md)
- [Deployment](docs/deployment.md), [observability](docs/observability.md) and [troubleshooting](docs/troubleshooting.md)
- [Normalization](docs/normalization.md), [validation](docs/validation-rules.md) and [confidence methodology](docs/confidence-methodology.md)

See [entity resolution and schema review](docs/entity-resolution.md) for duplicate decisions, reversible merges and distribution validation.

## Source attribution and data use

Field redaction and retention workflows are documented in [privacy controls](docs/privacy.md). Source links and known terms are listed in [`configs/sources/registry.json`](configs/sources/registry.json) and [docs/data-sources.md](docs/data-sources.md). No municipal record extracts are included in this repository. Explicit ingestion stores original source pages locally; those pages may contain personal information. Review each publisher's terms and applicable privacy obligations before ingestion, retention, display, or redistribution.

## License & Custom Work

[![Hire me](https://img.shields.io/badge/Open%20to%20work-work%40withrana.com-brightgreen)](mailto:work@withrana.com) [![LinkedIn](https://img.shields.io/badge/LinkedIn-workwithrana-0A66C2?style=flat&logo=linkedin&logoColor=white)](https://www.linkedin.com/in/workwithrana)
[![Upwork](https://img.shields.io/badge/Upwork-Hire%20Me-14A800?style=flat&logo=upwork&logoColor=white)](https://www.upwork.com/freelancers/~01bbcf6edb91a8df5f)
[![Contra](https://img.shields.io/badge/Contra-Hire%20Me-000000?style=flat)](https://contra.com/ranajahanzaib/)

**License:** MIT, see [LICENSE](LICENSE). Free for personal, academic, and commercial use. This project does not license municipal datasets or third-party map services. See [source terms](docs/data-sources.md).

**Author:** Rana Jahanzaib

**Need this built for your stack?** Email me what you're working on: work@withrana.com
