# Deployment

The supported local environment uses Docker Compose for PostGIS, SeaweedFS, the Rust quality engine and the Go API. The Next.js server and ingestion worker run on the host for access to municipal endpoints. Compose also defines an optional web container and a tools-profile ingestion container.

## Local setup

Install Docker with Compose, Node.js and pnpm, Go, Rust and uv. Use the versions in the service manifests and CI workflow where specified. From the repository root:

```sh
cp .env.example .env
make setup
make dev
```

Keep that terminal open. In another terminal run:

```sh
make migrate
make seed
make ingest SOURCE_ID=chicago-building-permits MAX_PAGES=1 PAGE_SIZE=100
make worker
```

The web server prints its selected local port. The example allowed origins use port 3017, while `make dev` selects an available port starting at 3000. Set `PERMITSIGNAL_ALLOWED_ORIGINS` to the exact web origin and restart the API if the selected port differs. Sign in using an account configured in `.env`. See [security](security.md) for role boundaries.

`make migrate` applies the checked-in SQL in order to the running database. New volumes also run initialization scripts. `make seed` registers the configured sources. The worker is a long-running process and is needed for queued jobs and schedules. Direct bounded ingestion works without the worker.

## Services and configuration

| Component | Local address or setting |
| --- | --- |
| PostGIS | `127.0.0.1:5432`, `DATABASE_URL` |
| Object store | `127.0.0.1:8333`, `S3_ENDPOINT`, `S3_BUCKET` |
| Quality engine | `127.0.0.1:18182`, `QUALITY_ENGINE_URL` |
| Go API | `127.0.0.1:18180`, `API_URL` |
| Web | Port selected by `make dev`; Compose defaults to 3017 |

Use `docker compose ps` and `docker compose logs <service>` to inspect containers. `make down` stops the stack and retains named volumes. Back up PostgreSQL and raw object storage together if lineage and replay must survive a restore. Verify backups before changing or removing volumes.

## Deployment considerations

Compose is a local development configuration. Its example passwords and loopback bindings are unsuitable as a public deployment. Replace all credentials with managed secrets, terminate HTTPS, enable secure cookies, configure exact allowed origins and restrict database and object-store access. Keep the quality engine private. Set resource limits, provision backups and establish an approved data retention and deletion process before collecting real records.

Review source terms and privacy requirements. Raw payloads, canonical records and analytical snapshots can contain personal data. The repository does not supply production infrastructure, a managed retention scheduler, full telemetry or a production rollout procedure. Validate network access from the worker environment and exercise a bounded ingestion and restore in the target environment before enabling schedules.
