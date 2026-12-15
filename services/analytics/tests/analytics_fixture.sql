CREATE TABLE sources(id text PRIMARY KEY,provider text);
CREATE TABLE ingestion_runs(id uuid PRIMARY KEY,source_id text,mode text,state text,started_at timestamptz,finished_at timestamptz,
  metadata_sha256 text,pages_fetched bigint DEFAULT 0,records_fetched bigint DEFAULT 0,records_processed bigint DEFAULT 0,records_quarantined bigint DEFAULT 0);
CREATE TABLE canonical_permits(source_id text,source_record_id text,municipality_id text,permit_number text,
  content_fingerprint text,mapping_version text,contract_version text,record jsonb,violations jsonb,confidence jsonb,
  geom text,first_seen_at timestamptz,last_seen_at timestamptz,last_run_id uuid,PRIMARY KEY(source_id,source_record_id));
CREATE FUNCTION st_x(text) RETURNS double precision LANGUAGE sql AS $$ SELECT NULL::double precision $$;
CREATE FUNCTION st_y(text) RETURNS double precision LANGUAGE sql AS $$ SELECT NULL::double precision $$;
CREATE TABLE source_reliability_snapshots(id bigserial PRIMARY KEY,source_id text,observed_at timestamptz,
  window_start timestamptz,window_end timestamptz,methodology_version text,score double precision,provisional boolean,dimensions jsonb);
CREATE TABLE record_confidence_snapshots(id bigserial PRIMARY KEY,source_id text,source_record_id text,
  observed_at timestamptz,methodology_version text,confidence jsonb);
CREATE TABLE duplicate_reviews(left_source_id text,right_source_id text,last_observed_at timestamptz,status text,algorithm_version text,score numeric);
CREATE TABLE schema_snapshots(source_id text,schema_sha256 text,schema jsonb);
INSERT INTO sources VALUES('city','Socrata'),('other','Socrata');
INSERT INTO ingestion_runs(id,source_id,mode,state,started_at,finished_at,metadata_sha256,pages_fetched,records_fetched,records_processed)
  VALUES('123e4567-e89b-12d3-a456-426614174000','city','snapshot','succeeded','2026-01-01','2026-01-01 00:01Z','a',1,1,1);
INSERT INTO ingestion_runs(id,source_id,mode,state,started_at,finished_at,metadata_sha256)
  VALUES('123e4567-e89b-12d3-a456-426614174001','city','snapshot','succeeded','2026-01-02','2026-01-02 00:01Z','b');
INSERT INTO schema_snapshots VALUES('city','a','{"columns":[{"fieldName":"id","dataTypeName":"text"}]}'),
  ('city','b','{"columns":[{"fieldName":"id","dataTypeName":"number"}]}');
INSERT INTO canonical_permits VALUES('city','p1','city','P1','f1','m1','c1','{"fields":{"permit_number":"P1"}}',
  '[{"rule_id":"date.format","severity":"warning","rule_version":"1","field":"date","resolution_status":"open"}]',
  '{"score":80}',NULL,'2026-01-01','2026-01-01','123e4567-e89b-12d3-a456-426614174000');
INSERT INTO record_confidence_snapshots(source_id,source_record_id,observed_at,methodology_version,confidence)
  VALUES('city','p1','2026-01-01','v1','{"score":80}');
INSERT INTO source_reliability_snapshots(source_id,observed_at,window_start,window_end,methodology_version,score,provisional,dimensions)
  VALUES('city','2026-01-01','2025-12-25','2026-01-01','v1',80,false,'{}');
INSERT INTO duplicate_reviews VALUES('city','other','2026-01-01','pending','v1',75);
