CREATE TABLE IF NOT EXISTS pipeline_stages (
  id bigserial PRIMARY KEY,
  run_id uuid NOT NULL REFERENCES ingestion_runs(id),
  stage text NOT NULL CHECK (stage IN ('discover','fetch','upload','process_commit','replay_read','replay_process')),
  sequence integer NOT NULL CHECK (sequence >= 0),
  status text NOT NULL CHECK (status IN ('running','succeeded','failed','cancelled')),
  started_at timestamptz NOT NULL DEFAULT now(), finished_at timestamptz,
  duration_ms bigint, records bigint NOT NULL DEFAULT 0,
  processed bigint NOT NULL DEFAULT 0, quarantined bigint NOT NULL DEFAULT 0,
  records_per_second double precision, error_class text,
  UNIQUE(run_id,stage,sequence)
);
CREATE INDEX IF NOT EXISTS pipeline_stages_run_idx ON pipeline_stages(run_id,sequence,id);

CREATE TABLE IF NOT EXISTS raw_retention_policies (
  source_id text PRIMARY KEY REFERENCES sources(id),
  retention_days integer NOT NULL CHECK (retention_days BETWEEN 1 AND 36500),
  updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE raw_artifacts ADD COLUMN IF NOT EXISTS deletion_requested_at timestamptz;
ALTER TABLE raw_artifacts ADD COLUMN IF NOT EXISTS deleted_at timestamptz;
CREATE INDEX IF NOT EXISTS raw_artifacts_retention_idx ON raw_artifacts(source_id,created_at)
  WHERE deleted_at IS NULL;

CREATE TABLE IF NOT EXISTS raw_object_lifecycle_actions (
  object_key text PRIMARY KEY, source_id text NOT NULL REFERENCES sources(id),
  action text NOT NULL CHECK (action IN ('orphan','retention')),
  byte_length bigint NOT NULL CHECK (byte_length >= 0),
  requested_at timestamptz NOT NULL DEFAULT now(), completed_at timestamptz,
  outcome text CHECK (outcome IN ('deleted','skipped_reference'))
);
CREATE INDEX IF NOT EXISTS raw_object_pending_idx ON raw_object_lifecycle_actions(action)
  WHERE completed_at IS NULL;
