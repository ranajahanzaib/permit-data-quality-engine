ALTER TABLE ingestion_runs
  ADD COLUMN IF NOT EXISTS replay_of_run_id uuid REFERENCES ingestion_runs(id);

CREATE INDEX IF NOT EXISTS ingestion_runs_replay_source_idx
  ON ingestion_runs(replay_of_run_id) WHERE replay_of_run_id IS NOT NULL;
