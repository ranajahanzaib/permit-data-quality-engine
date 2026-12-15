-- Run against a migrated database. All fixtures are rolled back.
BEGIN;
DO $$
DECLARE
  src text := 'storage-test-' || gen_random_uuid()::text;
  run uuid := gen_random_uuid();
  artifact bigint;
  n bigint;
BEGIN
  INSERT INTO sources(id,municipality,provider,dataset_id,endpoint,metadata_endpoint)
    VALUES(src,'Test','CKAN','test','https://example.org','https://example.org');
  INSERT INTO ingestion_runs(id,source_id,mode,state) VALUES(run,src,'snapshot','running');
  INSERT INTO pipeline_stages(run_id,stage,sequence,status,started_at,finished_at,duration_ms,records,processed,records_per_second)
    VALUES(run,'process_commit',1,'succeeded',now()-interval '2 seconds',now(),2000,10,10,5);
  SELECT count(*) INTO n FROM pipeline_stages WHERE run_id=run AND processed=10 AND records_per_second=5;
  IF n<>1 THEN RAISE EXCEPTION 'stage metrics missing'; END IF;
  INSERT INTO raw_artifacts(run_id,source_id,object_key,sha256,byte_length,page_number,created_at)
    VALUES(run,src,src||'/'||run||'/page-000001.json','digest',10,1,now()-interval '31 days') RETURNING id INTO artifact;
  INSERT INTO raw_retention_policies(source_id,retention_days) VALUES(src,30);
  SELECT count(*) INTO n FROM raw_artifacts a JOIN raw_retention_policies p ON p.source_id=a.source_id
    WHERE a.id=artifact AND a.deleted_at IS NULL AND a.created_at < now()-p.retention_days*interval '1 day';
  IF n<>1 THEN RAISE EXCEPTION 'retention candidate missing'; END IF;
  UPDATE raw_artifacts SET deletion_requested_at=now() WHERE id=artifact;
  INSERT INTO raw_object_lifecycle_actions(object_key,source_id,action,byte_length)
    SELECT object_key,source_id,'retention',byte_length FROM raw_artifacts WHERE id=artifact;
  UPDATE raw_artifacts SET deleted_at=now() WHERE id=artifact;
  UPDATE raw_object_lifecycle_actions SET completed_at=now(),outcome='deleted' WHERE source_id=src;
  SELECT count(*) INTO n FROM raw_artifacts WHERE id=artifact AND deleted_at IS NOT NULL;
  IF n<>1 THEN RAISE EXCEPTION 'lineage metadata lost'; END IF;
  SELECT count(*) INTO n FROM raw_object_lifecycle_actions WHERE source_id=src AND outcome='deleted';
  IF n<>1 THEN RAISE EXCEPTION 'lifecycle completion missing'; END IF;
END $$;
ROLLBACK;
