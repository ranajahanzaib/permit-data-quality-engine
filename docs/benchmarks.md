# Benchmarks

Run `make benchmark` with PostgreSQL and the object store available. Start the local services with `docker compose up -d --wait postgres object-store`. Install the Go, Rust, Python and uv toolchains first. The harness creates and removes a uniquely named database and bucket. It requires database creation and object-store permissions.

The command runs optimized Rust normalization, validation and adjacent-pair duplicate matching, followed by a disposable two-source ingestion and publication workload. It measures sequential ingestion, concurrent reprocessing, publication, analytical query latency, authenticated API latency and resident memory. Output contains measured values and the environment used for that run.

## Workload controls

- `BENCH_RECORDS` controls the Rust dataset size, from 2 to 1,000,000. The default is 10,000.
- `BENCH_INGEST_RECORDS` controls records per source, from 2 to 2,000. The default is 200.
- `TEST_DATABASE_URL` selects the PostgreSQL administrative connection. It defaults to the local Compose database.
- `TEST_S3_ENDPOINT`, `TEST_S3_ACCESS_KEY` and `TEST_S3_SECRET_KEY` select the object store.

For example, run `BENCH_RECORDS=50000 BENCH_INGEST_RECORDS=1000 make benchmark`.

## Method

The Rust measurements use in-memory synthetic records and exclude compilation and input generation. Matching compares adjacent records, so it measures pair scoring rather than candidate discovery. The reported resident size is sampled after the operations and includes the retained dataset.

The pipeline measures a first sequential load and then an identical two-worker reprocessing pass. These phases have different database and cache states, so their rates should be interpreted with that difference in mind. The analytical query reads a published Parquet snapshot. API requests use a signed-in local session and retrieve a bounded page. Each latency measurement has one warm-up and 30 timed requests, with median and nearest-rank p95 reported. The Python RSS value is the harness process high-water mark, not the combined memory of its child services.

Record the commit, hardware, operating system, workload settings and service versions when comparing runs. Repeat measurements and report the median and range. These synthetic workloads do not establish production capacity.
