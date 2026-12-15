-- Run against a migrated local database. All fixtures are rolled back.
BEGIN;
DO $$
DECLARE
  src text := 'dead-letter-test-' || gen_random_uuid()::text;
  run uuid := gen_random_uuid();
  job bigint; artifact bigint; n bigint;
BEGIN
  INSERT INTO sources(id,municipality,provider,dataset_id,endpoint,metadata_endpoint)
    VALUES(src,'Test','CKAN','test','https://example.org','https://example.org');
  INSERT INTO ingestion_jobs(source_id,state,attempts) VALUES(src,'running',3) RETURNING id INTO job;
  UPDATE ingestion_jobs SET state='failed',error_class='upstream_unavailable',finished_at=now() WHERE id=job;
  SELECT count(*) INTO n FROM ingestion_dead_letter_jobs WHERE job_id=job AND attempts=3;
  IF n<>1 THEN RAISE EXCEPTION 'failed job not captured'; END IF;
  INSERT INTO ingestion_runs(id,source_id,mode,state) VALUES(run,src,'snapshot','running');
  INSERT INTO raw_artifacts(run_id,source_id,object_key,sha256,byte_length,page_number,media_type,identity_field)
    VALUES(run,src,src||'/page.csv','digest',10,1,'text/csv','id') RETURNING id INTO artifact;
  INSERT INTO ingestion_dead_letter_records(source_id,run_id,raw_artifact_id,row_index,reason)
    VALUES(src,run,artifact,0,'invalid_identity');
  INSERT INTO ingestion_dead_letter_records(source_id,run_id,raw_artifact_id,row_index,reason)
    VALUES(src,run,artifact,0,'invalid_identity') ON CONFLICT DO NOTHING;
  SELECT count(*) INTO n FROM ingestion_dead_letter_records WHERE run_id=run;
  IF n<>1 THEN RAISE EXCEPTION 'record dead letter was not deduplicated'; END IF;
END $$;
ROLLBACK;
