# Connector resilience and dead letters

## CKAN CSV fallback

CKAN prefers a DataStore resource with an `_id` field. When discovery finds no usable DataStore, configure the reviewed CSV resource in the source registry with both `csvResourceUrl` and `csvIdentityField`. The URL must exactly match a CSV resource in the package metadata and use HTTPS. The identity must be a stable, unique publisher field. Review it before enabling ingestion.

```json
{
  "csvResourceUrl": "https://example.org/permits.csv",
  "csvIdentityField": "permit_id"
}
```

Discovery downloads the resource to a temporary file, validates UTF-8, the header and identity uniqueness, and indexes byte offsets. The resource is limited to 128 MiB and one million rows. Each raw page is limited to 8 MiB. Pages retain the original header and row bytes, including quoted multiline values. Temporary files are removed when the connector closes.

CSV cursors include the resource SHA-256. Resuming after the resource changes is refused to prevent skipping or duplicating records. Start a new backfill with a new key and an empty starting cursor to ingest the new snapshot. CSV resources do not support numeric starting offsets. DataStore and CSV cursors cannot be interchanged. A running traversal never switches providers or identities mid-run.

## Request protection

Each source has a process-local rate limiter, defaulting to five requests per second. Set `requestsPerSecond` in the registry to a value between 0.01 and 100 to change it. Ingestion also holds a PostgreSQL advisory lock per source across workers. Separate discovery processes have their own rate limits.

Transient network errors, HTTP 429 and server errors receive up to three attempts with exponential backoff and jitter. Retry-After seconds are respected up to two seconds. Five consecutive failed logical requests open the source circuit for 30 seconds. A single probe is allowed after cooldown. Redirects remain disabled. Nontransient HTTP errors and malformed responses are surfaced immediately.

## Jobs and records

Workers retry transient provider and quality-service failures up to three job attempts. Retries are scheduled with exponential backoff and jitter. An open circuit delays the next attempt by at least 30 seconds. Permanent failures and exhausted jobs enter `ingestion_dead_letter_jobs`. Expired worker leases are recovered under the same attempt limit.

Records with missing or invalid identities, or quality payloads exceeding the service limit, enter `ingestion_dead_letter_records`. Each entry links to the run, raw artifact and zero-based row index. The record payload is not copied into the dead-letter table. The remaining records and the page checkpoint commit together with the dead letters.

Authenticated operators can inspect metadata using the following routes. Both accept optional `source` and `limit` parameters, with a maximum limit of 200.

```text
GET /v1/dead-letters/jobs
GET /v1/dead-letters/records
POST /v1/jobs/{jobID}/retry
```

The existing retry operation creates a new job and links it from the failed job's dead letter. Investigate the cause before retrying. Record dead letters can be revisited through bounded raw replay of the original run. Replay uses the current mapping and the captured identity field. A record with no stable identity requires a corrected upstream snapshot before it can be published. Keep raw objects restricted and avoid copying their contents into tickets or logs.

Apply migration 0008 with `make migrate` before starting workers or the API. Run `make test-dead-letters-sql` against a migrated local database to verify capture and deduplication.
