.PHONY: alerts setup dev dev-web down migrate seed ingest worker analytics analytics-api reports rescore storage privacy test-confidence-sql test-dead-letters-sql test-storage-sql test build test-engine-build test-contracts test-integration test-browser benchmark

-include .env

MAX_PAGES ?= 1
PAGE_SIZE ?= 100
MODE ?= snapshot
START_CURSOR ?=
BACKFILL_KEY ?=
POSTGRES_PASSWORD ?= local-development-only
DATABASE_URL ?= postgres://permitsignal:$(POSTGRES_PASSWORD)@127.0.0.1:5432/permitsignal?sslmode=disable
S3_ENDPOINT ?= 127.0.0.1:8333
S3_ACCESS_KEY ?= permitsignal
S3_SECRET_KEY ?= local-development-secret
S3_BUCKET ?= permitsignal-raw
S3_USE_SSL ?= false
QUALITY_ENGINE_URL ?= http://127.0.0.1:18182
API_URL ?= http://127.0.0.1:18180
WEB_PORT_START ?= 3000
WEB_PORT_END ?= 3200
export DATABASE_URL S3_ENDPOINT S3_ACCESS_KEY S3_SECRET_KEY S3_BUCKET S3_USE_SSL QUALITY_ENGINE_URL API_URL
GO_PATH ?= $(CURDIR)/.cache/go-path
GO_MOD_CACHE ?= $(CURDIR)/.cache/go-mod
GO_BUILD_CACHE ?= $(CURDIR)/.cache/go-build
GO_ENV = GOPATH=$(GO_PATH) GOMODCACHE=$(GO_MOD_CACHE) GOCACHE=$(GO_BUILD_CACHE)

setup:
	cd apps/web && pnpm install --frozen-lockfile
	cd engines/quality-engine && cargo fetch --locked
	cd services/ingestion && $(GO_ENV) go mod download
	cd services/api && $(GO_ENV) go mod download
	cd services/analytics && UV_CACHE_DIR=$(CURDIR)/.cache/uv uv sync --locked

dev:
	docker compose up -d postgres object-store quality-engine api alerts
	cd apps/web && pnpm build && PORT=$$(node ../../scripts/available-port.mjs $(WEB_PORT_START) $(WEB_PORT_END)) pnpm start

dev-web:
	cd apps/web && pnpm build && PORT=$$(node ../../scripts/available-port.mjs $(WEB_PORT_START) $(WEB_PORT_END)) pnpm start

down:
	docker compose down

migrate:
	docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U permitsignal -d permitsignal -f /docker-entrypoint-initdb.d/0001_operational_core.sql
	docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U permitsignal -d permitsignal -f /docker-entrypoint-initdb.d/0002_raw_replay_lineage.sql
	docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U permitsignal -d permitsignal -f /docker-entrypoint-initdb.d/0003_auth_sessions.sql
	docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U permitsignal -d permitsignal -f /docker-entrypoint-initdb.d/0004_duplicate_reviews.sql
	docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U permitsignal -d permitsignal -f /docker-entrypoint-initdb.d/0005_record_raw_lineage.sql
	docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U permitsignal -d permitsignal -f /docker-entrypoint-initdb.d/0006_verified_geography.sql
	docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U permitsignal -d permitsignal -f /docker-entrypoint-initdb.d/0007_confidence_history.sql
	docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U permitsignal -d permitsignal -f /docker-entrypoint-initdb.d/0008_connector_dead_letters.sql
	docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U permitsignal -d permitsignal -f /docker-entrypoint-initdb.d/0009_pipeline_storage_lifecycle.sql
	docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U permitsignal -d permitsignal -f /docker-entrypoint-initdb.d/0010_analytics_history.sql
	docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U permitsignal -d permitsignal -f /docker-entrypoint-initdb.d/0011_incident_alerting.sql
	docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U permitsignal -d permitsignal -f /docker-entrypoint-initdb.d/0012_api_source_configuration.sql

	docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U permitsignal -d permitsignal -f /docker-entrypoint-initdb.d/0013_privacy_controls.sql
	docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U permitsignal -d permitsignal -f /docker-entrypoint-initdb.d/0014_resolution_and_schema_review.sql

alerts:
	cd services/ingestion && $(GO_ENV) DATABASE_URL='$(DATABASE_URL)' go run ./cmd/ingestion alerts

STORAGE_ACTION ?= report
STORAGE_DAYS ?= 0
STORAGE_GRACE_HOURS ?= 24
STORAGE_MAX_OBJECTS ?= 10000
STORAGE_AFTER ?=
STORAGE_APPLY ?= false
storage:
	cd services/ingestion && $(GO_ENV) go run ./cmd/ingestion storage --action='$(STORAGE_ACTION)' --source='$(SOURCE_ID)' --days=$(STORAGE_DAYS) --grace-hours=$(STORAGE_GRACE_HOURS) --max-objects=$(STORAGE_MAX_OBJECTS) --after='$(STORAGE_AFTER)' --apply=$(STORAGE_APPLY)

PRIVACY_ACTION ?= prune
PRIVACY_DAYS ?=
PRIVACY_APPLY ?= false
privacy:
	@test -n "$(SOURCE_ID)" || { echo "Set SOURCE_ID"; exit 2; }
	cd services/ingestion && $(GO_ENV) go run ./cmd/ingestion privacy --action='$(PRIVACY_ACTION)' --source='$(SOURCE_ID)' $(if $(PRIVACY_DAYS),--days='$(PRIVACY_DAYS)',) --apply=$(PRIVACY_APPLY)

