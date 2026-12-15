CREATE TABLE IF NOT EXISTS canonical_permit_versions (
  id bigserial PRIMARY KEY, source_id text NOT NULL REFERENCES sources(id),
  source_record_id text NOT NULL, observed_at timestamptz NOT NULL,
  content_fingerprint text NOT NULL, mapping_version text NOT NULL, contract_version text NOT NULL,
  fields jsonb NOT NULL, run_id uuid REFERENCES ingestion_runs(id)
);
CREATE INDEX IF NOT EXISTS permit_versions_record_idx ON canonical_permit_versions(source_id,source_record_id,observed_at DESC,id DESC);

CREATE OR REPLACE FUNCTION capture_permit_version() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP='UPDATE' THEN
    IF (OLD.content_fingerprint,OLD.mapping_version,OLD.contract_version)
       IS NOT DISTINCT FROM (NEW.content_fingerprint,NEW.mapping_version,NEW.contract_version) THEN
      RETURN NEW;
    END IF;
  END IF;
  INSERT INTO canonical_permit_versions(source_id,source_record_id,observed_at,content_fingerprint,mapping_version,contract_version,fields,run_id)
    VALUES(NEW.source_id,NEW.source_record_id,CASE WHEN TG_OP='UPDATE' THEN clock_timestamp() ELSE NEW.last_seen_at END,NEW.content_fingerprint,NEW.mapping_version,
      NEW.contract_version,coalesce(NEW.record->'fields','{}'::jsonb),NEW.last_run_id);
  RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS permit_version_capture ON canonical_permits;
CREATE TRIGGER permit_version_capture AFTER INSERT OR UPDATE OF record,content_fingerprint,mapping_version,contract_version
  ON canonical_permits FOR EACH ROW EXECUTE FUNCTION capture_permit_version();
-- Existing records provide a current baseline only.
INSERT INTO canonical_permit_versions(source_id,source_record_id,observed_at,content_fingerprint,mapping_version,contract_version,fields,run_id)
SELECT p.source_id,p.source_record_id,p.last_seen_at,p.content_fingerprint,p.mapping_version,p.contract_version,
  coalesce(p.record->'fields','{}'::jsonb),p.last_run_id
FROM canonical_permits p WHERE NOT EXISTS (
  SELECT 1 FROM canonical_permit_versions v WHERE v.source_id=p.source_id AND v.source_record_id=p.source_record_id
);

CREATE TABLE IF NOT EXISTS source_field_completeness_snapshots (
  id bigserial PRIMARY KEY, source_id text NOT NULL REFERENCES sources(id),
  run_id uuid REFERENCES ingestion_runs(id), observed_at timestamptz NOT NULL DEFAULT now(),
  field_name text NOT NULL, populated bigint NOT NULL, total bigint NOT NULL,
  CHECK (populated>=0 AND total>=populated), UNIQUE(run_id,field_name)
);
CREATE INDEX IF NOT EXISTS field_completeness_source_idx ON source_field_completeness_snapshots(source_id,observed_at);
CREATE OR REPLACE FUNCTION capture_field_completeness() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.state='running' AND NEW.state IN ('succeeded','partial','failed') AND NEW.mode<>'raw_replay' THEN
    INSERT INTO source_field_completeness_snapshots(source_id,run_id,observed_at,field_name,populated,total)
    SELECT NEW.source_id,NEW.id,coalesce(NEW.finished_at,now()),f.field_name,
      count(*) FILTER (WHERE nullif(btrim(p.record->'fields'->>f.field_name),'') IS NOT NULL),count(p.source_record_id)
    FROM (VALUES ('permit_number'),('application_date'),('issuance_date'),('original_address'),('permit_category')) f(field_name)
    LEFT JOIN canonical_permits p ON p.source_id=NEW.source_id
    GROUP BY f.field_name ON CONFLICT(run_id,field_name) DO NOTHING;
  END IF;
  RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS field_completeness_capture ON ingestion_runs;
CREATE TRIGGER field_completeness_capture AFTER UPDATE OF state ON ingestion_runs
  FOR EACH ROW EXECUTE FUNCTION capture_field_completeness();
