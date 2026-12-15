# Observability

The local stack exposes health checks, one API request counter, persisted run and job state, audit events and worker error logs. Distributed tracing and a bundled Prometheus/Grafana stack are not implemented.

## Health and metrics

```sh
curl -fsS http://127.0.0.1:18180/healthz
curl -fsS http://127.0.0.1:18180/readyz
curl -fsS http://127.0.0.1:18182/healthz
curl -fsS http://127.0.0.1:18180/metrics
```

Both API health routes ping PostgreSQL with a two-second timeout. The quality service health route confirms the HTTP process is responding. The Prometheus text endpoint exposes `permitsignal_api_requests_total` for the running API process. It resets on restart and does not measure latency or per-route errors. Keep these endpoints on a private network.

## Follow a run

Use Pipeline Runs in the workbench to inspect source, state, page and record counts. Job state and schedules are stored in PostgreSQL. Workers lease jobs for 30 seconds, heartbeat every second, and recover expired leases up to three attempts. Failed jobs open or reopen a deduplicated incident. Use the Incidents workspace to review and acknowledge or resolve the incident.

The [incident alerting service](incident-alerting.md) also evaluates source and quality conditions, maintains timelines and delivers configured webhook or email notifications.

A worker logs failed job IDs and a sanitized error. Audit events record the actor and operational mutations. For raw provenance, follow the record's [lineage](data-lineage.md) to its run and artifact digest. Do not copy raw payloads into logs or incident notes.

## Operational queries

The following read-only queries can be run in the local database shell using `docker compose exec postgres psql -U permitsignal -d permitsignal`.

```sql
SELECT source_id, state, started_at, finished_at, records_processed,
       pages_fetched, error_class
FROM ingestion_runs ORDER BY started_at DESC LIMIT 20;

SELECT id, source_id, state, attempts, lease_until, error_class
FROM ingestion_jobs WHERE state IN ('queued','running','failed')
ORDER BY requested_at DESC LIMIT 20;

SELECT source_id, kind, severity, status, updated_at
FROM incidents WHERE status <> 'resolved' ORDER BY updated_at DESC;
```

A recent run is not proof that a source has published recent data. Source modification timestamps and freshness must be verified separately. The system does not currently provide ingestion latency histograms, queue-depth metrics, storage-usage metrics or cross-service trace propagation. See [troubleshooting](troubleshooting.md) for investigation steps.