seed:
	cd services/ingestion && $(GO_ENV) DATABASE_URL='$(DATABASE_URL)' go run ./cmd/ingestion seed

ingest:
	@test -n "$(SOURCE_ID)" || (echo "Set SOURCE_ID to one configured source ID" && exit 2)
	cd services/ingestion && $(GO_ENV) DATABASE_URL='$(DATABASE_URL)' S3_ENDPOINT='$(S3_ENDPOINT)' S3_ACCESS_KEY='$(S3_ACCESS_KEY)' S3_SECRET_KEY='$(S3_SECRET_KEY)' S3_BUCKET='$(S3_BUCKET)' QUALITY_ENGINE_URL='$(QUALITY_ENGINE_URL)' go run ./cmd/ingestion ingest --mode='$(MODE)' --start-cursor='$(START_CURSOR)' --backfill-key='$(BACKFILL_KEY)' --max-pages=$(MAX_PAGES) --page-size=$(PAGE_SIZE) $(SOURCE_ID)

worker:
	cd services/ingestion && $(GO_ENV) DATABASE_URL='$(DATABASE_URL)' S3_ENDPOINT='$(S3_ENDPOINT)' S3_ACCESS_KEY='$(S3_ACCESS_KEY)' S3_SECRET_KEY='$(S3_SECRET_KEY)' S3_BUCKET='$(S3_BUCKET)' QUALITY_ENGINE_URL='$(QUALITY_ENGINE_URL)' go run ./cmd/ingestion worker

analytics:
	cd services/analytics && DATABASE_URL='$(DATABASE_URL)' UV_CACHE_DIR=$(CURDIR)/.cache/uv uv run --locked permitsignal-analytics publish

analytics-api:
	cd services/analytics && UV_CACHE_DIR=$(CURDIR)/.cache/uv uv run --locked python -m permitsignal_analytics.query_service

reports:
	@test -n "$(REPORT_FROM)" && test -n "$(REPORT_TO)" || { echo "Set REPORT_FROM and REPORT_TO to UTC dates"; exit 2; }
	cd services/analytics && DATABASE_URL='$(DATABASE_URL)' UV_CACHE_DIR=$(CURDIR)/.cache/uv uv run --locked permitsignal-analytics reports --from '$(REPORT_FROM)' --to '$(REPORT_TO)' $(if $(REPORT_SOURCE),--source '$(REPORT_SOURCE)',) --output '$(CURDIR)/data/reports'

test:
	cd services/ingestion && $(GO_ENV) go test ./...
	cd services/api && $(GO_ENV) go test ./...
	cd services/analytics && UV_CACHE_DIR=$(CURDIR)/.cache/uv uv run --locked pytest
	cd engines/quality-engine && RUSTDOC="$$(rustc --print sysroot)/bin/rustdoc" cargo test --workspace --locked
	cd apps/web && pnpm build

build:
	cd services/ingestion && $(GO_ENV) go build ./...
	cd services/api && $(GO_ENV) go build ./...
	cd services/analytics && UV_CACHE_DIR=$(CURDIR)/.cache/uv uv run --locked python -m compileall -q permitsignal_analytics
	cd engines/quality-engine && cargo build --workspace --locked --release
	cd apps/web && pnpm build

rescore:
	@if [ -n "$(RESCORE_JOB_ID)" ]; then \
		cd services/ingestion && $(GO_ENV) go run ./cmd/ingestion rescore --job-id="$(RESCORE_JOB_ID)"; \
	else \
		test -n "$(SOURCE_ID)" && test -n "$(PROFILE)" || { echo "Set SOURCE_ID and PROFILE, or RESCORE_JOB_ID"; exit 2; }; \
		cd services/ingestion && $(GO_ENV) go run ./cmd/ingestion rescore --profile="$(abspath $(PROFILE))" "$(SOURCE_ID)"; \
	fi

test-confidence-sql:
	docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U permitsignal -d permitsignal < tests/sql/confidence_history.sql

test-dead-letters-sql:
	docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U permitsignal -d permitsignal < tests/sql/dead_letters.sql

test-storage-sql:
	docker compose exec -T postgres psql -v ON_ERROR_STOP=1 -U permitsignal -d permitsignal < tests/sql/pipeline_storage.sql

test-engine-build:
	cargo build --manifest-path engines/quality-engine/Cargo.toml --locked -p quality-engine-server

test-contracts: test-engine-build
	node --test tests/contracts/*.test.mjs

test-integration: test-engine-build
	cd services/analytics && UV_CACHE_DIR=$(CURDIR)/.cache/uv uv run --locked python ../../tests/integration/test_pipeline.py

test-browser:
	cd apps/web && NEXT_TELEMETRY_DISABLED=1 pnpm build --webpack
	cd apps/web && pnpm exec playwright test

benchmark:
	cargo run --release --locked --manifest-path engines/quality-engine/Cargo.toml -p quality-engine-server --example benchmark
	$(MAKE) test-engine-build
	cd services/analytics && UV_CACHE_DIR=$(CURDIR)/.cache/uv uv run --locked python ../../tests/performance/benchmark.py

.PHONY: monitoring
monitoring:
	OTEL_EXPORTER_OTLP_ENDPOINT=http://otel-collector:4318 QUALITY_OTLP_ENDPOINT=http://otel-collector:4317 docker compose --profile monitoring up -d --build postgres object-store quality-engine api analytics-query worker alerts web otel-collector jaeger prometheus grafana

.PHONY: test-observability
test-observability: test-engine-build
	cd services/analytics && UV_CACHE_DIR=$(CURDIR)/.cache/uv uv run --locked python ../../tests/observability/trace_smoke.py
