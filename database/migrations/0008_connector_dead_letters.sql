ALTER TABLE ingestion_jobs ADD COLUMN IF NOT EXISTS available_at timestamptz NOT NULL DEFAULT now();
CREATE INDEX IF NOT EXISTS ingestion_jobs_available_idx ON ingestion_jobs(available_at,requested_at) WHERE state='queued';
ALTER TABLE raw_artifacts ADD COLUMN IF NOT EXISTS identity_field text;

CREATE TABLE IF NOT EXISTS ingestion_dead_letter_jobs (
  job_id bigint PRIMARY KEY REFERENCES ingestion_jobs(id),
  source_id text NOT NULL REFERENCES sources(id), attempts integer NOT NULL,
  error_class text NOT NULL, failed_at timestamptz NOT NULL DEFAULT now(),
  retry_job_id bigint REFERENCES ingestion_jobs(id), retried_at timestamptz
);
CREATE TABLE IF NOT EXISTS ingestion_dead_letter_records (
  id bigserial PRIMARY KEY, source_id text NOT NULL REFERENCES sources(id),
  run_id uuid NOT NULL REFERENCES ingestion_runs(id),
  raw_artifact_id bigint NOT NULL REFERENCES raw_artifacts(id),
  row_index integer NOT NULL CHECK (row_index>=0), reason text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(run_id,raw_artifact_id,row_index)
);
CREATE INDEX IF NOT EXISTS dead_letter_records_source_idx
  ON ingestion_dead_letter_records(source_id,created_at DESC,id DESC);

CREATE OR REPLACE FUNCTION capture_dead_letter_job() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.state='failed' AND OLD.state IS DISTINCT FROM NEW.state THEN
    INSERT INTO ingestion_dead_letter_jobs(job_id,source_id,attempts,error_class)
      VALUES(NEW.id,NEW.source_id,NEW.attempts,coalesce(NEW.error_class,'unknown'))
      ON CONFLICT(job_id) DO UPDATE SET attempts=excluded.attempts,error_class=excluded.error_class,
        failed_at=now();
  END IF;
  RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS ingestion_dead_letter_job_capture ON ingestion_jobs;
CREATE TRIGGER ingestion_dead_letter_job_capture AFTER UPDATE OF state ON ingestion_jobs
FOR EACH ROW EXECUTE FUNCTION capture_dead_letter_job();
INSERT INTO ingestion_dead_letter_jobs(job_id,source_id,attempts,error_class,failed_at)
SELECT id,source_id,attempts,coalesce(error_class,'unknown'),coalesce(finished_at,now())
FROM ingestion_jobs WHERE state='failed' ON CONFLICT DO NOTHING;
