CREATE EXTENSION IF NOT EXISTS postgis;

CREATE TABLE IF NOT EXISTS sources (
  id text PRIMARY KEY, municipality text NOT NULL, provider text NOT NULL,
  dataset_id text NOT NULL, endpoint text NOT NULL, metadata_endpoint text NOT NULL,
  enabled boolean NOT NULL DEFAULT true, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS ingestion_jobs (
  id bigserial PRIMARY KEY, source_id text NOT NULL REFERENCES sources(id),
  state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','running','succeeded','failed','cancelled')),
  requested_by text, requested_at timestamptz NOT NULL DEFAULT now(), started_at timestamptz,
  finished_at timestamptz, lease_owner text, lease_until timestamptz, attempts integer NOT NULL DEFAULT 0,
  cancel_requested_at timestamptz,
  options jsonb NOT NULL DEFAULT '{}'::jsonb, error_class text, error_message text
);
ALTER TABLE ingestion_jobs ADD COLUMN IF NOT EXISTS cancel_requested_at timestamptz;
CREATE INDEX IF NOT EXISTS ingestion_jobs_claim_idx ON ingestion_jobs(state, requested_at) WHERE state='queued';
CREATE INDEX IF NOT EXISTS ingestion_jobs_lease_idx ON ingestion_jobs(source_id,lease_until) WHERE state='running';
CREATE TABLE IF NOT EXISTS source_schedules (
  source_id text PRIMARY KEY REFERENCES sources(id),
  enabled boolean NOT NULL DEFAULT false,
  interval_seconds integer NOT NULL CHECK (interval_seconds BETWEEN 60 AND 2592000),
  max_pages integer NOT NULL DEFAULT 1 CHECK (max_pages BETWEEN 1 AND 10000),
  page_size integer NOT NULL DEFAULT 100 CHECK (page_size BETWEEN 1 AND 1000),
  next_run_at timestamptz NOT NULL,
  last_job_id bigint REFERENCES ingestion_jobs(id),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS source_schedules_due_idx ON source_schedules(next_run_at,source_id) WHERE enabled=true;
CREATE TABLE IF NOT EXISTS ingestion_runs (
  id uuid PRIMARY KEY, source_id text NOT NULL REFERENCES sources(id), job_id bigint REFERENCES ingestion_jobs(id),
  mode text NOT NULL, state text NOT NULL, started_at timestamptz NOT NULL DEFAULT now(), finished_at timestamptz,
  records_fetched bigint NOT NULL DEFAULT 0, records_processed bigint NOT NULL DEFAULT 0,
  records_quarantined bigint NOT NULL DEFAULT 0, pages_fetched bigint NOT NULL DEFAULT 0,
  metadata_sha256 text, trace_id text, error_class text, error_message text
);
CREATE INDEX IF NOT EXISTS ingestion_runs_source_time_idx ON ingestion_runs(source_id,started_at DESC);
CREATE TABLE IF NOT EXISTS raw_artifacts (
  id bigserial PRIMARY KEY, run_id uuid NOT NULL REFERENCES ingestion_runs(id), source_id text NOT NULL REFERENCES sources(id),
  object_key text NOT NULL UNIQUE, sha256 text NOT NULL, byte_length bigint NOT NULL,
  media_type text NOT NULL DEFAULT 'application/json', page_number integer NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS source_checkpoints (
  source_id text PRIMARY KEY REFERENCES sources(id), cursor text NOT NULL DEFAULT '',
  last_run_id uuid REFERENCES ingestion_runs(id), updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS source_mode_checkpoints (
  source_id text NOT NULL REFERENCES sources(id), checkpoint_key text NOT NULL,
  cursor text NOT NULL DEFAULT '', last_run_id uuid REFERENCES ingestion_runs(id),
  updated_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(source_id,checkpoint_key),
  CHECK (length(checkpoint_key) BETWEEN 1 AND 128)
);
INSERT INTO source_mode_checkpoints(source_id,checkpoint_key,cursor,last_run_id,updated_at)
SELECT source_id,'snapshot',cursor,last_run_id,updated_at FROM source_checkpoints
ON CONFLICT(source_id,checkpoint_key) DO NOTHING;
CREATE TABLE IF NOT EXISTS canonical_permits (
  source_id text NOT NULL REFERENCES sources(id), source_record_id text NOT NULL,
  municipality_id text NOT NULL, permit_number text, content_fingerprint text NOT NULL,
  mapping_version text NOT NULL, contract_version text NOT NULL, record jsonb NOT NULL,
  violations jsonb NOT NULL DEFAULT '[]'::jsonb, confidence jsonb NOT NULL,
  geom geometry(Point,4326), first_seen_at timestamptz NOT NULL DEFAULT now(), last_seen_at timestamptz NOT NULL DEFAULT now(),
  last_run_id uuid NOT NULL REFERENCES ingestion_runs(id), PRIMARY KEY(source_id,source_record_id)
);
CREATE INDEX IF NOT EXISTS canonical_permits_municipality_idx ON canonical_permits(municipality_id,source_id);
CREATE INDEX IF NOT EXISTS canonical_permits_geom_idx ON canonical_permits USING gist(geom);
CREATE INDEX IF NOT EXISTS canonical_permits_record_gin_idx ON canonical_permits USING gin(record);
CREATE TABLE IF NOT EXISTS schema_snapshots (
  id bigserial PRIMARY KEY, source_id text NOT NULL REFERENCES sources(id), run_id uuid REFERENCES ingestion_runs(id),
  observed_at timestamptz NOT NULL DEFAULT now(), schema_sha256 text NOT NULL, schema jsonb NOT NULL,
  UNIQUE(source_id,schema_sha256)
);
CREATE TABLE IF NOT EXISTS incidents (
  id bigserial PRIMARY KEY, source_id text REFERENCES sources(id), kind text NOT NULL, severity text NOT NULL,
  status text NOT NULL DEFAULT 'open' CHECK (status IN ('open','acknowledged','resolved')),
  fingerprint text NOT NULL, title text NOT NULL, details jsonb NOT NULL DEFAULT '{}'::jsonb,
  opened_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(),
  acknowledged_by text, assigned_to text, resolved_at timestamptz,
  UNIQUE(fingerprint,status) DEFERRABLE INITIALLY IMMEDIATE
);
CREATE TABLE IF NOT EXISTS audit_events (
  id bigserial PRIMARY KEY, actor text NOT NULL, action text NOT NULL, target_type text NOT NULL,
  target_id text NOT NULL, details jsonb NOT NULL DEFAULT '{}'::jsonb, occurred_at timestamptz NOT NULL DEFAULT now()
);
