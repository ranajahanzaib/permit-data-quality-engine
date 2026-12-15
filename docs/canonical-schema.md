# Canonical schema

The versioned Rust contract lives in `engines/quality-engine/crates/permit-contract/src/lib.rs`. The current contract version is `1.0.0`. The normalized record carries `source_id`, `municipality_id`, `source_record_id`, an optional `permit_number`, `fields`, `unmapped_fields`, `field_lineage`, `content_fingerprint` and `mapping_version`. The source ID and source record ID together identify a stored record. Permit numbers can be absent or reused.

## Field groups

| Group | Supported fields |
| --- | --- |
| Identity | `permit_number`, `parent_permit_number`, `parcel_identifier` |
| Classification | `original_permit_type`, `permit_category`, `original_status`, `standardized_status`, `building_use`, `construction_activity`, `work_description` |
| Dates | `application_date`, `issuance_date`, `expiration_date`, `completion_date`, `source_modified_at` |
| Address | `original_address`, `normalized_address`, `street_number`, `street_name`, `unit`, `municipality`, `administrative_region`, `postal_code`, `country` |
| Location | `latitude`, `longitude` |
| Finance | `declared_valuation`, `currency`, `permit_fee`, `valuation_type` |

Values are JSON values. Missing mapped values become null, while unmapped source fields are retained. Each mapped field records its source field, original value, transformation ID and mapping version. Money is normalized to decimal text and dates to date-only text when parsing succeeds. Invalid values remain available for validation. The SHA-256 content fingerprint includes source identity and the full source field set, including unmapped fields.

## Storage relationships

```mermaid
erDiagram
  sources ||--o{ ingestion_runs : has
  sources ||--o{ canonical_permits : owns
  sources ||--o{ schema_snapshots : observes
  sources ||--o{ source_mode_checkpoints : tracks
  ingestion_runs ||--o{ raw_artifacts : captures
  ingestion_runs ||--o{ canonical_permits : last_wrote
  raw_artifacts o|--o{ canonical_permits : supplied
  canonical_permits ||--o{ duplicate_reviews : participates
  ingestion_runs o|--o{ ingestion_runs : replayed_as
```

The diagram shows logical relationships. Duplicate reviews have two composite foreign keys to permits. A permit's raw artifact reference can be null for older records whose page could not be determined. The `record` JSONB column holds the canonical contract, with separate columns for identity, versions, fingerprint, validation findings, confidence and the optional WGS84 PostGIS point. Raw response bytes live in object storage.

Changes to allowed targets require updating the normalizer and contract tests. Use a new mapping version for mapping changes and review downstream consumers before changing the contract. See [data lineage](data-lineage.md) and [validation](validation-rules.md).
