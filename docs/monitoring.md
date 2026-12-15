# Local monitoring

For an existing database volume, start PostgreSQL and run `make migrate` to apply pending migrations first. Run `make monitoring` to build and start the local stack with tracing enabled. The command starts the database, object store, quality service, API, analytics query service, worker, alerts, web app, collector, trace storage, Prometheus and Grafana. Seed source definitions with `make seed` before scheduling ingestion.

- Grafana is at [http://127.0.0.1:3001](http://127.0.0.1:3001). Open the PermitSignal operations dashboard.
- Prometheus is at [http://127.0.0.1:9090](http://127.0.0.1:9090). The targets page shows scrape health.
- Jaeger is at [http://127.0.0.1:16686](http://127.0.0.1:16686). Select a service and search for traces.
- The collector accepts OTLP over gRPC on loopback port 4317 and HTTP on loopback port 4318.

The local Grafana instance permits anonymous viewing. The default administrator password is for local use and can be changed with `GRAFANA_ADMIN_PASSWORD`. The collector and trace store are intended for a trusted local network. Traces can contain request paths and upstream URLs. Review telemetry and access controls before using this setup with sensitive data. Jaeger uses in-memory storage in this configuration.

## Measurements

The worker exposes queue depth, database size, retained raw artifact bytes and persisted ingestion totals. It refreshes these values every ten seconds. Raw storage reflects recorded artifacts and excludes untracked objects. Worker counters and stage histograms cover runs executed by that worker. The persisted totals also include direct command-line runs.

The API and quality service expose request latency by route and status. The analytics service exposes query latency and publication measurements. The web server exposes process metrics at `/api/metrics`. Prometheus scrapes each service on the Compose network.

Trace context passes through HTTP calls and through queued sync and replay jobs. Ingestion runs retain the trace identifier when tracing is enabled. Direct local commands can export traces by setting `OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4318`. The quality service uses the gRPC endpoint when configured through `QUALITY_OTLP_ENDPOINT` in Compose.

The normal Compose configuration leaves trace export disabled unless an endpoint is supplied. To stop the stack while preserving volumes, run `docker compose --profile monitoring stop`.

With the monitoring stack running, run `make test-observability` to verify trace propagation through direct ingestion, queued jobs and the analytics API using a disposable database and object-store bucket.
