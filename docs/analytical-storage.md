# Analytical storage

The publisher reads a consistent PostgreSQL snapshot in a read-only, repeatable-read transaction. It streams rows through Polars into Zstandard Parquet and uses DuckDB for summaries and queries. Publications are immutable directories under `data/published/` by default.

## Publish

Start the database, apply migrations with `make migrate`, and ingest a bounded source. Run `make analytics` from the repository root. To choose an output directory, run from `services/analytics` with `DATABASE_URL` set.

```sh
uv run --locked permitsignal-analytics publish --output ../../data/published
```

Each publication uses a UTC timestamp and random suffix. The publisher atomically renames a temporary directory after writing the manifest and files. The manifest lists dataset row counts, partitioning, summaries, and each artifact's relative path, byte size and SHA-256. Empty datasets have no Parquet files. Verify hashes when copying snapshots.

| Dataset | Contents |
| --- | --- |
| `canonical_permits` | Current permit records, partitioned by municipality and last-seen month |
| `record_versions` | Content, mapping and contract changes observed for each record |
| `quality_violations` | Current rule violations without raw values or explanations |
| `source_health_history` | Versioned reliability scores and observation windows |
| `field_completeness_history` | Populated and total counts for required fields at run completion |
| `schema_change_history` | Metadata fingerprint transitions, field changes and risk where supported |
| `ingestion_performance_history` | Completed run duration, counts and throughput |
| `confidence_distributions` | Daily observations grouped by methodology and score band |
| `duplicate_analysis` | Daily pair counts and average scores by source pair, status and algorithm |

Historical datasets other than canonical permits are partitioned by observation month. The history migration establishes a current baseline for existing records and captures subsequent changes. Earlier record versions and field completeness observations cannot be reconstructed. Completeness counts cover the source's current canonical records when a run finishes. Schema field detail is available for Socrata, ArcGIS REST, CARTO and newly discovered CKAN metadata when supplied. Older CKAN snapshots may lack field detail.

## Query

With the Compose stack running, authenticate to the operational API and use these GET endpoints.

- `/v1/analytics/snapshots` lists published snapshot identifiers and datasets.
- `/v1/analytics/query/{dataset}` returns `snapshotId`, `dataset`, `items` and `nextOffset`. All datasets in the table are supported. `source-summary` aggregates current records by source and municipality.

Optional parameters are `snapshot` (defaults to the latest publication), `source` (source identifier), `limit` (1–500, default 100) and `offset` (0–1,000,000, default 0). Duplicate analysis matches either source in the pair. Use the returned snapshot identifier and next offset for consistent pagination. The API requires an authenticated session and returns 400 for invalid parameters, 404 for unknown or unavailable datasets and snapshots, and 503 when the query service is unavailable.

The internal query service reads the published directory through a read-only mount. It accepts only named datasets and bounded filters, and omits raw fields, violation payloads and other JSON evidence from API responses. Schema change details contain field names and types. For host development, run `make analytics-api` and set `ANALYTICS_URL=http://127.0.0.1:18183` on the Go API if needed. `ANALYTICS_SNAPSHOT_DIR` and `ANALYTICS_BIND` configure the service directly.

For direct DuckDB access to canonical files, use the original file columns.

```sql
SELECT municipality_id, source_id, count(*) AS records
FROM read_parquet('data/published/<snapshot-id>/canonical_permits/**/*.parquet',
                  hive_partitioning=false)
GROUP BY 1, 2 ORDER BY 1, 2;
```

Published files may contain sensitive fields. Restrict filesystem access. Privacy revisions invalidate older snapshots for API queries. Use the [privacy purge workflow](privacy.md) to remove obsolete files. General age-based snapshot retention is not automated.

## Verification

Run `uv run --locked pytest` from `services/analytics`. Set `TEST_ANALYTICS_DATABASE_URL` to an isolated PostgreSQL database to exercise migration, publication and queries. The test creates and removes a temporary schema.
