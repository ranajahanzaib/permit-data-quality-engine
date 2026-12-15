# Troubleshooting

Start with `docker compose ps`, the [health checks](observability.md) and the affected run or job in the workbench. Record source and run IDs before investigating. Keep raw payloads and credentials out of support messages.

## Startup and authentication

- **Database connection refused** — Check the PostGIS container, host port and `DATABASE_URL`. Run `make migrate` and `make seed` after the database is healthy.
- **Missing tables or sources** — Apply migrations to the same database used by the API and worker. Rerun `make seed` after updating the registry.
- **Login fails** — Check the role password variables in `.env` and restart the API after changing them. Repeated attempts are rate limited. Verify that secure cookies are disabled only for local HTTP and enabled for HTTPS.
- **Writes return an origin error** — Compare the browser URL with `PERMITSIGNAL_ALLOWED_ORIGINS`. Include the selected port and restart the API after changing the setting.

## Source and worker failures

- **Discovery fails** — Run `cd services/ingestion && go run ./cmd/ingestion discover <source-id>` from a host with upstream network access. Check the official endpoint and provider response. Redirects and oversized responses are rejected.
- **Identity is unverified** — Review the provider schema and stable record key. Socrata requires a reviewed registry identity; CKAN requires DataStore `_id` or an explicitly configured CSV identity. Do not substitute a permit number without checking uniqueness and stability.
- **Queued job stays queued** — Start `make worker` and check its database, S3 and quality service settings. A running job for the same source can delay a queued job. Check the job's lease and cancellation state.
- **Quality service errors** — Check the quality engine health route and `QUALITY_ENGINE_URL`. Verify that the registry points to a mapping with the matching source ID and supported target names.
- **Object store errors** — Check the SeaweedFS container, endpoint, bucket and credentials. Failed database transactions can leave uploaded objects without references. Use the [storage reconciliation workflow](pipeline-storage.md) to inspect and remove eligible orphans.

## Data and replay

- **Missing lineage artifact** — Older multi-page runs may lack an unambiguous page reference. Only single-page runs are automatically backfilled. Inspect the run and artifact metadata without exposing raw data.
- **Replay fails integrity checks** — Confirm the object is present and its size and SHA-256 match the stored metadata. Preserve the original object for investigation. Replay uses the current mapping and does not advance source checkpoints.
- **Unexpected confidence** — Review completeness, validation findings and the profile version. Freshness is unobserved in the current implementation. See [confidence methodology](confidence-methodology.md).
- **No map points** — Verify source coordinate mappings and valid latitude/longitude pairs. The map excludes unverified or invalid locations and has no reviewed municipality boundaries.
- **Analytics output is empty** — Check canonical record counts and the database URL used by `make analytics`. An empty source database produces a manifest without Parquet files.

For persistent failures, inspect `docker compose logs api` or `docker compose logs quality-engine` and the host worker output. Include sanitized error classes, timestamps, source IDs and run IDs in the incident record.

See [connector resilience](connector-resilience.md) for circuit recovery, CSV checkpoints and dead-letter inspection.
