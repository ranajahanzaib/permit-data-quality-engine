# Privacy controls

Review publisher terms and applicable obligations before collecting or displaying municipal records. The default policy removes common name and contact fields from public projections. Review each source's mapping and extend the policy before publishing. Field matching ignores case and underscores and applies recursively to field objects and arrays. Unmapped fields and original lineage values are excluded from public projections.

## Field redaction

Authenticated users can read `GET /v1/privacy/policy`. Administrators can replace the entire field list with `PUT /v1/privacy/policy`, using an allowed Origin and a session cookie. For example, the request body can be

```json
{"redactedFields":["applicant_name","owner_name","email","phone","original_address","latitude","longitude","permit_number","source_record_id"]}
```

The response includes a revision. Changes are audited. Public record views, history, CSV and analytical exports use the policy. Hiding either coordinate suppresses map points. Hiding the record identifier replaces it with a stable, database-keyed identifier. Hiding a permit number also replaces an identical record identifier. Configure `source_record_id` explicitly when identifiers contain other personal information. Source and municipality identifiers remain available for routing and cannot be redacted.

Search uses a dedicated index of permitted source, municipality and permit number values. Policy changes rebuild that index. The underlying database retains original values and must be restricted to trusted operators. Field rules do not detect personal information embedded in free text or unexpected field names. Review source mappings and apply additional field rules as needed. Keep raw storage, database access and snapshot directories restricted.

## Record retention

Set a per-source policy, preview eligible records, then apply it.

```sh
make privacy SOURCE_ID=chicago-building-permits PRIVACY_ACTION=policy PRIVACY_DAYS=365 PRIVACY_APPLY=true
make privacy SOURCE_ID=chicago-building-permits PRIVACY_ACTION=prune
make privacy SOURCE_ID=chicago-building-permits PRIVACY_ACTION=prune PRIVACY_APPLY=true
```

Pruning deletes canonical records whose last observation is older than the policy and removes their versions and dependent record history. Set days to zero to disable the policy. A later ingestion can recreate records that are still supplied by the publisher. Schedule pruning after ingestion as required.

Raw pages have a separate source policy based on artifact creation time. Configure and apply it using the [storage lifecycle workflow](pipeline-storage.md). Schedule both workflows when both forms of data must expire.

## Source erasure

Source erasure disables the source and its schedules, cancels outstanding jobs, removes canonical records and history, clears checkpoints and dead letters, and deletes managed raw objects and their versions. It retains operational identifiers, hashes, timestamps and audit evidence. The source cannot be ingested or re-enabled after erasure. The operation requires object-store list and delete permissions.

```sh
make privacy SOURCE_ID=chicago-building-permits PRIVACY_ACTION=erase
make privacy SOURCE_ID=chicago-building-permits PRIVACY_ACTION=erase PRIVACY_APPLY=true
```

Preview is the default. Applied erasure is irreversible. If object deletion fails, resolve the storage error and repeat the same command. A durable deletion request prevents ingestion while cleanup is pending. Unrecognized objects under the source prefix require operator review.

## Published snapshots

Policy changes and record deletion invalidate older snapshots for analytical API queries. Publish a fresh snapshot after changes. Remove obsolete files from each published snapshot directory with

```sh
cd services/analytics
uv run --locked permitsignal-analytics purge
uv run --locked permitsignal-analytics purge --apply
uv run --locked permitsignal-analytics publish
```

The purge previews by default and only removes recognized snapshots with an obsolete revision. Check external exports, backups, replicas and downstream copies separately under the applicable retention policy. The application cannot erase copies outside its managed storage.
