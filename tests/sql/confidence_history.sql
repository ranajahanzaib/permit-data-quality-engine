-- Run against a migrated local database. All fixtures are rolled back.
BEGIN;
DO $$
DECLARE
  src text := 'confidence-test-' || gen_random_uuid()::text;
  run1 uuid := gen_random_uuid(); run2 uuid := gen_random_uuid(); run3 uuid := gen_random_uuid();
  job uuid := gen_random_uuid(); replay uuid := gen_random_uuid();
  n bigint; latest_score double precision; upstream text; rejected boolean := false;
  profile jsonb := '{"version":"test-confidence-v2","weights":{"provenance":0.3,"completeness":0.25,"validation":0.3,"freshness":0.15},"required_completeness_fields":["permit_number"]}';
  initial_score jsonb := '{"score":80,"methodology_version":"test-confidence-v1"}';
BEGIN
  INSERT INTO sources(id,municipality,provider,dataset_id,endpoint,metadata_endpoint)
    VALUES(src,'Test','Socrata','test','https://example.org','https://example.org');
  INSERT INTO ingestion_runs(id,source_id,mode,state,metadata_sha256)
    VALUES(run1,src,'snapshot','running','a');
  INSERT INTO canonical_permits(source_id,source_record_id,municipality_id,content_fingerprint,
    mapping_version,contract_version,record,violations,confidence,last_run_id)
    VALUES(src,'record','test','hash','1','1','{"field_lineage":{}}','[]',initial_score,run1);
  UPDATE ingestion_runs SET state='partial',finished_at=now() WHERE id=run1;
  SELECT provisional INTO upstream FROM (SELECT provisional::text AS provisional
    FROM source_reliability_snapshots WHERE run_id=run1) q;
  IF upstream <> 'true' OR upstream IS NULL THEN RAISE EXCEPTION 'expected provisional reliability'; END IF;
  INSERT INTO ingestion_runs(id,source_id,mode,state,metadata_sha256)
    VALUES(run2,src,'snapshot','running','b'),(run3,src,'snapshot','running','b');
  UPDATE ingestion_runs SET state='failed',finished_at=now(),error_class='upstream_unavailable' WHERE id=run2;
  UPDATE ingestion_runs SET state='succeeded',finished_at=now() WHERE id=run3;
  SELECT score INTO latest_score FROM source_reliability_snapshots WHERE run_id=run3;
  IF latest_score IS NULL OR latest_score NOT BETWEEN 0 AND 100 THEN RAISE EXCEPTION 'invalid reliability score'; END IF;
  SELECT count(*) INTO n FROM source_reliability_snapshots WHERE source_id=src;
  IF n<>3 THEN RAISE EXCEPTION 'expected three reliability observations'; END IF;
  INSERT INTO ingestion_runs(id,source_id,mode,state) VALUES(replay,src,'raw_replay','running');
  UPDATE ingestion_runs SET state='succeeded',finished_at=now() WHERE id=replay;
  SELECT count(*) INTO n FROM source_reliability_snapshots WHERE run_id=replay;
  IF n<>0 THEN RAISE EXCEPTION 'replay should not count as source availability'; END IF;
  INSERT INTO confidence_profiles(version,profile) VALUES('test-confidence-v2',profile);
  INSERT INTO confidence_rescore_jobs(id,source_id,profile_version,state)
    VALUES(job,src,'test-confidence-v2','running');
  PERFORM set_config('permitsignal.rescore_job_id',job::text,true);
  UPDATE canonical_permits SET confidence='{"score":90,"methodology_version":"test-confidence-v2"}'
    WHERE source_id=src;
  SELECT count(*) INTO n FROM record_confidence_snapshots WHERE source_id=src;
  IF n<>2 THEN RAISE EXCEPTION 'expected two record observations'; END IF;
  SELECT count(*) INTO n FROM record_confidence_snapshots WHERE rescore_job_id=job AND methodology_version='test-confidence-v2';
  IF n<>1 THEN RAISE EXCEPTION 'rescore provenance missing'; END IF;
  BEGIN
    UPDATE canonical_permits SET confidence='{"score":70,"methodology_version":"test-confidence-v2","weights":{"provenance":0.1},"required_completeness_fields":["permit_number"]}'
      WHERE source_id=src;
  EXCEPTION WHEN raise_exception THEN
    rejected := true;
  END;
  IF NOT rejected THEN RAISE EXCEPTION 'conflicting methodology should be rejected'; END IF;
  PERFORM capture_source_reliability(src,NULL,job);
  SELECT count(*) INTO n FROM source_reliability_snapshots WHERE rescore_job_id=job;
  IF n<>1 THEN RAISE EXCEPTION 'rescore reliability missing'; END IF;
END $$;
ROLLBACK;
