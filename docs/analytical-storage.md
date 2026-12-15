# Analytical storage

The Python publisher reads the current `canonical_permits` query from PostgreSQL, converts rows with Polars and writes an immutable local snapshot. DuckDB reads the Parquet files to calculate source counts, average confidence and violations by severity. The output is a snapshot directory under `data/published/` by default.

## Publish and inspect

Start the database and ingest a bounded source first. From the repository root run `make analytics`. To choose an output directory, run from `services/analytics` with `DATABASE_URL` set.

```sh
uv run --locked permitsignal-analytics publish --output ../../data/published
```

Each publication uses a UTC timestamp and random suffix. A temporary directory is renamed after the files and manifest are written. The manifest lists the schema version, record count, partitioning, summaries and each Parquet file's relative path, byte size and SHA-256. The publisher removes its temporary directory on failure.

```text
data/published/<snapshot-id>/
  manifest.json
  canonical_permits/
    municipality_id=<id>/reporting_month=<YYYY-MM>/part-00000.parquet
```

Reporting month is derived from the record's last-seen time, with an unknown fallback. The JSON columns retain permit fields, violations and confidence. Separate columns expose confidence dimensions and methodology version. An empty database produces a manifest without Parquet files.

From a DuckDB session, replace the path with a published snapshot's location.

```sql
SELECT municipality_id, source_id, count(*) AS records
FROM read_parquet('data/published/<snapshot-id>/canonical_permits/**/*.parquet',
                  hive_partitioning=true)
GROUP BY 1, 2
ORDER BY 1, 2;
```

Use the manifest hashes to verify copied files. Publications represent current operational state at query time and do not preserve historical versions of individual records. The publisher currently loads the query result into memory, so size workloads accordingly. No DuckDB API endpoint or automatic snapshot retention is implemented. Published data can contain sensitive fields. Restrict access and remove snapshots according to the applicable retention policy.
