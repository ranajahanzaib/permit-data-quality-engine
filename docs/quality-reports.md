# Quality report snapshots

Create a report bundle from a consistent, read-only PostgreSQL transaction. The bundle contains eight reports in HTML, PDF, CSV and Parquet, an aggregate-only `snapshot.json`, and a manifest with SHA-256 hashes and file sizes.

```sh
make reports REPORT_FROM=2026-01-01 REPORT_TO=2026-02-01
make reports REPORT_FROM=2026-01-01 REPORT_TO=2026-02-01 REPORT_SOURCE=chicago-building-permits
```

Dates are UTC and the end is exclusive. The CLI also accepts timezone-aware ISO timestamps. Reports are written under `data/reports/<snapshot-id>/`. The API container mounts this directory read-only. Open Reports in the workbench to select a snapshot, report and format. The authenticated API lists snapshots at `GET /v1/reports/snapshots` and serves files at `GET /v1/reports/snapshots/{snapshotID}/{report}/{format}`. Downloads verify the manifest hash before serving.

Each report identifies its snapshot, generation time, observation period, methodology version and source references. HTML and PDF include tables, charts and methodology notes. CSV and Parquet include metadata columns. An empty report contains one row with `row_kind=metadata` and null data fields. Other rows use `row_kind=data`. CSV cells that could be interpreted as formulas are escaped.

## Methodology

- Municipality reliability averages recorded source reliability observations and counts provisional observations separately.
- Weekly source health groups completed non-replay runs by UTC week. Partial runs count as successful and cancellations remain separate.
- Data quality assessment counts current canonical records last seen in the period and their findings.
- Field completeness uses all selected current records as the denominator for each of five required fields. Missing, null and blank values are incomplete.
- Schema evolution compares consecutive recorded metadata fingerprints, including the observation preceding the period. A changed fingerprint does not establish a breaking schema change.
- Confidence distribution uses the latest score per source record within the period, separated by methodology version. Missing or out-of-range scores are unscored.
- Duplicate resolution counts current review statuses for pairs last observed in the period.
- Ingestion performance groups completed non-replay runs by UTC day and source. Throughput uses summed run duration, so it is not concurrent wall-clock throughput.

Current-state reports reflect the records and review statuses present at capture time. They cannot reconstruct earlier record states that were never retained. Historical observations depend on the history available in the database.

## Reproduction and handling

The stored aggregate snapshot can be rendered again without querying the operational database. Use a different output directory because existing snapshots are never overwritten.

```sh
cd services/analytics
uv run --locked permitsignal-analytics render-reports \
  --snapshot ../../data/reports/<snapshot-id>/snapshot.json --output /path/to/reproduced
```

The command verifies the snapshot checksum against its manifest. Reproduction uses the recorded methodology version and the matching renderer. Preserve the manifest, snapshot, dependency lockfile and renderer version with archived reports. Hashes detect changes relative to the manifest and do not establish authenticity.

Snapshots contain aggregate counts, source identifiers and source metadata links. They exclude raw permit records and field values. Review publication permissions and source terms before sharing reports. The report directory is ignored by Git and should be backed up according to local policy.

Run the analytics tests with `uv run --locked pytest` from `services/analytics`. Set `TEST_REPORT_DATABASE_URL` to an isolated PostgreSQL test database to run the aggregate-query integration test. The test creates and removes a temporary schema.
