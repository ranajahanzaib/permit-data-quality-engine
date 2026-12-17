# Entity resolution and schema review

## Candidate discovery

Run `POST /v1/duplicates/discover` as an administrator or data engineer. An optional `source` query parameter restricts results to pairs involving that source. SQL blocks candidates by municipality and matching fingerprint, permit-number prefix, or parcel identifier. The quality engine scores bounded batches using permit number, address, parcel, date, category, geographic, description and comparable valuation evidence. Parent and child relationships are classified separately. No match is merged automatically.

The default limit is 100 candidates per record. Set `MATCH_CANDIDATES_PER_RECORD` to a value from 1 to 1000 to change it. The response reports truncated blocks. Discovery aborts without committing if more than 100,000 candidates are examined; narrow the request by source and review truncated blocks before relying on coverage. The API requires access to the quality engine through `QUALITY_ENGINE_URL`.

## Review and merge

1. List candidates with `GET /v1/duplicates` and inspect the evidence.
2. Confirm a duplicate with `PATCH /v1/duplicates/{reviewID}` and `{"status":"confirmed_duplicate"}`. Other review decisions remain available without merging.
3. Submit `POST /v1/duplicates/{reviewID}/merge` with `{"winner":"left","fieldSources":{"issuance_date":"other"}}`. Unspecified fields come from the winner. Coordinates must be selected together. Only records in the same municipality can be merged, and each record can belong to one active merge.
4. Inspect `GET /v1/merges`. Reverse with `POST /v1/merges/{mergeID}/reverse`.

Quality reviewers and administrators can confirm and reverse merges. Merges are logical projections over the original records. They preserve original values and apply selected fields to the public winner. Reversal restores both records. Subsequent source updates remain visible through the selected fields. Merge changes invalidate older analytical snapshots and rebuild the public search index.

## Schema changes

Ingestion compares provider metadata against the approved baseline. Field removal, type changes, identity changes, stricter nullability, and unavailable comparison evidence require review. Compatible additions can advance the baseline. Breaking changes preserve bounded raw pages, open a schema review incident and leave existing canonical records and checkpoints unchanged.

1. Inspect `GET /v1/schema-reviews?source=<source-id>` for the baseline, proposed fields, changes, and run ID.
2. Review the source mapping and update it when needed. Submit `POST /v1/schema-reviews/{sourceID}/{hash}/approve` with `{"approve":true}`.
3. Queue the returned run through `POST /v1/runs/{runID}/replay`. Set `maxPages` to cover all stored pages. Approved schema replays publish atomically after processing all pages without quarantined records or error/critical validation findings.
4. A successful replay advances the baseline and resolves the matching incident. Failed replay leaves the review available for retry.

Approval requires an administrator, data engineer or quality reviewer. Replay requires an administrator or data engineer.

## Distribution validation

Completed ingestion runs capture categorical permit and confidence histograms. Comparable runs share source, mode and page count. The total variation rule compares histogram proportions when both samples meet the minimum size. The volume rule compares record counts with the mean and sample standard deviation of at least five comparable historical runs. A zero standard deviation produces no z-score finding.

Read findings at `GET /v1/quality/distribution-violations`. Read or update thresholds at `/v1/quality/distribution-policy` with GET or administrator-only PUT. Findings retain the baseline run and measured evidence where applicable and open a distribution incident for review. Threshold changes apply to future runs.
