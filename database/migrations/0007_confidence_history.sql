CREATE TABLE IF NOT EXISTS confidence_profiles (
  version text PRIMARY KEY,
  profile jsonb NOT NULL,
  registered_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO confidence_profiles(version,profile) VALUES
('1.0.0','{"version":"1.0.0","weights":{"provenance":0.30,"completeness":0.25,"validation":0.30,"freshness":0.15},"required_completeness_fields":["permit_number","application_date","issuance_date","original_address","permit_category"]}'::jsonb)
ON CONFLICT DO NOTHING;

CREATE TABLE IF NOT EXISTS confidence_rescore_jobs (
  id uuid PRIMARY KEY, source_id text NOT NULL REFERENCES sources(id),
  profile_version text NOT NULL REFERENCES confidence_profiles(version),
  state text NOT NULL CHECK (state IN ('running','failed','succeeded')),
  cursor_record_id text, processed bigint NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now(), finished_at timestamptz,
  error_class text
);
CREATE TABLE IF NOT EXISTS record_confidence_snapshots (
  id bigserial PRIMARY KEY, source_id text NOT NULL, source_record_id text NOT NULL,
  observed_at timestamptz NOT NULL DEFAULT now(), methodology_version text NOT NULL,
  confidence jsonb NOT NULL, evidence jsonb NOT NULL,
  content_fingerprint text NOT NULL, mapping_version text NOT NULL,
  run_id uuid REFERENCES ingestion_runs(id), rescore_job_id uuid REFERENCES confidence_rescore_jobs(id),
  FOREIGN KEY(source_id,source_record_id) REFERENCES canonical_permits(source_id,source_record_id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS record_confidence_history_idx
  ON record_confidence_snapshots(source_id,source_record_id,observed_at DESC,id DESC);

CREATE OR REPLACE FUNCTION capture_record_confidence() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE profile_data jsonb; registered jsonb; version_id text;
BEGIN
  version_id := coalesce(NEW.confidence->>'methodology_version','unknown');
  IF NEW.confidence ? 'weights' AND NEW.confidence ? 'required_completeness_fields' THEN
    profile_data := jsonb_build_object('version',version_id,'weights',NEW.confidence->'weights',
      'required_completeness_fields',NEW.confidence->'required_completeness_fields');
    INSERT INTO confidence_profiles(version,profile) VALUES(version_id,profile_data) ON CONFLICT DO NOTHING;
    SELECT profile INTO registered FROM confidence_profiles WHERE version=version_id;
    IF registered <> profile_data THEN
      RAISE EXCEPTION 'confidence methodology version already has a different profile';
    END IF;
  END IF;
  INSERT INTO record_confidence_snapshots
    (source_id,source_record_id,methodology_version,confidence,evidence,content_fingerprint,mapping_version,run_id,rescore_job_id)
  VALUES (NEW.source_id,NEW.source_record_id,coalesce(NEW.confidence->>'methodology_version','unknown'),
    NEW.confidence,jsonb_build_object('violationCount',jsonb_array_length(NEW.violations),
      'lineageFieldCount',(SELECT count(*) FROM jsonb_object_keys(coalesce(NEW.record->'field_lineage','{}'::jsonb)))),
    NEW.content_fingerprint,NEW.mapping_version,NEW.last_run_id,
    nullif(current_setting('permitsignal.rescore_job_id',true),'')::uuid);
  RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS record_confidence_capture ON canonical_permits;
CREATE TRIGGER record_confidence_capture AFTER INSERT OR UPDATE OF confidence ON canonical_permits
FOR EACH ROW EXECUTE FUNCTION capture_record_confidence();

-- Preserve the latest pre-migration score with its original observation time.
INSERT INTO record_confidence_snapshots
  (source_id,source_record_id,observed_at,methodology_version,confidence,evidence,content_fingerprint,mapping_version,run_id)
SELECT p.source_id,p.source_record_id,p.last_seen_at,coalesce(p.confidence->>'methodology_version','unknown'),
  p.confidence,jsonb_build_object('legacy',true,'violationCount',jsonb_array_length(p.violations)),
  p.content_fingerprint,p.mapping_version,p.last_run_id
FROM canonical_permits p
WHERE NOT EXISTS (SELECT 1 FROM record_confidence_snapshots h
                  WHERE h.source_id=p.source_id AND h.source_record_id=p.source_record_id);

CREATE TABLE IF NOT EXISTS source_reliability_snapshots (
  id bigserial PRIMARY KEY, source_id text NOT NULL REFERENCES sources(id),
  observed_at timestamptz NOT NULL DEFAULT now(), window_start timestamptz NOT NULL,
  window_end timestamptz NOT NULL, methodology_version text NOT NULL,
  score double precision CHECK (score BETWEEN 0 AND 100),
  provisional boolean NOT NULL, dimensions jsonb NOT NULL, weights jsonb NOT NULL, evidence jsonb NOT NULL,
  run_id uuid REFERENCES ingestion_runs(id), rescore_job_id uuid REFERENCES confidence_rescore_jobs(id)
);
CREATE INDEX IF NOT EXISTS source_reliability_history_idx
  ON source_reliability_snapshots(source_id,observed_at DESC,id DESC);

CREATE OR REPLACE FUNCTION capture_source_reliability(src text, run_ref uuid DEFAULT NULL, job_ref uuid DEFAULT NULL)
RETURNS void LANGUAGE plpgsql AS $$
DECLARE
  finish timestamptz := clock_timestamp();
  start_time timestamptz := finish - interval '7 days';
  attempts bigint; successes bigint; upstream bigint; schema_samples bigint; changes bigint;
  quality double precision; sample_records bigint; success_rate double precision;
  availability double precision; stability double precision; total double precision; denom double precision;
BEGIN
  WITH ordered AS (
    SELECT state,error_class,metadata_sha256,
      lag(metadata_sha256) OVER (ORDER BY finished_at,id) AS previous
    FROM ingestion_runs WHERE source_id=src AND mode <> 'raw_replay'
      AND finished_at >= start_time AND finished_at <= finish AND state IN ('succeeded','partial','failed')
  )
  SELECT count(*),count(*) FILTER (WHERE state IN ('succeeded','partial')),
    count(*) FILTER (WHERE error_class LIKE 'upstream_%'),
    count(*) FILTER (WHERE metadata_sha256 IS NOT NULL),
    count(*) FILTER (WHERE metadata_sha256 IS NOT NULL AND previous IS NOT NULL AND metadata_sha256<>previous)
  INTO attempts,successes,upstream,schema_samples,changes FROM ordered;
  SELECT avg((confidence->>'score')::double precision),count(confidence->>'score')
  INTO quality,sample_records FROM canonical_permits WHERE source_id=src;
  success_rate := 100.0 * successes / nullif(attempts,0);
  availability := 100.0 * successes / nullif(successes+upstream,0);
  stability := CASE WHEN schema_samples >= 2 THEN 100.0 * (schema_samples-1-changes)/(schema_samples-1) END;
  denom := (CASE WHEN success_rate IS NULL THEN 0 ELSE 0.25 END)
         + (CASE WHEN quality IS NULL THEN 0 ELSE 0.25 END)
         + (CASE WHEN stability IS NULL THEN 0 ELSE 0.15 END)
         + (CASE WHEN availability IS NULL THEN 0 ELSE 0.15 END);
  total := (coalesce(success_rate,0)*0.25 + coalesce(quality,0)*0.25
          + coalesce(stability,0)*0.15 + coalesce(availability,0)*0.15) / nullif(denom,0);
  INSERT INTO source_reliability_snapshots(source_id,window_start,window_end,methodology_version,
    score,provisional,dimensions,weights,evidence,run_id,rescore_job_id)
  VALUES(src,start_time,finish,'reliability-1.0.0',
    CASE WHEN attempts >= 3 THEN round(total::numeric,2)::double precision END,attempts < 3,
    jsonb_build_object('ingestion_success',success_rate,'record_quality',quality,'freshness',NULL,
      'schema_stability',stability,'availability',availability),
    '{"ingestion_success":0.25,"record_quality":0.25,"freshness":0.20,"schema_stability":0.15,"availability":0.15}',
    jsonb_build_object('attempts',attempts,'successfulRuns',successes,'upstreamFailures',upstream,
      'metadataSamples',schema_samples,'metadataChanges',changes,'scoredRecords',sample_records),run_ref,job_ref);
END $$;
CREATE OR REPLACE FUNCTION capture_run_reliability() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.state='running' AND NEW.state IN ('succeeded','partial','failed') AND NEW.mode <> 'raw_replay' THEN
    PERFORM capture_source_reliability(NEW.source_id,NEW.id,NULL);
  END IF;
  RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS source_reliability_capture ON ingestion_runs;
CREATE TRIGGER source_reliability_capture AFTER UPDATE OF state ON ingestion_runs
FOR EACH ROW EXECUTE FUNCTION capture_run_reliability();
