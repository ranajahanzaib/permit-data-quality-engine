# Benchmarks

No performance targets or measured results are published yet. Use the following local procedures to establish a baseline for a specific environment. Record the commit, hardware, operating system, service versions, dataset size, page bounds and whether caches were warm. Run multiple trials and report the median and range.

## Quality engine

Run the Rust tests first, then time the workspace test suite from the repository root. Separate compilation from subsequent runs.

```sh
cd engines/quality-engine
cargo test --workspace --locked
/usr/bin/time -p cargo test --workspace --locked
```

This measures test-suite wall time, including test startup. It is not a per-record throughput measurement. For service latency, start the local stack and send the same synthetic request repeatedly to `/v1/process`.

```sh
curl -fsS http://127.0.0.1:18182/v1/process \
  -H 'Content-Type: application/json' \
  -d '{"source_id":"chicago-building-permits","municipality_id":"chicago","source_record_id":"benchmark-1","raw_record":{"permit_":"TEST-1"}}' \
  -o /dev/null -w 'status=%{http_code} seconds=%{time_total}\n'
```

Repeat after a warm-up and collect the response times. Record concurrency and request size if running a load generator. Use synthetic data and avoid exposing the quality endpoint publicly.

## Ingestion

With a disposable local stack and a reviewed source, time a bounded ingestion.

```sh
/usr/bin/time -p make ingest SOURCE_ID=chicago-building-permits MAX_PAGES=1 PAGE_SIZE=100
```

Record the run's actual processed count and pages from Pipeline Runs. Divide processed records by elapsed seconds for end-to-end throughput. Network latency and source changes affect results. The snapshot checkpoint advances, so repeated runs may process different records or reach the end of the source. For comparable trials, use a controlled fixture and restore the same database and object-store state between trials. Do not reset shared environments.

## Analytical publication

After loading a fixed local dataset, time publication from the repository root.

```sh
/usr/bin/time -p make analytics
```

Inspect the new snapshot's `manifest.json` for record count, artifact sizes and hashes. Each run creates a new directory under `data/published/`; account for available disk space. Compare elapsed time and total artifact bytes for equal input data. Publication includes database reads, conversion, compression and summary generation.

The repository does not yet include a dedicated benchmark harness or `make benchmark` target. These procedures are manual baselines and should be supplemented with controlled load tests before setting capacity limits.
