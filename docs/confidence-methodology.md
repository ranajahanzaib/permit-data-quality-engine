# Confidence methodology

## Record confidence

The profile in `configs/confidence-profiles/default.v1.json` weights provenance (0.30), completeness (0.25), validation (0.30), and freshness (0.15). Scores use a 0–100 scale and represent heuristic quality indicators. They do not establish legal validity or a calibrated probability.

- Provenance is 100 for stable identity with field lineage, 50 for identity without lineage, and 0 without identity.
- Completeness is the fraction of configured required fields with nonempty values. The default fields are permit number, application date, issuance date, original address and permit category.
- Validation starts at 100 and deducts 20 per error or critical finding, down to zero.
- Freshness is unobserved and remains null until a verified measurement is supported. Permit application and issuance dates are not modification timestamps.

The aggregate renormalizes weights across observed dimensions and rounds the result. Profiles must define all four nonnegative weights, sum to one, and assign positive weight to at least one observed dimension. Required fields must be unique and nonempty.

Every canonical score write captures a record observation with its methodology version, dimensions, weights, required fields, fingerprint, mapping version, run or rescore job, and evidence counts. Migration 0007 preserves the latest preexisting score with its last-seen timestamp. Legacy observations may lack weights and other evidence.

## Source reliability

The `reliability-1.0.0` methodology records a rolling seven-day window when an ingestion run finishes or a rescore completes. It excludes raw replay runs. A bounded partial run counts as a successful attempt. The dimensions are as follows.

| Dimension | Weight | Measurement |
| --- | --- | --- |
| Ingestion success | 0.25 | Successful or partial runs divided by completed attempts |
| Record quality | 0.25 | Mean current record confidence for the source |
| Freshness | 0.20 | Unobserved until a verified measurement is available |
| Schema stability | 0.15 | Fraction of consecutive metadata observations with unchanged response hashes |
| Availability | 0.15 | Successful or partial runs divided by those runs plus classified upstream failures |

The score renormalizes over observed dimensions. Fewer than three completed attempts produce a provisional observation with no aggregate score. Local failures count against ingestion success and are excluded from the availability denominator. Metadata hashes cover the entire response, so non-schema metadata changes can reduce the stability proxy. Evidence includes attempt, failure, metadata and scored-record counts. No source reliability history is inferred for periods before installation.

## Inspect history

Authenticated GET routes return up to 200 observations, newest first. Replace the identifiers and URL-encode record IDs where necessary.

```text
/v1/confidence/records/{sourceID}/{recordID}?limit=50
/v1/confidence/sources/{sourceID}?limit=50
/v1/confidence/records/{sourceID}/{recordID}?from=1.0.0&to=2.0.0
```

The same `from` and `to` comparison parameters work for source reliability. Comparisons return the latest observation for each version and a score delta when both scores exist. Inspect fingerprints and observation times before attributing a delta solely to methodology changes.

## Run a rescore job

Create a JSON profile with a new version, the four weights and a list of required fields. Reusing a registered version with different settings is rejected. Start the local stack and ensure migration 0007 has been applied, then run from the repository root.

```sh
make rescore SOURCE_ID=chicago-building-permits PROFILE=configs/confidence-profiles/example.v2.json
```

The command runs synchronously and prints the job ID when it starts. It holds the source lock used by ingestion and commits each score with its checkpoint. An interrupted or failed job can be resumed with the same ID.

```sh
make rescore RESCORE_JOB_ID=<job-uuid>
```

Job state and progress are stored in `confidence_rescore_jobs`. The job changes confidence only, leaving canonical fields and source checkpoints unchanged. To use the new profile for future ingestion, update the default profile configuration with the same version and settings and rebuild the quality service. Rescoring does not change the active default automatically.

Run the migration assertions against a migrated local database with `make test-confidence-sql`. The test uses a transaction and rolls back its fixtures.
